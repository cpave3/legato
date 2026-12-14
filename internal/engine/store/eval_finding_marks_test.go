package store

import (
	"context"
	"testing"
)

func TestAFindingMarkReplacesTheCurrentAndKeepsTheEarlier(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	first := EvalFindingMark{RunID: "wr-1", StepPath: "review/0/pass", Effect: "github.pr.review:1:m", Finding: 0, Digest: "sha256:a", Mark: FindingReal}
	if _, err := s.SetEvalFindingMark(ctx, first); err != nil {
		t.Fatal(err)
	}
	other := first
	other.Finding = 1
	if _, err := s.SetEvalFindingMark(ctx, other); err != nil {
		t.Fatal(err)
	}
	changed := first
	changed.Mark = FindingFalse
	written, err := s.SetEvalFindingMark(ctx, changed)
	if err != nil {
		t.Fatal(err)
	}
	if written.ID == 0 || written.Mark != FindingFalse || written.MarkedMs == 0 {
		t.Fatalf("written = %+v", written)
	}
	current, err := s.EvalFindingMarks(ctx, "wr-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(current) != 2 || current[0].Finding != 0 || current[0].Mark != FindingFalse || current[1].Mark != FindingReal {
		t.Fatalf("current = %+v", current)
	}
	var kept int
	if err := s.db.GetContext(ctx, &kept, `SELECT COUNT(*) FROM eval_finding_marks WHERE superseded_at_ms IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatalf("%d superseded marks, want the earlier real kept", kept)
	}
	if none, err := s.EvalFindingMarks(ctx, "wr-2"); err != nil || len(none) != 0 {
		t.Fatalf("another run's marks = %+v, %v", none, err)
	}
}

func TestAFindingMarkIsRealOrFalse(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if _, err := s.SetEvalFindingMark(context.Background(), EvalFindingMark{RunID: "wr-1", Effect: "e", Digest: "d", Mark: "maybe"}); err == nil {
		t.Fatal("a mark of maybe was written")
	}
}
