package server

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The design content origin (LEG-768) serves the files of design revisions
// on a listener of its own, so a design's code never shares an origin with
// Legato (D4). It serves files by revision only: no API, no token, and it
// reads no cookie or header of the request but its path.

// DesignContentSource opens a revision's file.
type DesignContentSource interface {
	OpenFile(ctx context.Context, revisionID, filePath string) (*store.DesignFile, *os.File, error)
}

//go:embed design_pin.js
var designPinScript []byte

// DesignPinScriptPath is where the content origin serves the pin helper it
// puts into every HTML file it serves.
const DesignPinScriptPath = "/_legato/pin.js"

var designRevisionPath = regexp.MustCompile(`^/r/(dr-[0-9a-f]{32})/(.+)$`)

// DesignContentOptions configure the content origin.
type DesignContentOptions struct {
	// FrameAncestors are the origins that may embed a design's frames:
	// Legato's own web UI, for the host a request came to.
	FrameAncestors func(r *http.Request) []string
}

// designContentCSP is the policy of every response: the frame's own bundle
// and inline code only, no network (connect-src 'none'), no forms, no
// nested frames, and a sandbox even when the file is opened by itself.
// self is the content origin as the request named it, or "" when its Host
// is not a plain host and port: WebKit matches 'self' against the
// document's origin, which the sandbox makes opaque, so without the origin
// named a frame's own files never load in Safari or the desktop app
// (LEG-773).
func designContentCSP(ancestors []string, self string) string {
	frameAncestors := "'none'"
	if len(ancestors) > 0 {
		frameAncestors = strings.Join(ancestors, " ")
	}
	own := "'self'"
	if self != "" {
		own += " " + self
	}
	return strings.Join([]string{
		"default-src " + own,
		"script-src " + own + " 'unsafe-inline'",
		"style-src " + own + " 'unsafe-inline'",
		"img-src " + own + " data: blob:",
		"font-src " + own + " data:",
		"media-src " + own + " data: blob:",
		"connect-src 'none'",
		"frame-src 'none'",
		"worker-src 'none'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors " + frameAncestors,
		"sandbox allow-scripts",
	}, "; ")
}

// designContentHost is a Host header that is only a host and an optional
// port: a name or IPv4 address, or a bracketed IPv6 address. Nothing else
// may reach the policy.
var designContentHost = regexp.MustCompile(`^(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(?::[0-9]{1,5})?$`)

// designContentSelf is the origin a request reached the content origin at,
// for its policy, or "" when its Host is not a plain host and port.
func designContentSelf(r *http.Request) string {
	if !designContentHost.MatchString(r.Host) {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + strings.ToLower(r.Host)
}

// NewDesignContentHandler serves the design content origin.
func NewDesignContentHandler(source DesignContentSource, opts DesignContentOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ancestors []string
		if opts.FrameAncestors != nil {
			ancestors = opts.FrameAncestors(r)
		}
		h := w.Header()
		h.Set("Content-Security-Policy", designContentCSP(ancestors, designContentSelf(r)))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), usb=(), payment=(), clipboard-read=(), display-capture=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// A sandboxed frame's origin is opaque: its module scripts and
		// fonts are CORS requests, which need this to load.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == DesignPinScriptPath {
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			_, _ = w.Write(designPinScript)
			return
		}
		match := designRevisionPath.FindStringSubmatch(r.URL.EscapedPath())
		if match == nil {
			http.NotFound(w, r)
			return
		}
		filePath, err := url.PathUnescape(match[2])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		file, f, err := source.OpenFile(r.Context(), match[1], filePath)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Printf("design content: %v", err)
			http.Error(w, "could not read the file", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		h.Set("Content-Type", file.ContentType)
		h.Set("ETag", `"`+file.SHA256+`"`)
		// A revision never changes, so neither does its file.
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
		if strings.HasPrefix(file.ContentType, "text/html") {
			content, err := io.ReadAll(f)
			if err != nil {
				http.Error(w, "could not read the file", http.StatusInternalServerError)
				return
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(withDesignPinScript(content)))
			return
		}
		http.ServeContent(w, r, "", time.Time{}, f)
	})
}

var designDoctype = regexp.MustCompile(`(?is)^(\x{FEFF}?\s*(?:<!--.*?-->\s*)*<!doctype[^>]*>)`)

// withDesignPinScript puts the pin helper first in a frame's HTML, after
// its doctype so the page keeps its rendering mode.
func withDesignPinScript(html []byte) []byte {
	tag := []byte(`<script src="` + DesignPinScriptPath + `"></script>`)
	if loc := designDoctype.FindIndex(html); loc != nil {
		out := make([]byte, 0, len(html)+len(tag))
		out = append(out, html[:loc[1]]...)
		out = append(out, tag...)
		return append(out, html[loc[1]:]...)
	}
	return append(tag, html...)
}
