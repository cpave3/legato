package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"github.com/cpave3/legato/internal/service"
)

type fakeCodeEval struct {
	status service.CodeEvalStatus
	calls  chan string
	err    error
}

func (f *fakeCodeEval) Status(context.Context) service.CodeEvalStatus { return f.status }
func (f *fakeCodeEval) Check(context.Context) (service.CodeEvalStatus, error) {
	return f.status, nil
}
func (f *fakeCodeEval) Start(_ context.Context, version string, takeOver bool) (service.CodeEvalStatus, error) {
	if f.err != nil {
		return f.status, f.err
	}
	if takeOver {
		f.calls <- "manage"
	} else {
		f.calls <- "install " + version
	}
	st := f.status
	st.Installing = true
	return st, nil
}
func (f *fakeCodeEval) Rollback(context.Context) error { return f.err }
func (f *fakeCodeEval) Unpin(context.Context) error    { return f.err }

func codeEvalServer(t *testing.T, status service.CodeEvalStatus) (*Server, *fakeCodeEval) {
	t.Helper()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	fake := &fakeCodeEval{status: status, calls: make(chan string, 1)}
	srv.SetCodeEvalService(fake)
	return srv, fake
}

func waitCall(t *testing.T, calls chan string) string {
	t.Helper()
	select {
	case c := <-calls:
		return c
	case <-time.After(time.Second):
		t.Fatal("nothing was started")
		return ""
	}
}

func TestCodeEvalSaysWhereItStands(t *testing.T) {
	t.Parallel()
	srv, _ := codeEvalServer(t, service.CodeEvalStatus{State: service.CodeEvalManaged, Version: "0.11.0"})
	rec := callUpdates(srv, http.MethodGet, "/api/codeeval", "")
	var got service.CodeEvalStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Version != "0.11.0" {
		t.Fatalf("GET /api/codeeval: %d %s", rec.Code, rec.Body)
	}
	bare := New(nil, nil, nil, ":0")
	bare.SetAuthToken("secret")
	if rec := callUpdates(bare, http.MethodGet, "/api/codeeval", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("without the service: %d", rec.Code)
	}
}

func TestCodeEvalInstallStartsInTheBackground(t *testing.T) {
	t.Parallel()
	srv, fake := codeEvalServer(t, service.CodeEvalStatus{State: service.CodeEvalManaged})
	if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/install", `{"version":"v0.10.0"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST install: %d %s", rec.Code, rec.Body)
	}
	if c := waitCall(t, fake.calls); c != "install v0.10.0" {
		t.Fatalf("started %q", c)
	}
	if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/install", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("POST install without a body: %d %s", rec.Code, rec.Body)
	}
	if c := waitCall(t, fake.calls); c != "install " {
		t.Fatalf("started %q", c)
	}
	if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/install", `{"version":"../x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("POST install of a bad version: %d", rec.Code)
	}
}

// What the service refuses at once is 409; a started install answers 202
// with the status already installing.
func TestCodeEvalInstallRefusalsAreConflicts(t *testing.T) {
	t.Parallel()
	for _, refusal := range []error{service.ErrCodeEvalManual, service.ErrCodeEvalPinned, service.ErrCodeEvalInstalling, codeevalrelease.ErrUnsupportedPlatform} {
		srv, fake := codeEvalServer(t, service.CodeEvalStatus{State: service.CodeEvalManaged})
		fake.err = refusal
		if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/install", ""); rec.Code != http.StatusConflict {
			t.Errorf("install refused with %v: %d", refusal, rec.Code)
		}
	}
	srv, fake := codeEvalServer(t, service.CodeEvalStatus{State: service.CodeEvalManual})
	rec := callUpdates(srv, http.MethodPost, "/api/codeeval/manage", "")
	var got service.CodeEvalStatus
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !got.Installing {
		t.Fatalf("POST manage: %d %s", rec.Code, rec.Body)
	}
	if c := waitCall(t, fake.calls); c != "manage" {
		t.Fatalf("started %q", c)
	}
}

func TestCodeEvalRollbackWithNothingToGoBackTo(t *testing.T) {
	t.Parallel()
	srv, fake := codeEvalServer(t, service.CodeEvalStatus{State: service.CodeEvalManaged})
	fake.err = service.ErrNoLastGood
	if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/rollback", ""); rec.Code != http.StatusConflict {
		t.Fatalf("POST rollback: %d", rec.Code)
	}
	fake.err = nil
	if rec := callUpdates(srv, http.MethodPost, "/api/codeeval/unpin", ""); rec.Code != http.StatusOK {
		t.Fatalf("POST unpin: %d", rec.Code)
	}
}
