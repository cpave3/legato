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

// meetsScorecards is a scorecard source that answers Meets too.
type meetsScorecards struct {
	stubScorecards
	variant, version string
	criteria         service.MeetsCriteria
}

func (s *meetsScorecards) Meets(_ context.Context, eval, variant, toolVersion string, criteria service.MeetsCriteria) (*service.MeetsResult, error) {
	s.variant, s.version, s.criteria = variant, toolVersion, criteria
	if variant == "" {
		return nil, fmt.Errorf("%w: a variant is required", service.ErrMeetsCriteria)
	}
	return &service.MeetsResult{Eval: eval, Variant: variant, Criteria: criteria, Meets: true, Scorers: []service.MeetsScorer{}}, nil
}

func TestTheMeetsRouteReadsItsBarAndAnswers(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	srv.SetEvalScorecards(&stubScorecards{})
	if got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/meets?variant=fast"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("a source without Meets: %d", got.Code)
	}
	cards := &meetsScorecards{}
	srv.SetEvalScorecards(cards)
	got := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/meets?variant=fast&tool_version=2.1&min_n=5&min_pass=0.8")
	if got.Code != http.StatusOK {
		t.Fatalf("meets: %d %s", got.Code, got.Body)
	}
	if cards.variant != "fast" || cards.version != "2.1" || cards.criteria.MinN != 5 || cards.criteria.MinPass != 0.8 {
		t.Fatalf("asked %q %q %+v", cards.variant, cards.version, cards.criteria)
	}
	var answer struct{ Meets bool }
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil || !answer.Meets {
		t.Fatalf("answer = %s", got.Body)
	}
	for _, query := range []string{"variant=fast&min_n=x", "variant=fast&min_pass=high", "min_n=3"} {
		if bad := agentUIRequest(srv, http.MethodGet, "/api/evals/prod-errors/meets?"+query); bad.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", query, bad.Code)
		}
	}
	if post := agentUIRequest(srv, http.MethodPost, "/api/evals/prod-errors/meets?variant=fast"); post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", post.Code)
	}
}
