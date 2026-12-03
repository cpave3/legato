package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

const testRevision = "dr-0123456789abcdef0123456789abcdef"

type fakeDesignContent struct {
	dir   string
	files map[string]store.DesignFile
}

func (f *fakeDesignContent) OpenFile(_ context.Context, revisionID, filePath string) (*store.DesignFile, *os.File, error) {
	file, ok := f.files[revisionID+"/"+filePath]
	if !ok {
		return nil, nil, store.ErrNotFound
	}
	h, err := os.Open(filepath.Join(f.dir, file.SHA256))
	return &file, h, err
}

func newFakeDesignContent(t *testing.T) *fakeDesignContent {
	t.Helper()
	f := &fakeDesignContent{dir: t.TempDir(), files: map[string]store.DesignFile{}}
	add := func(path, sha, contentType, content string) {
		if err := os.WriteFile(filepath.Join(f.dir, sha), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		f.files[testRevision+"/"+path] = store.DesignFile{Path: path, SHA256: sha, ContentType: contentType, Size: int64(len(content))}
	}
	add("phone/index.html", strings.Repeat("a", 64), "text/html; charset=utf-8", "<!DOCTYPE html>\n<h1>Phone</h1>")
	add("plain.html", strings.Repeat("b", 64), "text/html; charset=utf-8", "<h1>No doctype</h1>")
	add("style.css", strings.Repeat("c", 64), "text/css; charset=utf-8", "h1{}")
	add("my file.css", strings.Repeat("d", 64), "text/css; charset=utf-8", "p{}")
	return f
}

func contentGet(t *testing.T, h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDesignContentServesRevisionFilesWithTheStrictPolicy(t *testing.T) {
	t.Parallel()
	h := NewDesignContentHandler(newFakeDesignContent(t), DesignContentOptions{FrameAncestors: func(r *http.Request) []string {
		return []string{"https://" + strings.Split(r.Host, ":")[0] + ":3080"}
	}})
	rec := contentGet(t, h, http.MethodGet, "https://legato.local:3081/r/"+testRevision+"/style.css", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "h1{}" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "connect-src 'none'", "frame-ancestors https://legato.local:3080", "sandbox allow-scripts", "form-action 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("CSP %q allows the same origin", csp)
	}
	for header, want := range map[string]string{
		"Content-Type": "text/css; charset=utf-8", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
		"ETag": `"` + strings.Repeat("c", 64) + `"`, "Cache-Control": "private, max-age=31536000, immutable",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}
	if rec := contentGet(t, h, http.MethodGet, "/r/"+testRevision+"/my%20file.css", nil); rec.Code != http.StatusOK || rec.Body.String() != "p{}" {
		t.Fatalf("escaped path: %d %q", rec.Code, rec.Body.String())
	}
}

func TestDesignContentPutsThePinHelperIntoHTML(t *testing.T) {
	t.Parallel()
	h := NewDesignContentHandler(newFakeDesignContent(t), DesignContentOptions{})
	rec := contentGet(t, h, http.MethodGet, "/r/"+testRevision+"/phone/index.html", nil)
	if want := "<!DOCTYPE html><script src=\"/_legato/pin.js\"></script>\n<h1>Phone</h1>"; rec.Body.String() != want {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("with no Legato origin known, nothing may embed: %q", rec.Header().Get("Content-Security-Policy"))
	}
	rec = contentGet(t, h, http.MethodGet, "/r/"+testRevision+"/plain.html", nil)
	if !strings.HasPrefix(rec.Body.String(), `<script src="/_legato/pin.js"></script><h1>`) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	rec = contentGet(t, h, http.MethodGet, DesignPinScriptPath, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "legato-design-hint") || rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("pin helper: %d %q", rec.Code, rec.Body.String())
	}
}

func TestDesignContentServesNothingElse(t *testing.T) {
	t.Parallel()
	h := NewDesignContentHandler(newFakeDesignContent(t), DesignContentOptions{})
	for _, target := range []string{
		"/", "/api/tasks", "/api/designs/dz-1", "/health", "/ws",
		"/r/" + testRevision + "/missing.css",
		"/r/dr-0000/style.css",
		"/r/" + testRevision + "/../" + testRevision + "/style.css",
		"/r/" + testRevision,
	} {
		if rec := contentGet(t, h, http.MethodGet, target, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d", target, rec.Code)
		}
	}
	if rec := contentGet(t, h, http.MethodPost, "/r/"+testRevision+"/style.css", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status %d", rec.Code)
	}
}

func TestDesignContentIgnoresCookiesAndTokens(t *testing.T) {
	t.Parallel()
	h := NewDesignContentHandler(newFakeDesignContent(t), DesignContentOptions{})
	plain := contentGet(t, h, http.MethodGet, "/r/"+testRevision+"/style.css", nil)
	with := contentGet(t, h, http.MethodGet, "/r/"+testRevision+"/style.css", map[string]string{"Cookie": "session=abc", "Authorization": "Bearer secret"})
	if with.Code != plain.Code || with.Body.String() != plain.Body.String() {
		t.Fatalf("credentials changed the answer: %d %q", with.Code, with.Body.String())
	}
	for _, rec := range []*httptest.ResponseRecorder{plain, with} {
		if rec.Header().Get("Set-Cookie") != "" {
			t.Fatal("the content origin set a cookie")
		}
		body, _ := io.ReadAll(rec.Body)
		if strings.Contains(string(body), "secret") {
			t.Fatal("a token reached the response")
		}
	}
}

// WebKit (Safari, and the desktop app's WebKitGTK) matches 'self' against
// the document's origin, which the sandbox makes opaque, so a frame's own
// stylesheet, images and the pin helper were never requested there
// (LEG-773). The policy names the content origin itself beside 'self'.
func TestDesignContentPolicyNamesItsOwnOriginForWebKit(t *testing.T) {
	t.Parallel()
	h := NewDesignContentHandler(newFakeDesignContent(t), DesignContentOptions{})
	csp := contentGet(t, h, http.MethodGet, "https://legato.local:3081/r/"+testRevision+"/style.css", nil).Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'self' https://legato.local:3081;",
		"script-src 'self' https://legato.local:3081 'unsafe-inline';",
		"style-src 'self' https://legato.local:3081 'unsafe-inline';",
		"img-src 'self' https://legato.local:3081 data: blob:;",
		"font-src 'self' https://legato.local:3081 data:;",
		"media-src 'self' https://legato.local:3081 data: blob:;",
		"connect-src 'none';",
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP %q lacks %q", csp, want)
		}
	}
	if csp := contentGet(t, h, http.MethodGet, "http://[::1]:3081/r/"+testRevision+"/style.css", nil).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "style-src 'self' http://[::1]:3081 'unsafe-inline';") {
		t.Fatalf("IPv6 host: CSP %q", csp)
	}

	// A Host that is not a plain host and port adds nothing to the policy.
	for _, host := range []string{"evil.example; script-src *", "evil.example *", "evil.example:3081/x", "", "evil'.example"} {
		req := httptest.NewRequest(http.MethodGet, "https://legato.local:3081/r/"+testRevision+"/style.css", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "style-src 'self' 'unsafe-inline';") || strings.Contains(csp, "evil") {
			t.Fatalf("Host %q: CSP %q", host, csp)
		}
	}
}
