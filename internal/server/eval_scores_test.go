package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type stubScores map[string]*service.RunScores

func (s stubScores) RunScores(_ context.Context, runID string) (*service.RunScores, error) {
	if scores, ok := s[runID]; ok {
		return scores, nil
	}
	return nil, fmt.Errorf("%w: %s", service.ErrTraceRunNotFound, runID)
}

func TestTheScoresRouteGivesEveryScoreOfARunWithItsCoverageAndObservedVariant(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/run-1/scores"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the reader: %d", got.Code)
	}
	pass, value := true, 2.0
	srv.SetEvalScoreReader(stubScores{"run-1": {RunID: "run-1", Scores: []service.EvalScoreView{
		{EvalScore: store.EvalScore{RunID: "run-1", StepPath: "check", Attempt: 1, ScorerName: "issues", ScorerKind: "check", EvalName: "health",
			Status: "scored", Type: "amount", Value: &value, Pass: &pass, Reason: "2 issues", By: "auto"},
			Evidence: map[string]any{"run": "run-1"}, Coverage: map[string]service.Coverage{"trace.wall_s": {State: service.CoverageCaptured}},
			ObservedVariant: json.RawMessage(`{"tier":"fast"}`)},
		{EvalScore: store.EvalScore{RunID: "run-1", ScorerName: "staged", Status: "unknown", Type: "pass", Reason: "no_agent"},
			Evidence: map[string]any{}, Coverage: map[string]service.Coverage{}, ObservedVariant: json.RawMessage(`{}`)},
	}}})

	answer := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/run-1/scores")
	if answer.Code != http.StatusOK {
		t.Fatalf("scores: %d %s", answer.Code, answer.Body)
	}
	var got struct {
		RunID  string `json:"run_id"`
		Scores []struct {
			Scorer, Status, Type, Reason, Eval string
			Value                              *float64
			Pass                               *bool
			Evidence                           map[string]any
			Coverage                           map[string]struct{ State string }
			ObservedVariant                    map[string]any `json:"observed_variant"`
		} `json:"scores"`
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.RunID != "run-1" || len(got.Scores) != 2 {
		t.Fatalf("scores = %s", answer.Body)
	}
	issues := got.Scores[0]
	if issues.Scorer != "issues" || issues.Eval != "health" || issues.Status != "scored" || *issues.Value != 2 || !*issues.Pass ||
		issues.Coverage["trace.wall_s"].State != "captured" || issues.ObservedVariant["tier"] != "fast" || issues.Evidence["run"] != "run-1" {
		t.Fatalf("issues = %+v", issues)
	}
	// Unknown is never a fail: no value and no pass.
	if staged := got.Scores[1]; staged.Status != "unknown" || staged.Pass != nil || staged.Value != nil {
		t.Fatalf("staged = %+v", staged)
	}

	if got := agentUIRequest(srv, http.MethodGet, "/api/workflow-runs/nope/scores"); got.Code != http.StatusNotFound {
		t.Errorf("an unknown run: %d", got.Code)
	}
	if got := agentUIRequest(srv, http.MethodPost, "/api/workflow-runs/run-1/scores"); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", got.Code)
	}
	if info := ClassifyRequest(httptest.NewRequest(http.MethodGet, "/api/workflow-runs/run-1/scores", nil)); info.Class != ClassRead || !info.Known {
		t.Errorf("the route is %+v, want a read", info)
	}
}

// Scores written in any process reach the web UI as eval_scores_changed.
func TestEvalScoresChangedIsSentToWebClients(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := NewWithSwarm(nil, nil, nil, ":0", nil, bus, "")
	sent := make(chan WSMessage, 4)
	srv.hub.add(&wsClient{ctx: context.Background(), sendFn: func(m WSMessage) { sent <- m }})
	srv.StartEvalScoreEvents()
	bus.Publish(events.Event{Type: events.EventEvalScoresChanged, Payload: events.EvalScoresChangedPayload{RunIDs: []string{"r1", "r2"}, Evals: []string{"health"}}})
	select {
	case m := <-sent:
		if m.Type != MsgEvalScoresChanged || !slices.Equal(m.RunIDs, []string{"r1", "r2"}) || !slices.Equal(m.Evals, []string{"health"}) || m.Resync {
			t.Errorf("sent %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("nothing was sent")
	}
	bus.Publish(events.Event{Type: events.EventEvalScoresChanged, Payload: events.EvalScoresChangedPayload{Resync: true}})
	select {
	case m := <-sent:
		if m.Type != MsgEvalScoresChanged || !m.Resync || len(m.RunIDs) != 0 {
			t.Errorf("sent %+v, want a resync", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a resync was not sent")
	}
}
