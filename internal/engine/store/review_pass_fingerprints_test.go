package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestReviewPassFingerprintsAreRecordedPerPullRequestAndReplaced(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	first := []ReviewPassFingerprint{
		{PR: 8, BaseSHA: "b8", HeadSHA: "h8", Path: "z.go", Status: "M", PatchID: "p3"},
		{PR: 7, BaseSHA: "b7", HeadSHA: "h7", Path: "new.go", OldPath: "old.go", Status: "R", PatchID: "p1"},
		{PR: 7, BaseSHA: "b7", HeadSHA: "h7", Path: "blob.bin", Status: "M", Binary: true, PatchID: "p2"},
	}
	if err := s.RecordReviewPassFingerprints(ctx, "run-task", 1, first); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReviewPassFingerprints(ctx, "run-task", 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []ReviewPassFingerprint{first[2], first[1], first[0]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	again := []ReviewPassFingerprint{{PR: 7, BaseSHA: "b7", HeadSHA: "h9", Path: "a.go", Status: "A", PatchID: "p9"}}
	if err := s.RecordReviewPassFingerprints(ctx, "run-task", 1, again); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReviewPassFingerprints(ctx, "run-task", 1); !reflect.DeepEqual(got, again) {
		t.Fatalf("after recording again: %+v; want %+v", got, again)
	}
}

func TestReviewPassFingerprintsNeedThePass(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	err := s.RecordReviewPassFingerprints(context.Background(), "run-task", 2, []ReviewPassFingerprint{{PR: 7, Path: "a", Status: "A", PatchID: "p"}})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("recording an unknown pass: %v; want ErrNotFound", err)
	}
	if got, err := s.ReviewPassFingerprints(context.Background(), "run-task", 2); err != nil || len(got) != 0 {
		t.Fatalf("reading an unknown pass: %v, %v; want none", got, err)
	}
}

func TestAPassPinnedAgainLosesItsDiscardedFingerprints(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.RecordReviewPassFingerprints(ctx, "run-task", 1, []ReviewPassFingerprint{{PR: 7, Path: "a", Status: "A", PatchID: "p"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "discarded"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "reviewing"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReviewPassFingerprints(ctx, "run-task", 1); err != nil || len(got) != 0 {
		t.Fatalf("the re-pinned pass has %v, %v; want none", got, err)
	}
}

func TestAPinKeepsItsBaseSHA(t *testing.T) {
	t.Parallel()
	s := reviewedRun(t)
	ctx := context.Background()
	if err := s.UpdateHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "discarded"}); err != nil {
		t.Fatal(err)
	}
	pr := HandoffReviewPR{TaskID: "run-task", Pass: 1, Repo: "acme/widget", Number: 7, Base: "main", HeadSHA: "h7", BaseSHA: "b7"}
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "run-task", Pass: 1, State: "reviewing"}, []HandoffReviewPR{pr}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListHandoffReviewPRs(ctx, "run-task", 1)
	if err != nil || len(got) != 1 || got[0].BaseSHA != "b7" {
		t.Fatalf("got %+v, %v; want base SHA b7", got, err)
	}
}
