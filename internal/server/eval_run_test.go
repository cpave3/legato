package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// stubEvalRunner makes two cells of any eval but nope (not found) and live
// (not pure).
type stubEvalRunner struct{ asked []string }

func (s *stubEvalRunner) Run(_ context.Context, name string, _ service.EvalPureRunRequest) (service.EvalPureRun, error) {
	s.asked = append(s.asked, name)
	switch name {
	case "nope":
		return service.EvalPureRun{}, fmt.Errorf("%w: nope", service.ErrEvalNotFound)
	case "live":
		return service.EvalPureRun{}, fmt.Errorf("%w: live is a live eval", service.ErrEvalRunRequest)
	}
	return service.EvalPureRun{Eval: name, DueAt: "2026-12-07T20:00:00Z", Cells: []store.EvalTrial{
		{ID: "et-1", EvalName: name, Mode: store.TrialPure, CaseName: "small", Repeat: 1, Status: store.EvalTrialPending},
		{ID: "et-2", EvalName: name, Mode: store.TrialPure, CaseName: "small", Repeat: 2, Status: store.EvalTrialPending},
	}}, nil
}

// POST /api/evals/{name}/run makes a pure eval's cells and answers them.
func TestTheRunRouteMakesAPureEvalsCells(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := evalPost(srv, "/api/evals/tidy/run", ``); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without a runner: %d", got.Code)
	}
	runner := &stubEvalRunner{}
	srv.SetEvalRunner(runner)
	got := evalPost(srv, "/api/evals/tidy/run", ``)
	var run service.EvalPureRun
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &run) != nil || len(run.Cells) != 2 || run.Cells[1].Repeat != 2 {
		t.Fatalf("run: %d %s", got.Code, got.Body.String())
	}
	if got := evalPost(srv, "/api/evals/nope/run", ``); got.Code != http.StatusNotFound {
		t.Errorf("an eval no folder has: %d", got.Code)
	}
	if got := evalPost(srv, "/api/evals/live/run", ``); got.Code != http.StatusBadRequest {
		t.Errorf("a live eval: %d %s", got.Code, got.Body.String())
	}
}
