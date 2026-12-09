package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// stubPlugins is a plugin service with one plugin, report; it records what
// it was asked.
type stubPlugins struct {
	PluginService
	args  map[string]json.RawMessage
	value string
	err   error
	dir   string
}

func (s *stubPlugins) Dir() string { return "/plugins" }
func (s *stubPlugins) List(context.Context) ([]service.PluginListing, error) {
	return []service.PluginListing{{Name: "report", Label: "Report", Enabled: true}}, s.err
}
func (s *stubPlugins) SetEnabled(_ context.Context, name string, _ bool) error {
	if name != "report" {
		return service.ErrPluginNotFound
	}
	return s.err
}
func (s *stubPlugins) Page(_ context.Context, _, page string) (string, error) {
	if page == "gone.html" {
		return "", service.ErrPluginPage
	}
	return "<h1>Report</h1>", s.err
}
func (s *stubPlugins) Records(_ context.Context, _, _, since string, _ int) ([]service.PluginRecordView, error) {
	return []service.PluginRecordView{{ID: "rec_1", Tool: "note", Input: json.RawMessage(`{"since":"` + since + `"}`)}}, s.err
}
func (s *stubPlugins) File(_ context.Context, _, _, id string) (*service.PluginFileOpen, error) {
	if id != "file_1" {
		return nil, store.ErrNotFound
	}
	f, err := os.CreateTemp(s.dir, "file")
	if err != nil {
		return nil, err
	}
	_, _ = f.WriteString("PNG")
	_, _ = f.Seek(0, 0)
	return &service.PluginFileOpen{PluginFileView: service.PluginFileView{ID: id, Size: 3, MediaType: "image/png"}, File: f}, nil
}
func (s *stubPlugins) Run(_ context.Context, _, _, action string, args map[string]json.RawMessage) (*service.PluginRun, error) {
	s.args = args
	return &service.PluginRun{Action: action, Stdout: "{}"}, s.err
}
func (s *stubPlugins) PutValue(_ context.Context, _, _, key string, value json.RawMessage) (*store.PluginValue, error) {
	s.value = string(value)
	return &store.PluginValue{Key: key, Value: s.value, UpdatedAt: "now"}, s.err
}

func pluginRequest(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func TestPluginAPI(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := pluginRequest(srv, http.MethodGet, "/api/settings/plugins", ""); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the service: %d", got.Code)
	}
	plugins := &stubPlugins{dir: t.TempDir()}
	srv.SetPluginService(plugins)
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/api/settings/plugins", "", 200, `"dir":"/plugins"`},
		{"PUT", "/api/settings/plugins/report", `{"enabled":false}`, 200, `"name":"report"`},
		{"PUT", "/api/settings/plugins/report", `{}`, 400, ""},
		{"PUT", "/api/settings/plugins/other", `{"enabled":false}`, 404, ""},
		{"GET", "/api/agents/t1/plugins/report/page", "", 200, `Report`},
		{"POST", "/api/agents/t1/plugins/report/actions/run", `{"args":{"from":"abc"}}`, 200, `"action":"run"`},
		{"POST", "/api/agents/t1/plugins/report/actions/run", `nonsense`, 400, ""},
		{"PUT", "/api/agents/t1/plugins/report/values/last", `{"a":1}`, 200, `"value":{"a":1}`},
		{"GET", "/api/agents/t1/plugins/report/page?page=gone.html", "", 404, ""},
		{"GET", "/api/agents/t1/plugins/report/records?since=rec_0", "", 200, `"input":{"since":"rec_0"}`},
		{"GET", "/api/agents/t1/plugins/report/files/file_1", "", 200, "PNG"},
		{"GET", "/api/agents/t1/plugins/report/files/file_2", "", 404, ""},
	} {
		got := pluginRequest(srv, tc.method, tc.path, tc.body)
		if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.want) {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, got.Code, got.Body.String())
		}
	}
	if string(plugins.args["from"]) != `"abc"` || plugins.value != `{"a":1}` {
		t.Errorf("args %s, value %s", plugins.args, plugins.value)
	}
	for err, status := range map[error]int{
		service.ErrPluginNotFound: 404, service.ErrPluginAction: 404, store.ErrNotFound: 404, service.ErrPluginArgs: 400,
		service.ErrPluginBusy: 409, service.ErrPluginNoWorkTree: 409, service.ErrPluginRequires: 409, service.ErrPluginSandbox: 503,
	} {
		plugins.err = fmt.Errorf("%w: why", err)
		if got := pluginRequest(srv, "POST", "/api/agents/t1/plugins/report/actions/run", "{}"); got.Code != status || !strings.Contains(got.Body.String(), "why") {
			t.Errorf("%v: %d %s", err, got.Code, got.Body.String())
		}
	}
}
