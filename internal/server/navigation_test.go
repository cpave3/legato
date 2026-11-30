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

type missionWorkItems struct {
	WorkItems
	rows service.WorkNeedsYouRows
	err  error
}

func (m missionWorkItems) NeedsYou(context.Context) (service.WorkNeedsYouRows, error) {
	return m.rows, m.err
}

// The navigation counts what needs the operator by the state engine, and
// stands without it.
func TestNavigationSummaryCountsTheRowsOfNeedsYou(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, ":0")
	if got := s.missionCount(context.Background()); got != nil {
		t.Errorf("without an engine: %+v", got)
	}
	s.SetWorkItems(missionWorkItems{rows: service.WorkNeedsYouRows{Min: 1, Max: 4}})
	if got := s.missionCount(context.Background()); got == nil || got.Min != 1 || got.Max != 4 {
		t.Errorf("counted %+v", got)
	}
	s.SetWorkItems(missionWorkItems{err: errors.New("locked")})
	if got := s.missionCount(context.Background()); got != nil {
		t.Errorf("unread: %+v", got)
	}
}
