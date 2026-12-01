// Package inlinehtml puts the files an HTML page names into the page, so it
// can be drawn in a frame that can read nothing else.
//
// It is a leaf package: it imports only the standard library, so any
// Legato package, an engine package included, may use it (see
// docs/adr/0001-stdlib-leaf-packages.md).
package inlinehtml

import (
	"context"
	"encoding/base64"
	"path"
	"regexp"
	"strings"
)

var mediaTypes = map[string]string{
	".html": "text/html", ".htm": "text/html", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".md": "text/markdown",
	".txt": "text/plain", ".mmd": "text/plain", ".woff": "font/woff", ".woff2": "font/woff2", ".mp4": "video/mp4", ".webm": "video/webm",
}

var reference = regexp.MustCompile(`(?i)\b(src|href)\s*=\s*("([^"]*)"|'([^']*)')`)

// absolute matches a reference that names no file beside the page: a
// scheme, a protocol-relative or root-relative address, or an anchor.
var absolute = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*:|//|#|/)`)

// Inline is html, the page at the slash path page, with each file it refers
// to by a relative src or href (a stylesheet, an image, a script) put in as
// a data: URL. read gives a file by its path, and false for one that is not
// to be put in. Links to other pages are left as they are, as is a file that
// does not fit in what is left of budget, in bytes.
func Inline(ctx context.Context, html, page string, budget int, read func(path string) ([]byte, bool)) (string, error) {
	inlined := map[string]string{}
	out := reference.ReplaceAllStringFunc(html, func(whole string) string {
		if ctx.Err() != nil {
			return whole
		}
		match := reference.FindStringSubmatch(whole)
		target, ok := resolve(match[3]+match[4], page)
		if !ok || IsPage(target) {
			return whole
		}
		data, done := inlined[target]
		if !done {
			content, ok := read(target)
			if !ok || len(content) > budget {
				return whole
			}
			budget -= len(content)
			data = "data:" + mediaType(target) + ";base64," + base64.StdEncoding.EncodeToString(content)
			inlined[target] = data
		}
		return match[1] + `="` + data + `"`
	})
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return out, nil
}

// IsPage reports whether a path names an HTML page.
func IsPage(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")
}

// resolve turns a reference made from page into a path, or false when it is
// absolute, empty, or climbs out of the folder.
func resolve(ref, page string) (string, bool) {
	if ref == "" || absolute.MatchString(ref) {
		return "", false
	}
	if cut := strings.IndexAny(ref, "?#"); cut >= 0 {
		ref = ref[:cut]
	}
	joined := path.Join(path.Dir(page), ref)
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return joined, true
}

func mediaType(name string) string {
	if media, ok := mediaTypes[strings.ToLower(path.Ext(name))]; ok {
		return media
	}
	return "application/octet-stream"
}
