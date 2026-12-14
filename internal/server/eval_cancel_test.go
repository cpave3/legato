package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// stubEvalCanceller cancels any eval but nope (not found); a trial named
// et-x is not the eval's.
type stubEvalCanceller struct{ asked []service.EvalCancelRequest }

func (s *stubEvalCanceller) Cancel(_ context.Context, name string, req service.EvalCancelRequest) (service.EvalCancelResult, error) {
	s.asked = append(s.asked, req)
	if name == "nope" {
		return service.EvalCancelResult{}, fmt.Errorf("%w: nope", service.ErrEvalNotFound)
	}
	if slices.Contains(req.Trials, "et-x") {
		return service.EvalCancelResult{}, fmt.Errorf("%w: no trial et-x", service.ErrEvalCancelRequest)
	}
	return service.EvalCancelResult{Eval: name,
		Skipped:   []store.EvalTrial{{ID: "et-2", EvalName: name, Status: store.EvalTrialSkipped, Reason: service.EvalTrialCancelled}},
		Cancelled: []store.EvalTrial{{ID: "et-1", EvalName: name, Status: store.EvalTrialUnscored, Reason: service.EvalTrialCancelled}}}, nil
}

// POST /api/evals/{name}/cancel cancels an eval's trials, all of them or
// those its body names, and answers what it did.
func TestTheCancelRouteCancelsAnEvalsTrials(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := evalPost(srv, "/api/evals/tidy/cancel", ``); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without a canceller: %d", got.Code)
	}
	canceller := &stubEvalCanceller{}
	srv.SetEvalCanceller(canceller)
	got := evalPost(srv, "/api/evals/tidy/cancel", ``)
	var result service.EvalCancelResult
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &result) != nil || len(result.Skipped) != 1 || len(result.Cancelled) != 1 {
		t.Fatalf("cancel: %d %s", got.Code, got.Body.String())
	}
	if got := evalPost(srv, "/api/evals/tidy/cancel", `{"trials":["et-1","et-2"]}`); got.Code != http.StatusOK {
		t.Fatalf("cancel named: %d %s", got.Code, got.Body.String())
	}
	if last := canceller.asked[len(canceller.asked)-1]; !slices.Equal(last.Trials, []string{"et-1", "et-2"}) {
		t.Fatalf("asked to cancel %+v", last)
	}
	if got := evalPost(srv, "/api/evals/nope/cancel", ``); got.Code != http.StatusNotFound {
		t.Errorf("an eval with no trials: %d", got.Code)
	}
	if got := evalPost(srv, "/api/evals/tidy/cancel", `{"trials":["et-x"]}`); got.Code != http.StatusBadRequest {
		t.Errorf("a trial not the eval's: %d %s", got.Code, got.Body.String())
	}
	if got := evalPost(srv, "/api/evals/tidy/cancel", `{"trials":`); got.Code != http.StatusBadRequest {
		t.Errorf("a body that does not parse: %d", got.Code)
	}
}
