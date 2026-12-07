package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

type stubEvals []workflowengine.LoadedEval

func (s stubEvals) List(context.Context) []workflowengine.LoadedEval { return s }

func (s stubEvals) Get(_ context.Context, name string) (workflowengine.LoadedEval, error) {
	for _, l := range s {
		if l.Name == name {
			return l, nil
		}
	}
	return workflowengine.LoadedEval{}, fmt.Errorf("%w: %s", service.ErrEvalNotFound, name)
}

func TestTheEvalRoutesListEveryEvalAndReadOne(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/evals"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the service: %d", got.Code)
	}
	valid := workflowengine.LoadedEval{Name: "prod-errors", Valid: true, Digest: "sha256:1", ScorerDigests: map[string]string{"operator": "sha256:2"}, Diagnostics: []workflowengine.Diagnostic{},
		Eval: &workflowengine.Eval{Name: "prod-errors", Kind: workflowengine.EvalLive, Subject: workflowengine.EvalSubject{Workflow: "autopilot-prod-errors", Step: "check-errors"},
			Variants: []workflowengine.Variant{{Name: "baseline"}, {Name: "fallback", Profile: "Fallback"}}, Scorers: []workflowengine.Scorer{{Name: "operator", Kind: workflowengine.ScorerKindHuman, At: workflowengine.ScorerAt{Run: true}, Type: "pass"}}}}
	broken := workflowengine.LoadedEval{Name: "broken", Diagnostics: []workflowengine.Diagnostic{{Severity: workflowengine.SeverityError, Message: "the file is empty", Line: 1, Column: 1}}}
	srv.SetEvalService(stubEvals{broken, valid})

	answer := agentUIRequest(srv, http.MethodGet, "/api/evals")
	var list struct {
		Evals []service.EvalSummary `json:"evals"`
	}
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &list) != nil || len(list.Evals) != 2 {
		t.Fatalf("%d %s", answer.Code, answer.Body.String())
	}
	if list.Evals[0].Valid || list.Evals[0].Errors[0].Message != "the file is empty" {
		t.Errorf("broken = %+v", list.Evals[0])
	}
	if e := list.Evals[1]; !e.Valid || e.Subject.Workflow != "autopilot-prod-errors" || len(e.Variants) != 2 || e.Kind != "live" {
		t.Errorf("valid = %+v", e)
	}

	answer = agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors")
	var one struct {
		Name          string            `json:"name"`
		Definition    map[string]any    `json:"definition"`
		ScorerDigests map[string]string `json:"scorer_digests"`
	}
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &one) != nil || one.Name != "prod-errors" || one.ScorerDigests["operator"] != "sha256:2" || one.Definition["kind"] != "live" {
		t.Fatalf("%d %s", answer.Code, answer.Body.String())
	}
	if got := agentUIRequest(srv, http.MethodGet, "/api/evals/nothing"); got.Code != http.StatusNotFound {
		t.Errorf("an unknown eval: %d", got.Code)
	}
	if got := agentUIRequest(srv, http.MethodPost, "/api/evals"); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", got.Code)
	}
}
