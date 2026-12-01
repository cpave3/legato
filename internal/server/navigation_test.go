package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

func TestNavigationSummaryRequiresGETAndConfiguredServices(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, ":0")

	post := httptest.NewRecorder()
	s.server.Handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/navigation-summary", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d body=%s", post.Code, post.Body.String())
	}

	get := httptest.NewRecorder()
	s.server.Handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/api/navigation-summary", nil))
	if get.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
}

type countingLearning struct {
	LearningService
	candidates int
}

func (c countingLearning) CandidateCount(context.Context) (int, error) { return c.candidates, nil }

func TestNavigationSummaryCountsLearningsWaitingForADecision(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, ":0")
	if count, err := s.learningCandidates(context.Background()); err != nil || count != 0 {
		t.Fatalf("without a learning service: %d, %v", count, err)
	}

	s.SetLearningService(countingLearning{candidates: 8})
	count, err := s.learningCandidates(context.Background())
	if err != nil || count != 8 {
		t.Fatalf("learning candidates = %d, %v; want 8", count, err)
	}
}

type countedWork struct {
	WorkItems
	counts service.WorkCounts
	err    error
}

func (w countedWork) WorkCounts(context.Context) (service.WorkCounts, error) { return w.counts, w.err }

// The navigation counts the work by the state engine, and stands without it.
func TestNavigationSummaryCountsTheWork(t *testing.T) {
	t.Parallel()
	var without navigationSummary
	without.addWork(context.Background(), nil)
	without.addWork(context.Background(), countedWork{err: errors.New("locked")})
	if without.Mission != nil || without.Lanes != nil || without.WorkflowAttention != 0 {
		t.Errorf("without an engine: %+v", without)
	}
	var got navigationSummary
	got.addWork(context.Background(), countedWork{counts: service.WorkCounts{NeedsYou: service.WorkNeedsYouCount{Min: 1, Max: 4}, Lanes: map[string]int{"moving": 2}, Runs: 3}})
	if got.Mission == nil || *got.Mission != (service.WorkNeedsYouCount{Min: 1, Max: 4}) || got.Lanes["moving"] != 2 || got.WorkflowAttention != 3 {
		t.Errorf("counted %+v", got)
	}
}

type storedAgents struct {
	service.AgentService
	stored []service.AgentSession
}

func (a storedAgents) StoredAgents(context.Context) ([]service.AgentSession, error) {
	return a.stored, nil
}

func (a storedAgents) ListAgents(context.Context) ([]service.AgentSession, error) {
	return nil, errors.New("asked tmux")
}

// The counts, which every push reads again, are of the agents as recorded:
// no tmux is asked.
func TestNavigationSummaryCountsTheRecordedAgents(t *testing.T) {
	t.Parallel()
	s := New(nil, storedAgents{stored: []service.AgentSession{{TaskID: "a"}}}, nil, ":0")
	if got, err := s.countedAgents(t.Context()); err != nil || len(got) != 1 {
		t.Errorf("%+v, %v", got, err)
	}
}

// The agents counted are those whose glance is Working or Needs you.
func TestNavigationSummaryCountsAgentsByTheirGlance(t *testing.T) {
	t.Parallel()
	agents := []service.AgentSession{
		{Status: "running", Activity: "working"}, {Status: "running", Activity: "background"}, {Status: "running", Activity: "error"}, {Status: "running", PlanPending: true},
		{Status: "running"}, {Status: "running", Stage: "finished"}, {Status: "dead", Activity: "working"},
	}
	if got := busyAgents(agents); got != 4 {
		t.Errorf("counted %d, want 4", got)
	}
}
