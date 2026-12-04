package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type activityBoard struct {
	*mockBoardService
	activity *service.TaskActivity
}

func (b *activityBoard) TaskActivity(context.Context, string) (*service.TaskActivity, error) {
	return b.activity, nil
}
func TestTaskActivityEndpointReturnsRelatedCollections(t *testing.T) {
	t.Parallel()
	board := &activityBoard{mockBoardService: &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}, activity: &service.TaskActivity{Reviews: []store.ReviewTour{{ID: "rt-1"}}, Plans: []store.Plan{{ID: "pl-1"}}, WorkflowRuns: []service.TaskWorkflowActivity{{Run: store.WorkflowRun{ID: "wr-1"}, Artifacts: []store.WorkflowArtifact{{ID: "wfa-1"}}}}}}
	handler := New(board, nil, nil, ":0").Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/tasks/T-1/activity", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var got service.TaskActivity
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Reviews) != 1 || len(got.Plans) != 1 || len(got.WorkflowRuns) != 1 || len(got.WorkflowRuns[0].Artifacts) != 1 {
		t.Fatalf("activity=%#v", got)
	}
}

// A task's runs say whether they need the operator as every other list of
// runs does: by the engine's decisions, read once for them all.
func TestTaskActivityEndpointSaysWhichRunsNeedTheOperator(t *testing.T) {
	t.Parallel()
	board := &activityBoard{mockBoardService: &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}, activity: &service.TaskActivity{WorkflowRuns: []service.TaskWorkflowActivity{
		{Run: store.WorkflowRun{ID: "wr-asks", Status: "waiting"}}, {Run: store.WorkflowRun{ID: "wr-works", Status: "running"}},
	}}}
	work := &surfaceWork{Runs: map[string]*service.RunWork{"wr-asks": {Decisions: []service.CardDecision{{Reason: "manual action required: Merge"}}}}}
	srv := New(board, nil, nil, ":0")
	srv.SetWorkItems(work)
	var got service.TaskActivity
	getJSON(t, srv, "/api/tasks/T-1/activity", &got)
	if work.reads != 1 || !slices.Equal(work.asked, []string{"wr-asks", "wr-works"}) {
		t.Errorf("%d reads, of %v", work.reads, work.asked)
	}
	asks, works := got.WorkflowRuns[0].Run, got.WorkflowRuns[1].Run
	if !asks.NeedsAttention || asks.AttentionReason != "manual action required: Merge" || works.NeedsAttention {
		t.Errorf("asks %+v, works %+v", asks, works)
	}
}
