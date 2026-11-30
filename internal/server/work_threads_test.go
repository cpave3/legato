package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestAThreadTiedToNoWorkIsTiedToACard(t *testing.T) {
	t.Parallel()
	srv, db := conditionsServer(t)
	if err := db.ApplyWorkLinks(context.Background(), []store.WorkLink{{Kind: store.WorkLinkRun, ThreadID: "wr-1"}, {Kind: store.WorkLinkRun, ThreadID: "wr-2", TaskID: "t2"}}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		says               string
	}{
		{http.MethodGet, "/t1/threads", "", http.StatusMethodNotAllowed, ""},
		{http.MethodPost, "/t1/threads", `not json`, http.StatusBadRequest, "thread_id"},
		{http.MethodPost, "/t1/threads", `{"kind": "run"}`, http.StatusBadRequest, "thread_id"},
		{http.MethodPost, "/t1/threads", `{"kind": "pr", "thread_id": "o/r#1"}`, http.StatusBadRequest, "pr"},
		{http.MethodPost, "/t1/threads", `{"kind": "run", "thread_id": "wr-2"}`, http.StatusNotFound, "wr-2"},
		{http.MethodPost, "/nope/threads", `{"kind": "run", "thread_id": "wr-1"}`, http.StatusNotFound, "nope"},
		{http.MethodPost, "/t1/threads", `{"kind": "run", "thread_id": "wr-1"}`, http.StatusOK, "ok"},
		{http.MethodPost, "/t2/threads", `{"kind": "run", "thread_id": "wr-1"}`, http.StatusOK, "ok"},
		{http.MethodPost, "/away/threads", `{"kind": "run", "thread_id": "wr-1"}`, http.StatusConflict, "away"},
	} {
		rec := callAs(srv, "secret", tc.method, "/api/work-items"+tc.path, tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%s %s %s: %d %s, want %d %q", tc.method, tc.path, tc.body, rec.Code, rec.Body, tc.status, tc.says)
		}
	}
	link, err := db.GetWorkLink(context.Background(), store.WorkLinkRun, "wr-1")
	if err != nil || link.TaskID != "t2" {
		t.Errorf("link %+v, %v", link, err)
	}
}
