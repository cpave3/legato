package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/burnlite"
)

type ticketFixture struct {
	ticketProvider
	task    burnlite.Task
	writes  int
	lost    bool
	refusal error
}

func (f *ticketFixture) GetTask(context.Context, string) (*burnlite.Task, error) { return &f.task, nil }
func (f *ticketFixture) UpdateTask(_ context.Context, edit burnlite.TaskEdit) error {
	f.writes++
	if f.refusal != nil {
		return f.refusal
	}
	if f.lost {
		return errors.New("token=secret123")
	}
	(*f.task.Revision)++
	return nil
}
func TestReeveTicketWriteGuards(t *testing.T) {
	t.Parallel()
	db, ctx := burnliteCloseFixture(t)
	current := 3
	fake := &ticketFixture{task: burnlite.Task{Key: "DEM-8", Revision: &current, ClaimHolder: "other"}}
	rev := 2
	text := "refined"
	q := TicketRequest{Provider: "burnlite", Action: "update", Project: "DEM", Key: "DEM-8", Revision: &rev, Description: &text, Holder: "review", RequestID: "edit-1", Reason: "refine"}
	if _, err := q.apply(ctx, db, fake); err == nil {
		t.Fatal("stole claim")
	}
	fake.task.ClaimHolder = "review"
	if _, err := q.apply(ctx, db, fake); err == nil || fake.writes > 0 {
		t.Fatal("stale edit")
	}
	fake.task.Revision = nil
	rev = 0
	if _, err := q.apply(ctx, db, fake); err == nil || fake.writes > 0 {
		t.Fatal("missing revision treated as zero")
	}
	fake.task.Revision = &current
	rev = 3
	for range 2 {
		out, err := q.apply(ctx, db, fake)
		if err != nil || out.Key != "DEM-8" || out.Revision != 4 {
			t.Fatal(out, err)
		}
	}
	if fake.writes != 1 {
		t.Fatal(fake.writes)
	}
	fake.lost = true
	rev = 4
	q.RequestID = "edit-2"
	for range 2 {
		_, err := q.apply(ctx, db, fake)
		if err == nil || !strings.Contains(err.Error(), "uncertain") || strings.Contains(err.Error(), "secret123") {
			t.Fatal(err)
		}
	}
	if fake.writes != 2 {
		t.Fatal(fake.writes)
	}
	q.Action = "link"
	q.Description = nil
	q.AddBlockers = []string{"OTHER-1"}
	if err := q.Validate(); err == nil {
		t.Fatal("cross-project blocker")
	}
}

func TestReeveTicketWriteRetryAfterRefusal(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"stale_write", "already_claimed", "validation", "cycle", "not_found", "insufficient_scope", "internal", "unknown", "future_error"} {
		t.Run(code, func(t *testing.T) {
			db, ctx := burnliteCloseFixture(t)
			current, revision := 3, 3
			fake := &ticketFixture{task: burnlite.Task{Key: "DEM-8", Revision: &current}, refusal: &burnlite.Error{Code: code, Message: "provider refused"}}
			q := TicketRequest{Provider: "burnlite", Action: "update", Project: "DEM", Key: "DEM-8", Revision: &revision, Name: "Revised", Holder: "review", RequestID: "r1", Reason: "refine"}
			_, first := q.apply(ctx, db, fake)
			fake.refusal = nil
			got, retry := q.apply(ctx, db, fake)
			switch code {
			case "internal", "unknown", "future_error":
				if !errors.Is(first, errUncertainTicket) || !errors.Is(retry, errUncertainTicket) || fake.writes != 1 {
					t.Fatalf("expected one uncertain write, got %d writes, %v then %v", fake.writes, first, retry)
				}
			default:
				if first == nil || errors.Is(first, errUncertainTicket) || retry != nil || got.Revision != 4 || fake.writes != 2 {
					t.Fatalf("expected refusal then success, got %d writes, %v then %v (%+v)", fake.writes, first, retry, got)
				}
			}
		})
	}
}
