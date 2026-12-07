package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type stubTraces map[string]*service.RunTrace

func (s stubTraces) Trace(_ context.Context, runID string) (*service.RunTrace, error) {
	if trace, ok := s[runID]; ok {
		return trace, nil
	}
	return nil, fmt.Errorf("%w: %s", service.ErrTraceRunNotFound, runID)
}

func TestTheTraceRouteGivesARunsTraceWithCoverage(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/run-1/trace"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the reader: %d", got.Code)
	}
	calls := int64(4)
	srv.SetTraceReader(stubTraces{"run-1": {RunID: "run-1", Workflow: "health", Steps: []service.StepTrace{{Path: "check", Attempts: []service.AttemptTrace{{
		ID: "a1", TraceSums: service.TraceSums{
			ToolCalls: service.Signal[service.TraceToolCalls]{Value: &service.TraceToolCalls{Total: calls, ByName: map[string]int64{"legato/report_stage": 1}}, Coverage: service.Coverage{State: service.CoverageCaptured}},
			Tokens:    service.Signal[service.TraceTokens]{Coverage: service.Coverage{State: service.CoverageNotCaptured, Reason: "no_usage_source"}},
		}}}}}}})

	answer := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/run-1/trace")
	if answer.Code != http.StatusOK {
		t.Fatalf("trace: %d %s", answer.Code, answer.Body)
	}
	var trace struct {
		RunID string `json:"run_id"`
		Steps []struct {
			Attempts []struct {
				ToolCalls struct {
					Value struct {
						ByName map[string]int64 `json:"by_name"`
					} `json:"value"`
					Coverage struct{ State string } `json:"coverage"`
				} `json:"tool_calls"`
				Tokens struct {
					Value    *json.RawMessage               `json:"value"`
					Coverage struct{ State, Reason string } `json:"coverage"`
				} `json:"tokens"`
			} `json:"attempts"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &trace); err != nil {
		t.Fatal(err)
	}
	attempt := trace.Steps[0].Attempts[0]
	if trace.RunID != "run-1" || attempt.ToolCalls.Coverage.State != "captured" || attempt.ToolCalls.Value.ByName["legato/report_stage"] != 1 {
		t.Fatalf("trace = %s", answer.Body)
	}
	if attempt.Tokens.Value != nil || attempt.Tokens.Coverage.State != "not_captured" || attempt.Tokens.Coverage.Reason != "no_usage_source" {
		t.Fatalf("tokens = %+v; want null and not captured", attempt.Tokens)
	}

	if got := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/nope/trace"); got.Code != http.StatusNotFound {
		t.Errorf("an unknown run: %d", got.Code)
	}
	if got := agentUIRequest(srv, http.MethodPost, "/api/workflow-runs/run-1/trace"); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", got.Code)
	}
}
