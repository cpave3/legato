package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// An access token that has run out on the service's clock is refreshed.
func TestAReplyAfterTheAccessTokenRunsOutRefreshesIt(t *testing.T) {
	t.Parallel()
	f := newReplyFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Reply(ctx, "t1", "ex-1", CaseReplyInput{DelegationID: "dl-1", Outcome: "done", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Hour)
	if res, err := f.svc.Reply(ctx, "t1", "ex-1", CaseReplyInput{DelegationID: "dl-1", Outcome: "done", Text: "y"}); err != nil || res.State != "sent" || f.argus.refreshes != 2 {
		t.Fatalf("reply = %+v, %v after %d refreshes; want a second refresh", res, err, f.argus.refreshes)
	}
}

// Argus refusing a fresh token disconnects the integration and drops the
// token in hand, so the reply after reconnecting refreshes first.
func TestARefusedFreshTokenDisconnectsAndDropsTheTokenInHand(t *testing.T) {
	t.Parallel()
	f := newReplyFixture(t)
	ctx := context.Background()
	f.argus.replyStatus = []int{401, 401}
	res, err := f.svc.Reply(ctx, "t1", "ex-1", CaseReplyInput{DelegationID: "dl-1", Outcome: "done", Text: "x"})
	if err != nil || res.State != "queued" {
		t.Fatalf("reply = %+v, %v", res, err)
	}
	in, _ := f.store.GetIntegration(ctx, "argus")
	if in.State != store.IntegrationDisconnected {
		t.Fatalf("state = %s", in.State)
	}
	if _, err := f.svc.accessToken(ctx, false); !errors.Is(err, ErrIntegrationDisconnected) {
		t.Fatalf("token while disconnected: %v", err)
	}
	refreshes := f.argus.refreshes
	_ = f.store.SaveIntegration(ctx, *in)
	f.now = f.now.Add(time.Minute)
	f.svc.SendDue(ctx)
	if len(f.argus.replies) != 1 || f.argus.refreshes != refreshes+1 {
		t.Fatalf("replies %d, refreshes %d (were %d); want it sent with a fresh token", len(f.argus.replies), f.argus.refreshes, refreshes)
	}
}

// Each way the connection breaks (a dead refresh token, a refused fresh
// token) is published, so what shows delegations and their replies is
// redrawn.
func TestADisconnectIsPublished(t *testing.T) {
	t.Parallel()
	for name, setup := range map[string]func(f *replyFixture){
		"a dead refresh token":  func(f *replyFixture) { f.argus.refresh = "something-else" },
		"a refused fresh token": func(f *replyFixture) { f.argus.replyStatus = []int{401, 401} },
	} {
		f := newReplyFixture(t)
		bus := events.New()
		changes := bus.Subscribe(events.EventDelegationChanged)
		f.svc.opts.Bus = bus
		setup(f)
		if _, err := f.svc.Reply(context.Background(), "t1", "ex-1", CaseReplyInput{DelegationID: "dl-1", Outcome: "done", Text: "x"}); err != nil {
			t.Fatal(err)
		}
		published := false
		for len(changes) > 0 {
			if e := <-changes; e.Payload == "" {
				published = true
			}
		}
		if !published {
			t.Errorf("%s: no change was published for the disconnect", name)
		}
	}
}
