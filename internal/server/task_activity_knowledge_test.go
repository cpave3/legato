package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

type knowledgeReader struct {
	pages []service.KnowledgePageActivity
	err   error
}

func (k knowledgeReader) TaskPages(context.Context, string) ([]service.KnowledgePageActivity, error) {
	return k.pages, k.err
}

// A knowledge base that cannot be read leaves the task's other activity as
// it is, with no knowledge section; one that can adds its pages.
func TestTaskActivityKeepsItsOtherSectionsWhenTheKnowledgeBaseFails(t *testing.T) {
	t.Parallel()
	page := service.KnowledgePageActivity{Path: "general/Deploy.md", URL: "obsidian://open?vault=V&file=general%2FDeploy", Writes: []service.KnowledgeWriteActivity{{Kind: "create", At: "2026-12-05T03:03:00Z", AgentTool: "claude-code"}}}
	for name, tc := range map[string]struct {
		reader service.TaskKnowledgeReader
		want   int
	}{
		"vault missing": {reader: knowledgeReader{err: &service.KnowledgeError{Code: service.KnowledgeUnavailable, Message: "the vault folder does not exist"}}},
		"pages":         {reader: knowledgeReader{pages: []service.KnowledgePageActivity{page}}, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := activityStore(t)
			board := service.NewBoardService(db, nil)
			board.(service.TaskKnowledgeHolder).SetKnowledge(tc.reader)
			response := httptest.NewRecorder()
			New(board, nil, nil, ":0").Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/tasks/task-1/activity", nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			var got service.TaskActivity
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Reviews) != 1 || len(got.Plans) != 1 || len(got.WorkflowRuns) != 1 {
				t.Fatalf("activity=%s", response.Body.String())
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(response.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			if _, has := raw["knowledge"]; has != (tc.want > 0) || len(got.Knowledge) != tc.want {
				t.Fatalf("knowledge=%s", raw["knowledge"])
			}
		})
	}
}

// activityStore holds task-1 with a review tour, a plan and a related run.
func activityStore(t *testing.T) *store.Store {
	t.Helper()
	db := storetest.New(t)
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "task-1", Title: "Task", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureReviewTour(ctx, "task-1", "implementation"); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertPlanRevision(ctx, store.Plan{ID: "pl-1", TaskID: "task-1", Name: "implementation", Title: "Plan", Status: "approved", LatestRevision: 1}, store.PlanRevision{ID: "pr-1", PlanID: "pl-1", Revision: 1, Markdown: "# Plan"}, nil); err != nil {
		t.Fatal(err)
	}
	run := store.WorkflowRun{ID: "wr-1", WorkflowName: "triage", DefinitionSource: "test", DefinitionDigest: "sha", DefinitionJSON: "{}", InputsJSON: "{}", Status: "succeeded", TaskID: "task-1"}
	if err := db.CreateWorkflowRun(ctx, run, []store.WorkflowStep{{RunID: "wr-1", StepID: "triage", Title: "Triage", ExecutorType: "agent.run", DefinitionJSON: "{}", Status: "succeeded"}}); err != nil {
		t.Fatal(err)
	}
	return db
}
