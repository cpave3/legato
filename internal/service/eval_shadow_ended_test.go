package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// The shadow starter ends only shadow trials: a pure trial's run end is
// EvalPure's, so its after-trial hooks run once (review of LEG-919/929).
func TestTheShadowStarterEndsOnlyShadowTrials(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	var ended []string
	shadows := NewEvalShadows(db, nil, EvalShadowOptions{Ended: []EvalTrialEnded{
		func(_ context.Context, trial store.EvalTrial) { ended = append(ended, trial.ID) },
	}})
	for _, trial := range []struct{ id, mode, run string }{{"et-pure", store.TrialPure, "wr-pure"}, {"et-shadow", store.TrialShadow, "wr-shadow"}} {
		run := trial.run
		if err := db.InsertEvalTrial(ctx, store.EvalTrial{ID: trial.id, EvalName: "smoke", Mode: trial.mode, RunID: &run, Status: store.EvalTrialApplied}); err != nil {
			t.Fatal(err)
		}
	}

	shadows.RunEnded(ctx, WorkflowRunEnd{RunID: "wr-pure", Status: "succeeded"})
	shadows.RunEnded(ctx, WorkflowRunEnd{RunID: "wr-shadow", Status: "succeeded"})

	if len(ended) != 1 || ended[0] != "et-shadow" {
		t.Fatalf("ended = %v, want only the shadow trial", ended)
	}
}
