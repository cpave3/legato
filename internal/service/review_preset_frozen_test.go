package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func presetTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func wantLegatoV1(t *testing.T) ResolvedReviewPreset {
	t.Helper()
	want, err := BuiltinReviewModules().Resolve(LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	return want
}

// wantFrozenLegatoV1 holds that a loop froze legato-v1 and its digest.
func wantFrozenLegatoV1(t *testing.T, l *store.ReviewLoop) {
	t.Helper()
	want := wantLegatoV1(t)
	got, ok := l.FrozenPreset()
	if !ok || got.Name != ReviewPresetLegatoV1 || got.Digest != want.Digest() || got.Resolved != string(want.Canonical()) {
		t.Fatalf("loop %s froze %+v (%v), want legato-v1 at %s", l.ID, got, ok, want.Digest())
	}
}

func TestARunLoopFreezesLegatoV1WhenItOpens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := presetTestStore(t)
	createTask(t, db, "run-task")
	run := reviewRun{RunID: "wr-1", StepID: "review", AttemptID: "att-1", Repo: "acme/widget", PR: 7, Scope: ReviewScopePR}
	if err := openReviewRun(ctx, db, "run-task", run, ReviewPassSettings{}, nil); err != nil {
		t.Fatal(err)
	}
	loop, err := db.CurrentReviewLoop(ctx, "run-task")
	if err != nil || loop == nil {
		t.Fatal(loop, err)
	}
	wantFrozenLegatoV1(t, loop)
}

func TestAHandoffLoopFreezesLegatoV1WhenItOpens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := presetTestStore(t)
	svc := NewReviewPassService(db, ReviewPassOptions{})
	for _, card := range []string{"run-card", "hosted-card"} {
		createTask(t, db, card)
	}
	// Through the engine, as a handoff's review-loop run opens it.
	of := store.HandoffOfCard{MainInstanceID: "main-1", HandoffID: "h-1", Repo: "acme/widget"}
	if _, _, err := svc.Open(ctx, store.HandoffRunReviewLoopOpen("run-card", of, "wr-1", ReviewLoopOpenStepID, "{}")); err != nil {
		t.Fatal(err)
	}
	// And by the store itself, the first write to a card with no loop.
	if err := db.SaveHandoffReview(ctx, store.HandoffReview{TaskID: "hosted-card", UpdatedAt: "2026-12-12T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	for _, card := range []string{"run-card", "hosted-card"} {
		loop, err := db.CurrentReviewLoop(ctx, card)
		if err != nil || loop == nil {
			t.Fatal(card, loop, err)
		}
		wantFrozenLegatoV1(t, loop)
		got, err := svc.loopPreset(ctx, card)
		if err != nil || got.Digest() != wantLegatoV1(t).Digest() {
			t.Fatalf("%s: loopPreset = %s, %v", card, got.Digest(), err)
		}
	}
}

func TestALoopFromBeforePresetsReadsAsLegatoV1(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := presetTestStore(t) // no engine: the store freezes nothing
	createTask(t, db, "old-card")
	if _, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun,
		RunID: "wr-old", StepPath: "review", HostTask: "old-card", Repo: "acme/widget"}}); err != nil {
		t.Fatal(err)
	}
	loop, _ := db.CurrentReviewLoop(ctx, "old-card")
	if _, ok := loop.FrozenPreset(); ok {
		t.Fatalf("the loop froze a preset: %+v", loop)
	}
	svc := &ReviewPassService{db: db}
	want := wantLegatoV1(t).Digest()
	for _, card := range []string{"old-card", "no-loop-card"} {
		got, err := svc.loopPreset(ctx, card)
		if err != nil || got.Name != ReviewPresetLegatoV1 || got.Digest() != want {
			t.Fatalf("%s: loopPreset = %q %s, %v", card, got.Name, got.Digest(), err)
		}
	}
	if got := reviewPassPresetDigest(store.ReviewLoopPass{}); got != want {
		t.Fatalf("an older pass's digest = %q, want %q", got, want)
	}
}

func TestALoopFrozenWithAPresetThereIsNotIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := presetTestStore(t)
	createTask(t, db, "card")
	open := store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun,
		RunID: "wr-1", StepPath: "review", HostTask: "card", Repo: "acme/widget"}}
	open.Loop.FreezePreset(store.ReviewLoopPreset{Name: "strict", Digest: "sha256:00", Resolved: "{}"})
	if _, _, err := db.OpenReviewLoop(ctx, open); err != nil {
		t.Fatal(err)
	}
	if _, err := (&ReviewPassService{db: db}).loopPreset(ctx, "card"); !errors.Is(err, ErrUnknownReviewPreset) {
		t.Fatalf("err = %v, want ErrUnknownReviewPreset", err)
	}
}
