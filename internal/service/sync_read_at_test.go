package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// A pull that worked records when the provider's tickets were read, for the
// work items whose tickets are from it; one that failed does not.
func TestSyncRecordsWhenTicketsWereRead(t *testing.T) {
	t.Parallel()
	svc, db, provider, _ := newTestSync(t)
	ctx := context.Background()
	read := func() time.Time {
		t.Helper()
		at, err := db.GetInstanceValue(ctx, ticketReadKey("jira"))
		if err != nil {
			t.Fatal(err)
		}
		return storeTime(at)
	}
	createSyncedTask(t, db, "TEST-1", "A ticket", "Backlog", "To Do", time.Now(), nil)
	provider.searchErr = errors.New("down")
	_, _ = svc.Sync(ctx)
	if at := read(); !at.IsZero() {
		t.Fatalf("a failed pull recorded %s", at)
	}
	provider.searchErr = nil
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if age := time.Since(read()); age < 0 || age > time.Minute {
		t.Fatalf("read %s ago, want now", age)
	}
}

// A sync names the cards it changed: none, when it changed none.
func TestSyncNamesTheCardsItChanged(t *testing.T) {
	t.Parallel()
	svc, db, provider, bus := newTestSync(t)
	ctx := context.Background()
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, id := range []string{"TEST-1", "TEST-2", "TEST-3"} {
		createSyncedTask(t, db, id, "A ticket", "Backlog", "To Do", at, nil)
	}
	ticket := func(id string, updated time.Time) RemoteTicket {
		return RemoteTicket{ID: id, Summary: "A ticket", Status: "To Do", UpdatedAt: updated}
	}
	refreshed := bus.Subscribe(events.EventCardsRefreshed)
	sync := func() []string {
		t.Helper()
		if _, err := svc.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		p, ok := (<-refreshed).Payload.(events.CardsPayload)
		if !ok || p.TaskIDs == nil {
			t.Fatalf("payload %+v, want the cards", p)
		}
		return p.TaskIDs
	}
	// One is newer, one is gone.
	provider.tickets = []RemoteTicket{ticket("TEST-1", at.Add(time.Minute)), ticket("TEST-2", at)}
	if got := sync(); !slices.Equal(got, []string{"TEST-1", "TEST-3"}) {
		t.Errorf("changed %v", got)
	}
	if got := sync(); len(got) != 0 {
		t.Errorf("nothing changed, but %v", got)
	}
	// The one that was gone is back, as it was.
	provider.tickets = append(provider.tickets, ticket("TEST-3", at))
	if got := sync(); !slices.Equal(got, []string{"TEST-3"}) {
		t.Errorf("back: %v", got)
	}
}
