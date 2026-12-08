package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// stubRescorer records what it was asked and answers a plan.
type stubRescorer struct {
	asked []service.EvalRescoreRequest
	ran   int
}

func (s *stubRescorer) PreviewRescore(_ context.Context, req service.EvalRescoreRequest) (service.EvalRescorePlan, error) {
	s.asked = append(s.asked, req)
	switch req.Eval {
	case "nope":
		return service.EvalRescorePlan{}, fmt.Errorf("%w: nope", service.ErrEvalNotFound)
	case "bad":
		return service.EvalRescorePlan{}, fmt.Errorf("%w: since is not a date", service.ErrEvalRescoreRequest)
	}
	return service.EvalRescorePlan{Eval: req.Eval, Runs: 30, Scores: 210, Judgements: 4, Kept: 3}, nil
}

func (s *stubRescorer) Rescore(ctx context.Context, req service.EvalRescoreRequest) (service.EvalRescoreResult, error) {
	s.ran++
	plan, err := s.PreviewRescore(ctx, req)
	return service.EvalRescoreResult{Plan: plan, Scored: 200, Unknown: 10}, err
}

func evalPost(srv *Server, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestTheRescoreRoutesPreviewThenScore(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := evalPost(srv, "/api/evals/prod-errors/rescore/preview", `{}`); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the scorer: %d", got.Code)
	}
	rescorer := &stubRescorer{}
	srv.SetEvalRescorer(rescorer)

	got := evalPost(srv, "/api/evals/prod-errors/rescore/preview", `{"since": "2026-11-01", "until": "2026-11-30", "scorer": "issues-valid", "retry_errors": true, "over_budget": true}`)
	var plan service.EvalRescorePlan
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &plan) != nil || plan.Runs != 30 || plan.Scores != 210 || plan.Judgements != 4 {
		t.Fatalf("preview: %d %s", got.Code, got.Body.String())
	}
	want := service.EvalRescoreRequest{Eval: "prod-errors", Since: "2026-11-01", Until: "2026-11-30", Scorer: "issues-valid", RetryErrors: true, OverBudget: true}
	if len(rescorer.asked) != 1 || rescorer.asked[0] != want || rescorer.ran != 0 {
		t.Fatalf("asked %+v, ran %d", rescorer.asked, rescorer.ran)
	}

	got = evalPost(srv, "/api/evals/prod-errors/rescore", `{"since": "2026-11-01"}`)
	var result service.EvalRescoreResult
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &result) != nil || result.Scored != 200 || result.Plan.Runs != 30 || rescorer.ran != 1 {
		t.Fatalf("rescore: %d %s", got.Code, got.Body.String())
	}

	if got := evalPost(srv, "/api/evals/nope/rescore/preview", `{}`); got.Code != http.StatusNotFound {
		t.Errorf("an unknown eval: %d", got.Code)
	}
	if got := evalPost(srv, "/api/evals/bad/rescore", `{}`); got.Code != http.StatusBadRequest {
		t.Errorf("a bad request: %d", got.Code)
	}
	if got := evalPost(srv, "/api/evals/prod-errors/rescore", `{"since": 3}`); got.Code != http.StatusBadRequest {
		t.Errorf("a body that is not a request: %d", got.Code)
	}
	if got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/rescore"); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("a GET: %d", got.Code)
	}
}
