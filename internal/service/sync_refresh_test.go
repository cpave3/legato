package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// A Jira card's ticket read now: the card takes its current summary and
// text, and keeps its column.
func TestRefreshingAJiraCardTakesTheTicketsCurrentText(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	createSyncedTask(t, s, "TEST-1", "Old summary", "Doing", "In Progress", time.Now().Add(-time.Hour), nil)
	provider.tickets = []RemoteTicket{{ID: "TEST-1", Summary: "New summary", DescriptionMD: "Do the new thing.", Status: "Done", UpdatedAt: time.Now()}}

	got, err := svc.RefreshTicket(ctx, "TEST-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "New summary" || got.RemoteDescriptionMD != "Do the new thing." {
		t.Errorf("refreshed %q: %q", got.Title, got.RemoteDescriptionMD)
	}
	stored, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "New summary" || stored.RemoteDescriptionMD != "Do the new thing." {
		t.Errorf("the card holds %q: %q", stored.Title, stored.RemoteDescriptionMD)
	}
	if stored.Status != "Doing" {
		t.Errorf("the card moved to %s: a refresh leaves the column to the sync", stored.Status)
	}
}

// Read without saving, the card's copy stays as it was.
func TestReadingAJiraCardsTicketWithoutSavingLeavesTheCard(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	createSyncedTask(t, s, "TEST-1", "Old summary", "Doing", "In Progress", time.Now().Add(-time.Hour), nil)
	provider.tickets = []RemoteTicket{{ID: "TEST-1", Summary: "New summary", DescriptionMD: "Do the new thing.", UpdatedAt: time.Now()}}

	got, err := svc.RefreshTicket(ctx, "TEST-1", false)
	if err != nil || got.RemoteDescriptionMD != "Do the new thing." {
		t.Fatalf("read %+v, %v", got, err)
	}
	if stored, _ := s.GetTask(ctx, "TEST-1"); stored.Title != "Old summary" || stored.RemoteDescriptionMD != "" {
		t.Errorf("the card holds %q: %q", stored.Title, stored.RemoteDescriptionMD)
	}
}

// A Burnlite card's ticket read now: its Description, Plan and Checklist.
func TestRefreshingABurnliteCardTakesTheTasksCurrentText(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-3", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	reader.tasks["EST-3"].Description = "What and why, changed."
	reader.tasks["EST-3"].Plan = "1. Do it differently."

	got, err := svc.(TicketRefresher).RefreshTicket(ctx, "EST-3", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"What and why, changed.", "## Plan\n\n1. Do it differently.", "- [x] first"} {
		if !strings.Contains(got.RemoteDescriptionMD, want) {
			t.Errorf("refreshed text lacks %q:\n%s", want, got.RemoteDescriptionMD)
		}
	}
	if stored, _ := s.GetTask(ctx, "EST-3"); stored.RemoteDescriptionMD != got.RemoteDescriptionMD {
		t.Errorf("the card holds:\n%s", stored.RemoteDescriptionMD)
	}
}

// A source that cannot be reached leaves the card as it was.
func TestARefreshFromAnUnreachableSourceFailsAndLeavesTheCard(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	createSyncedTask(t, s, "TEST-1", "Old summary", "Doing", "In Progress", time.Now(), nil)
	provider.getErr = errors.New("jira: 503 Service Unavailable")

	if _, err := svc.RefreshTicket(ctx, "TEST-1", true); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("refresh: %v", err)
	}
	if stored, _ := s.GetTask(ctx, "TEST-1"); stored.Title != "Old summary" {
		t.Errorf("the card holds %q", stored.Title)
	}
}

// A plain task is not a ticket; a ticket whose source Legato has no
// connection to here is not one it can read.
func TestRefreshingAPlainTaskOrAnUnconnectedProvidersSaysWhy(t *testing.T) {
	t.Parallel()
	svc, s := newSourcesTest(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "plain", Title: "Fix it", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	createProviderTask(t, s, "jira", "TEST-1", "Backlog", time.Now())
	refresher := svc.(TicketRefresher)
	if _, err := refresher.RefreshTicket(ctx, "plain", true); !errors.Is(err, ErrNotATicket) {
		t.Errorf("a plain task: %v", err)
	}
	if _, err := refresher.RefreshTicket(ctx, "TEST-1", true); !errors.Is(err, ErrNoTicketSource) {
		t.Errorf("no Jira source: %v", err)
	}
}
