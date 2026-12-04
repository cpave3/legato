package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type fakeCloneHooks struct {
	view  service.CloneHookView
	again int
	log   []byte
	err   error
}

func (f *fakeCloneHooks) View(_ context.Context, id int64) (service.CloneHookView, error) {
	f.view.CloneID = id
	return f.view, f.err
}

func (f *fakeCloneHooks) Again(_ context.Context, id int64) (service.CloneHookView, error) {
	f.again++
	f.view.CloneID = id
	return f.view, f.err
}

func (f *fakeCloneHooks) Log(_ context.Context, id int64) ([]byte, error) { return f.log, f.err }

func TestACloneHookIsShownRunAgainAndItsOutputRead(t *testing.T) {
	t.Parallel()
	hooks := &fakeCloneHooks{view: service.CloneHookView{Repo: "acme/widget", Configured: true, OnFailure: "refuse", HasLog: true,
		Record: &service.CloneHookRecord{State: service.CloneHookFailed, ExitCode: 2}}, log: []byte("SECRET-123\n")}
	srv := New(nil, nil, nil, ":0")
	srv.SetCloneHookService(hooks)

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		var got struct {
			CloneID    int64 `json:"clone_id"`
			Configured bool  `json:"configured"`
			HasLog     bool  `json:"has_log"`
			Record     struct {
				State    string `json:"state"`
				ExitCode int    `json:"exit_code"`
			} `json:"record"`
		}
		status := serveJSON(t, srv, method, "/api/job-clones/3/hook", "", &got)
		if status != http.StatusOK || got.CloneID != 3 || !got.Configured || !got.HasLog || got.Record.State != "failed" || got.Record.ExitCode != 2 {
			t.Errorf("%s: status %d, %+v", method, status, got)
		}
	}
	if hooks.again != 1 {
		t.Errorf("ran again %d times", hooks.again)
	}

	rec := callAs(srv, "", http.MethodGet, "/api/job-clones/3/hook/log", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "SECRET-123\n" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("log: %d %q %v", rec.Code, rec.Body, rec.Header())
	}

	for err, want := range map[error]int{service.ErrNoCloneHook: http.StatusConflict, store.ErrNotFound: http.StatusNotFound} {
		hooks.err = err
		for _, path := range []string{"/api/job-clones/3/hook", "/api/job-clones/3/hook/log"} {
			method := http.MethodPost
			if strings.HasSuffix(path, "/log") {
				method = http.MethodGet
			}
			if status := serveJSON(t, srv, method, path, "", nil); status != want {
				t.Errorf("%v at %s: status %d, want %d", err, path, status, want)
			}
		}
	}
	if status := serveJSON(t, srv, http.MethodPost, "/api/job-clones/x/hook", "", nil); status != http.StatusBadRequest {
		t.Errorf("a bad id: status %d", status)
	}
	if status := serveJSON(t, srv, http.MethodDelete, "/api/job-clones/3/hook", "", nil); status != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: status %d", status)
	}
	if status := serveJSON(t, New(nil, nil, nil, ":0"), http.MethodGet, "/api/job-clones/3/hook", "", nil); status != http.StatusServiceUnavailable {
		t.Errorf("without the service: status %d", status)
	}
}

// The hook's output may echo a secret: the Reeve's token reads the hook's
// state, but its output only with the operator's approval.
func TestTheReeveReadsACloneHooksOutputOnlyWithApproval(t *testing.T) {
	t.Parallel()
	srv, db := reeveServer(t)
	srv.SetCloneHookService(&fakeCloneHooks{log: []byte("SECRET-123\n")})
	rec := callAs(srv, "secret", http.MethodPost, "/api/reeve/sessions", `{}`)
	var started store.ReeveSession
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	row, _ := db.GetReeveSession(context.Background(), started.TaskID)

	if rec := callAs(srv, row.APIToken, http.MethodGet, "/api/job-clones/3/hook", ""); rec.Code != http.StatusOK {
		t.Errorf("the hook's state: %d %s", rec.Code, rec.Body)
	}
	rec = callAs(srv, row.APIToken, http.MethodGet, "/api/job-clones/3/hook/log", "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "needs_approval") || strings.Contains(rec.Body.String(), "SECRET-123") {
		t.Errorf("the hook's output: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, row.APIToken, http.MethodPost, "/api/job-clones/3/hook", ""); rec.Code != http.StatusForbidden {
		t.Errorf("running it again: %d %s", rec.Code, rec.Body)
	}
}
