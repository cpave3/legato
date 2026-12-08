package store

import (
	"context"
	"sync"
	"testing"
)

func TestAScoredRowOfADigestIsNeverReplacedEvenByARacingWriter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	score := func(status string, value float64) EvalScore {
		pass := value == 1
		return EvalScore{RunID: "wr-1", ScorerName: "s", ScorerDigest: "d", ScorerKind: "check", EvalName: "e", EvalDigest: "ed",
			Status: status, Type: "pass", Value: &value, Pass: &pass}
	}
	// An unknown row is replaced (a retry of errors may do so).
	if written, err := s.PutEvalScore(ctx, score("unknown", 0)); err != nil || !written {
		t.Fatalf("first put = %v, %v", written, err)
	}
	// Writers racing to score the same key: exactly one writes.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wrote := []float64{}
	for i := range 8 {
		wg.Add(1)
		go func(value float64) {
			defer wg.Done()
			written, err := s.PutEvalScore(ctx, score("scored", value))
			if err != nil {
				t.Error(err)
				return
			}
			if written {
				mu.Lock()
				wrote = append(wrote, value)
				mu.Unlock()
			}
		}(float64(i % 2))
	}
	wg.Wait()
	if len(wrote) != 1 {
		t.Fatalf("%d writers wrote a scored row over another, want 1", len(wrote))
	}
	got, err := s.GetEvalScore(ctx, EvalScoreKey{RunID: "wr-1", ScorerName: "s", Digest: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "scored" || *got.Value != wrote[0] || got.Tries != 2 {
		t.Fatalf("row = %s value %v tries %d; want scored %v after 2 writes", got.Status, *got.Value, got.Tries, wrote[0])
	}
	// An error after it is kept out too.
	if written, err := s.PutEvalScore(ctx, score("error", 0)); err != nil || written {
		t.Fatalf("an error over a scored row = %v, %v; want kept", written, err)
	}
}
