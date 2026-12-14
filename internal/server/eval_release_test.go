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

// stubEvalReleaser releases any eval but nope (not found); a trial named
// et-x is not the eval's.
type stubEvalReleaser struct{ asked []service.EvalReleaseRequest }

func (s *stubEvalReleaser) Release(_ context.Context, name string, req service.EvalReleaseRequest) (service.EvalReleaseResult, error) {
	s.asked = append(s.asked, req)
	if name == "nope" {
		return service.EvalReleaseResult{}, fmt.Errorf("%w: nope", service.ErrEvalNotFound)
	}
	if slices.Contains(req.Trials, "et-x") {
		return service.EvalReleaseResult{}, fmt.Errorf("%w: no trial et-x", service.ErrEvalReleaseRequest)
	}
	return service.EvalReleaseResult{Eval: name,
		Released: []store.EvalTrial{{ID: "et-1", EvalName: name, Status: store.EvalTrialPending, Reason: service.EvalPendingQueued, OverBudget: true}}}, nil
}

// POST /api/evals/{name}/release releases an eval's held trials, all of
// them or those its body names, and answers what it did.
func TestTheReleaseRouteReleasesAnEvalsHeldTrials(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := evalPost(srv, "/api/evals/tidy/release", ``); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without a releaser: %d", got.Code)
	}
	releaser := &stubEvalReleaser{}
	srv.SetEvalReleaser(releaser)
	got := evalPost(srv, "/api/evals/tidy/release", ``)
	var result service.EvalReleaseResult
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &result) != nil || len(result.Released) != 1 || !result.Released[0].OverBudget {
		t.Fatalf("release: %d %s", got.Code, got.Body.String())
	}
	if got := evalPost(srv, "/api/evals/tidy/release", `{"trials":["et-1"]}`); got.Code != http.StatusOK {
		t.Fatalf("release named: %d %s", got.Code, got.Body.String())
	}
	if last := releaser.asked[len(releaser.asked)-1]; !slices.Equal(last.Trials, []string{"et-1"}) {
		t.Fatalf("asked to release %+v", last)
	}
	if got := evalPost(srv, "/api/evals/nope/release", ``); got.Code != http.StatusNotFound {
		t.Errorf("no such eval: %d", got.Code)
	}
	if got := evalPost(srv, "/api/evals/tidy/release", `{"trials":["et-x"]}`); got.Code != http.StatusBadRequest {
		t.Errorf("a trial not the eval's: %d", got.Code)
	}
}

// POST /api/evals/{name}/run/over-budget runs the eval as /run does, its
// cells over budget; /run never is.
func TestTheOverBudgetRunRouteMarksItsCells(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	runner := &overBudgetRunner{}
	srv.SetEvalRunner(runner)
	if got := evalPost(srv, "/api/evals/tidy/run", ``); got.Code != http.StatusOK {
		t.Fatalf("run: %d %s", got.Code, got.Body.String())
	}
	if got := evalPost(srv, "/api/evals/tidy/run/over-budget", ``); got.Code != http.StatusOK {
		t.Fatalf("run over budget: %d %s", got.Code, got.Body.String())
	}
	if len(runner.asked) != 2 || runner.asked[0].OverBudget || !runner.asked[1].OverBudget {
		t.Fatalf("asked %+v; want /run plain and /run/over-budget over budget", runner.asked)
	}
}

// overBudgetRunner records the run requests asked of it.
type overBudgetRunner struct{ asked []service.EvalPureRunRequest }

func (s *overBudgetRunner) Run(_ context.Context, name string, req service.EvalPureRunRequest) (service.EvalPureRun, error) {
	s.asked = append(s.asked, req)
	return service.EvalPureRun{Eval: name}, nil
}
