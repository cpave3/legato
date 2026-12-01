package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

type runWork map[string]*service.RunWork

func (w runWork) RunWork(context.Context, []string) (map[string]*service.RunWork, error) {
	return w, nil
}

// A run needs the operator by the state engine, in every answer: a manual
// step alone says nothing of that.
func TestWorkflowRunsNeedTheOperatorByTheEngine(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, id := range []string{"wr-asks", "wr-not"} {
		if err := db.CreateWorkflowRun(t.Context(), store.WorkflowRun{ID: id, WorkflowName: "w", WorkflowTitle: "W", DefinitionJSON: `{}`, InputsJSON: `{}`, Status: "waiting", CurrentStepID: "go"},
			[]store.WorkflowStep{{RunID: id, Path: "go", StepID: "go", Title: "Go", ExecutorType: "task.note", DefinitionJSON: `{"start":"manual"}`, Status: "waiting_manual"}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := service.NewWorkflowService(db, nil)
	work := runWork{"wr-asks": {Decisions: []service.CardDecision{{Reason: "W waits for you to start Go"}}}}
	want := map[string]string{"wr-asks": "W waits for you to start Go", "wr-not": ""}

	var out bytes.Buffer
	if err := WorkflowRuns(t.Context(), svc, work, "", 0, &out); err != nil {
		t.Fatal(err)
	}
	var runs []store.WorkflowRun
	if err := json.Unmarshal(out.Bytes(), &runs); err != nil || len(runs) != 2 {
		t.Fatalf("%s: %v", out.String(), err)
	}
	for _, run := range runs {
		out.Reset()
		if err := WorkflowShow(t.Context(), svc, work, run.ID, &out); err != nil {
			t.Fatal(err)
		}
		var view store.WorkflowRunView
		if err := json.Unmarshal(out.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		for _, shown := range []store.WorkflowRun{run, view.Run} {
			if shown.AttentionReason != want[run.ID] || shown.NeedsAttention != (want[run.ID] != "") {
				t.Errorf("%s: needs %v, %q", run.ID, shown.NeedsAttention, shown.AttentionReason)
			}
		}
	}
}
