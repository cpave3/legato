package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/jira"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// A Jira issue's open blockers reach its card, and leave it when they are
// done, though that changes nothing of the issue itself: Jira dates a status
// change on the blocker alone.
func TestJiraBlockersReachTheCardAndLeaveIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	category := "new"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"issues":[{"key":"P-2","fields":{"summary":"Two","updated":"2025-01-01T00:00:00.000+0000",
			"status":{"name":"In Progress","statusCategory":{"key":"indeterminate"}},"issuetype":{"name":"Task"},
			"issuelinks":[{"type":{"name":"Blocks","inward":"is blocked by","outward":"blocks"},"inwardIssue":{"key":"P-7","fields":{"status":{"name":"x","statusCategory":{"key":%q}}}}}]}}],"isLast":true}`, category)
	}))
	defer srv.Close()
	db, bus := storetest.New(t), events.New()
	provider, key := "jira", "P-2"
	if err := db.CreateTask(ctx, store.Task{ID: key, Title: "Two", Status: "Doing", Provider: &provider, RemoteID: &key, CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	sync := NewSyncService(db, bus, NewJiraProvider(jira.NewProvider(srv.URL, "a@b.com", "tok", time.Minute)), "", nil, time.Minute, false)
	refreshed := bus.Subscribe(events.EventCardsRefreshed)
	for _, tc := range []struct {
		name, category, blockedBy string
		changed                   []string
	}{
		{"its first sync", "new", "P-7", []string{key}},
		{"nothing changed", "indeterminate", "P-7", []string{}},
		{"the blocker is done", "done", "", []string{key}},
		{"the blocker is open again", "new", "P-7", []string{key}},
	} {
		category = tc.category
		if _, err := sync.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		task, err := db.GetTask(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		meta := parseRemoteMeta(task.RemoteMeta)
		if meta.BlockedBy != tc.blockedBy || meta.StatusCategory != "indeterminate" {
			t.Errorf("%s: blocked by %q, category %q; want %q", tc.name, meta.BlockedBy, meta.StatusCategory, tc.blockedBy)
		}
		if p, _ := (<-refreshed).Payload.(events.CardsPayload); !slices.Equal(p.TaskIDs, tc.changed) {
			t.Errorf("%s: changed %v, want %v", tc.name, p.TaskIDs, tc.changed)
		}
	}
}
