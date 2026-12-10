package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// mediaPlugins keeps one file, clip_1, of the plugin proof for the agent
// task1, and refuses any other plugin's or task's, as the service does.
type mediaPlugins struct {
	PluginService
	path string
	off  bool
}

func (m *mediaPlugins) File(_ context.Context, name, agent, id string) (*service.PluginFileOpen, error) {
	if m.off || name != "proof" || agent != "task1" || id != "clip_1" {
		return nil, store.ErrNotFound
	}
	f, err := os.Open(m.path)
	if err != nil {
		return nil, err
	}
	info, _ := f.Stat()
	return &service.PluginFileOpen{PluginFileView: service.PluginFileView{ID: id, Name: "walk.mp4", Size: info.Size(), MediaType: "video/mp4"}, File: f}, nil
}

func newMediaServer(t *testing.T) (*Server, *mediaPlugins) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip")
	if err := os.WriteFile(path, []byte("0123456789abcdefghij"), 0o600); err != nil {
		t.Fatal(err)
	}
	plugins := &mediaPlugins{path: path}
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	srv.SetPluginService(plugins)
	return srv, plugins
}

// streamAddress asks for a file's stream, with the server's token.
func streamAddress(t *testing.T, srv *Server, plugin, agent, file string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	w := pluginRequest(srv, http.MethodPost, "/api/agents/"+agent+"/plugins/"+plugin+"/files/"+file+"/stream", "")
	var body struct {
		URL       string `json:"url"`
		ExpiresAt string `json:"expires_at"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w, body.URL
}

func ranged(srv *Server, address, span string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, address, nil)
	if span != "" {
		r.Header.Set("Range", span)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

func TestAStreamedPluginFileAnswersRanges(t *testing.T) {
	t.Parallel()
	srv, _ := newMediaServer(t)
	w, address := streamAddress(t, srv, "proof", "task1", "clip_1")
	if w.Code != http.StatusOK || !strings.HasPrefix(address, PluginMediaRoute) || len(address) < len(PluginMediaRoute)+64 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// No Authorization header: a video element sends none.
	whole := ranged(srv, address, "")
	if whole.Code != http.StatusOK || whole.Body.String() != "0123456789abcdefghij" || whole.Header().Get("Accept-Ranges") != "bytes" ||
		whole.Header().Get("Content-Type") != "video/mp4" || whole.Header().Get("ETag") != `"clip_1"` {
		t.Errorf("whole: %d %q %v", whole.Code, whole.Body, whole.Header())
	}
	part := ranged(srv, address, "bytes=10-14")
	if part.Code != http.StatusPartialContent || part.Body.String() != "abcde" || part.Header().Get("Content-Range") != "bytes 10-14/20" {
		t.Errorf("a range: %d %q %v", part.Code, part.Body, part.Header())
	}
	if got := ranged(srv, address, "bytes=15-"); got.Code != http.StatusPartialContent || got.Body.String() != "fghij" {
		t.Errorf("to the end: %d %q", got.Code, got.Body)
	}
	if got := ranged(srv, PluginMediaRoute+strings.Repeat("0", 64), ""); got.Code != http.StatusNotFound {
		t.Errorf("a token never given: %d", got.Code)
	}
}

func TestAStreamReachesOnlyItsOwnPluginsFileForItsTask(t *testing.T) {
	t.Parallel()
	srv, plugins := newMediaServer(t)
	for _, tc := range []struct{ plugin, agent, file string }{
		{"report", "task1", "clip_1"},
		{"proof", "task2", "clip_1"},
		{"proof", "task1", "clip_2"},
	} {
		if w, address := streamAddress(t, srv, tc.plugin, tc.agent, tc.file); w.Code != http.StatusNotFound || address != "" {
			t.Errorf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
	// Asking for an address needs Legato's token, as every API route does.
	authed := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	authed.SetAuthToken("secret")
	authed.SetPluginService(plugins)
	if w := pluginRequest(authed, http.MethodPost, "/api/agents/task1/plugins/proof/files/clip_1/stream", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("without the token: %d", w.Code)
	}
	// A plugin turned off ends the address it gave.
	_, address := streamAddress(t, srv, "proof", "task1", "clip_1")
	plugins.off = true
	if got := ranged(srv, address, ""); got.Code != http.StatusNotFound {
		t.Errorf("once off: %d", got.Code)
	}
}

func TestAStreamsAddressExpires(t *testing.T) {
	t.Parallel()
	srv, _ := newMediaServer(t)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	srv.pluginMedia.now = func() time.Time { return now }
	_, address := streamAddress(t, srv, "proof", "task1", "clip_1")
	now = now.Add(pluginMediaTTL - time.Second)
	if got := ranged(srv, address, "bytes=0-0"); got.Code != http.StatusPartialContent {
		t.Fatalf("before it expires: %d", got.Code)
	}
	now = now.Add(time.Second)
	if got := ranged(srv, address, "bytes=0-0"); got.Code != http.StatusNotFound {
		t.Errorf("once expired: %d", got.Code)
	}
	if got := pluginRequest(srv, http.MethodPost, address, ""); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("a POST: %d", got.Code)
	}
}

func TestPluginMediaTokensAreBounded(t *testing.T) {
	t.Parallel()
	tokens := newPluginMediaTokens()
	first, _, _ := tokens.grant("proof", "task1", "clip_1")
	for range maxPluginMediaTokens {
		if _, _, err := tokens.grant("proof", "task1", "clip_1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := tokens.lookup(first); ok || len(tokens.grants) != maxPluginMediaTokens {
		t.Errorf("held %d, the first still there: %v", len(tokens.grants), ok)
	}
}
