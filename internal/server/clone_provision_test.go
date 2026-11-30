package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/engine/clonesetup"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type fakeCloneProvision struct {
	view service.CloneProvisionView
	told []bool
	err  error
}

func (f *fakeCloneProvision) View(_ context.Context, id int64) (service.CloneProvisionView, error) {
	f.view.CloneID = id
	return f.view, f.err
}

func (f *fakeCloneProvision) Again(_ context.Context, id int64, tell bool) (service.CloneProvisionView, error) {
	f.told = append(f.told, tell)
	f.view.CloneID = id
	return f.view, f.err
}

func TestACloneIsShownAndProvisionedAgain(t *testing.T) {
	t.Parallel()
	given := &service.CloneProvision{File: ".yggdrasil.toml", Report: clonesetup.Report{Copied: []string{".env.local"}}, Commands: 1}
	provision := &fakeCloneProvision{view: service.CloneProvisionView{Repo: "acme/widget", Mode: "on", Provision: given, Commands: service.CloneCommandsFailed}}
	srv := New(nil, nil, nil, ":0")
	srv.SetCloneProvisionService(provision)

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		var got struct {
			CloneID   int64  `json:"clone_id"`
			Mode      string `json:"mode"`
			Commands  string `json:"commands"`
			Provision struct {
				File   string   `json:"file"`
				Copied []string `json:"copied"`
			} `json:"provision"`
		}
		status := serveJSON(t, srv, method, "/api/job-clones/3/provision", "", &got)
		if status != http.StatusOK || got.CloneID != 3 || got.Mode != "on" || got.Commands != "failed" || len(got.Provision.Copied) != 1 || got.Provision.File == "" {
			t.Errorf("%s: status %d, %+v", method, status, got)
		}
	}
	if len(provision.told) != 1 || !provision.told[0] {
		t.Errorf("told %v, want the clone's agents told once", provision.told)
	}

	for err, want := range map[error]int{service.ErrProvisionOff: http.StatusConflict, store.ErrNotFound: http.StatusNotFound} {
		provision.err = err
		if status := serveJSON(t, srv, http.MethodPost, "/api/job-clones/3/provision", "", nil); status != want {
			t.Errorf("%v: status %d, want %d", err, status, want)
		}
	}
	if status := serveJSON(t, srv, http.MethodPost, "/api/job-clones/x/provision", "", nil); status != http.StatusBadRequest {
		t.Errorf("a bad id: status %d", status)
	}
	if status := serveJSON(t, srv, http.MethodDelete, "/api/job-clones/3/provision", "", nil); status != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: status %d", status)
	}
	if status := serveJSON(t, New(nil, nil, nil, ":0"), http.MethodGet, "/api/job-clones/3/provision", "", nil); status != http.StatusServiceUnavailable {
		t.Errorf("without the service: status %d", status)
	}
}
