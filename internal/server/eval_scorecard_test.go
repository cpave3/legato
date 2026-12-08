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

// stubScorecards records the filter it was asked with.
type stubScorecards struct {
	asked     []service.EvalScorecardFilter
	trialsFor string
}

func (s *stubScorecards) Scorecard(_ context.Context, name string, filter service.EvalScorecardFilter) (*service.EvalScorecard, error) {
	s.asked = append(s.asked, filter)
	if name == "nope" {
		return nil, fmt.Errorf("%w: nope", service.ErrEvalNotFound)
	}
	pass := 0.5
	return &service.EvalScorecard{Eval: name, DefinitionMissing: true, SubjectDigest: "sha256:new",
		Rows: []service.ScorecardRow{{Variant: service.ScorecardVariant{Label: "tool-a · fast · model-1"}, Runs: 2,
			Cells: []service.ScorecardCell{{Scorer: "issues", N: 2, Passed: 1, Failed: 1, PassRate: &pass, Unknown: 1, Thin: true}}}}}, nil
}

func (s *stubScorecards) Trials(_ context.Context, name string, limit int) ([]store.EvalTrial, error) {
	s.trialsFor = name
	return []store.EvalTrial{{ID: "t1", EvalName: name, Mode: "shadow", Status: "skipped", Reason: "sandbox_off"}}, nil
}

func TestTheScorecardRouteTakesItsFiltersAndServesTheRows(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/scorecard"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without scorecards: %d", got.Code)
	}
	cards := &stubScorecards{}
	srv.SetEvalScorecards(cards)

	got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/scorecard?variant=fast&agent_tool=tool-a&tool_version=2.1&subject_digest=newest&mode=shadow&since=2026-11-07")
	if got.Code != http.StatusOK {
		t.Fatalf("scorecard: %d %s", got.Code, got.Body)
	}
	f := cards.asked[0]
	if f.Variant != "fast" || f.AgentTool != "tool-a" || f.ToolVersion != "2.1" || f.SubjectDigest != "newest" || f.Mode != "shadow" || f.Since == nil || f.Since.Day() != 7 {
		t.Fatalf("filter = %+v", f)
	}
	var card struct {
		DefinitionMissing bool `json:"definition_missing"`
		Rows              []struct {
			Variant struct{ Label string }
			Cells   []struct {
				Scorer   string
				N        int
				PassRate *float64 `json:"pass_rate"`
				Unknown  int
				Thin     bool
			}
		}
	}
	if err := json.Unmarshal(got.Body.Bytes(), &card); err != nil {
		t.Fatal(err)
	}
	if !card.DefinitionMissing || len(card.Rows) != 1 || card.Rows[0].Cells[0].Unknown != 1 || !card.Rows[0].Cells[0].Thin || *card.Rows[0].Cells[0].PassRate != 0.5 {
		t.Fatalf("card = %s", got.Body)
	}

	if bad := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/scorecard?since=yesterday"); bad.Code != http.StatusBadRequest {
		t.Errorf("a since that does not read: %d", bad.Code)
	}
	if missing := agentUIRequest(srv, http.MethodGet, "/api/evals/nope/scorecard"); missing.Code != http.StatusNotFound {
		t.Errorf("no such eval: %d", missing.Code)
	}
}

func TestTheTrialsRouteListsAnEvalsTrialsWithTheirReasons(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	cards := &stubScorecards{}
	srv.SetEvalScorecards(cards)
	got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/trials")
	if got.Code != http.StatusOK {
		t.Fatalf("trials: %d %s", got.Code, got.Body)
	}
	var body struct {
		Trials []struct{ ID, Status, Reason string }
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if cards.trialsFor != "prod-errors" || len(body.Trials) != 1 || body.Trials[0].Reason != "sandbox_off" {
		t.Fatalf("trials = %s", got.Body)
	}
}
