package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// surfaceWork serves the fixture items that every surface is drawn from
// (internal/service/work_shown_test.go), and counts the reads.
type surfaceWork struct {
	WorkItems
	Cards  map[string]*service.CardWork `json:"cards"`
	Agents map[string]*service.CardWork `json:"agents"`
	Runs   map[string]*service.RunWork  `json:"runs"`

	reads int
	asked []string
	err   error
}

func newSurfaceWork(t *testing.T) *surfaceWork {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/lib/__tests__/fixtures/work-surfaces.json")
	if err != nil {
		t.Fatal(err)
	}
	work := &surfaceWork{}
	if err := json.Unmarshal(raw, work); err != nil || len(work.Cards) == 0 {
		t.Fatalf("%d cards, %v", len(work.Cards), err)
	}
	return work
}

func (w *surfaceWork) read(ids []string) error {
	w.reads++
	w.asked = ids
	return w.err
}

func (w *surfaceWork) CardWork(_ context.Context, ids []string) (map[string]*service.CardWork, error) {
	return w.Cards, w.read(ids)
}

func (w *surfaceWork) AgentWork(_ context.Context, ids []string) (map[string]*service.CardWork, error) {
	return w.Agents, w.read(ids)
}

func (w *surfaceWork) RunWork(_ context.Context, ids []string) (map[string]*service.RunWork, error) {
	return w.Runs, w.read(ids)
}

func workBoard() *mockBoardService {
	return &mockBoardService{
		columns: []service.Column{{Name: "Doing"}, {Name: "Review"}},
		cards: map[string][]service.Card{
			"Doing":  {{ID: "asks", Title: "Rotate the key", Status: "Doing"}, {ID: "parked", Title: "Someday", Status: "Doing"}, {ID: "away", Title: "Pair", Status: "Doing", Away: &service.AwayTask{WorkerInstanceID: "inst-vm1"}}},
			"Review": {{ID: "steward", Title: "Split the settings page", Status: "Review"}},
		},
		cardDetail: &service.CardDetail{ID: "steward", Title: "Split the settings page", Status: "Review"},
	}
}

func getJSON(t *testing.T, srv *Server, path string, out any) {
	t.Helper()
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if err := json.Unmarshal(w.Body.Bytes(), out); w.Code != http.StatusOK || err != nil {
		t.Fatalf("%s: %d, %v: %s", path, w.Code, err, w.Body.String())
	}
}

// The board reads the work once for all its columns; the detail and the
// summary say the same; nothing says it without the engine.
func TestCardsAndTasksCarryTheWork(t *testing.T) {
	t.Parallel()
	work := newSurfaceWork(t)
	srv := New(workBoard(), nil, nil, ":0")
	srv.SetWorkItems(work)
	var board BoardResponse
	getJSON(t, srv, "/api/board", &board)
	if work.reads != 1 || !slices.Equal(work.asked, []string{"asks", "parked", "away", "steward"}) {
		t.Errorf("%d reads, of %v", work.reads, work.asked)
	}
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			want := work.Cards[card.ID]
			if (card.Work == nil) != (want == nil) || want != nil && (card.Work.State != want.State || card.Work.Reason != want.Reason) {
				t.Errorf("%s: %+v, want %+v", card.ID, card.Work, want)
			}
		}
	}
	var detail CardDetailResponse
	getJSON(t, srv, "/api/tasks/steward", &detail)
	var summary TaskSummaryResponse
	getJSON(t, srv, "/api/tasks/steward?view=summary", &summary)
	want := work.Cards["steward"]
	if detail.Work == nil || summary.Work == nil || detail.Work.Reason != want.Reason || summary.Work.Reason != want.Reason || summary.Work.Decision.Verb != "Decide" {
		t.Errorf("detail %+v, summary %+v", detail.Work, summary.Work)
	}

	// Unread, or without the engine, they say nothing, and answer.
	work.err, work.Cards = errors.New("locked"), nil
	for _, items := range []WorkItems{work, nil} {
		srv.SetWorkItems(items)
		var bare BoardResponse
		getJSON(t, srv, "/api/board", &bare)
		if bare.Columns[1].Cards[0].Work != nil {
			t.Errorf("a board that says %+v", bare.Columns[1].Cards[0].Work)
		}
	}
}

// An agent carries the state of the item it is tied to, beside its own.
func TestAgentsCarryTheWork(t *testing.T) {
	t.Parallel()
	work := newSurfaceWork(t)
	srv := New(workBoard(), nil, nil, ":0")
	srv.SetWorkItems(work)
	agents := []service.AgentSession{{TaskID: "asks", ExecutionID: "ex-asks", Status: "running", Activity: "working"}, {TaskID: "other", ExecutionID: "ex-other", Status: "running"}}
	for _, got := range [][]*service.CardWork{
		{srv.agentResponses(t.Context(), agents)[0].Work, srv.agentResponses(t.Context(), agents)[1].Work},
		{srv.compactAgents(t.Context(), agents)[0].Work, srv.compactAgents(t.Context(), agents)[1].Work},
	} {
		if got[0] == nil || got[0].Reason != work.Cards["asks"].Reason || got[1] != nil {
			t.Errorf("work %+v", got)
		}
	}
	if compact := srv.compactAgents(t.Context(), agents)[0]; compact.Glance != service.GlanceWorking {
		t.Errorf("its own state is %q", compact.Glance)
	}
}

// A run needs the operator by the decisions of its item that are its own:
// what its steps wait for says nothing of that.
func TestRunsNeedTheOperatorByTheirDecisions(t *testing.T) {
	t.Parallel()
	work := newSurfaceWork(t)
	srv := New(workBoard(), nil, nil, ":0")
	srv.SetWorkItems(work)
	runs := []store.WorkflowRun{{ID: "wr-gate"}, {ID: "wr-idle", NeedsAttention: true, AttentionReason: "agent idle before step completion"}, {ID: "wr-none", NeedsAttention: true}}
	srv.showRuns(t.Context(), listedRuns(runs)...)
	if work.reads != 1 || !runs[0].NeedsAttention || runs[0].AttentionReason != work.Runs["wr-gate"].Decisions[0].Reason || runs[1].NeedsAttention || runs[1].AttentionReason != "" || runs[2].NeedsAttention {
		t.Errorf("%d reads, %+v", work.reads, runs)
	}
	view := &store.WorkflowRunView{Run: store.WorkflowRun{ID: "wr-asks"}, Attempts: []store.WorkflowStepAttempt{
		{ID: "first", Path: "build", NeedsAttention: true}, {ID: "other", Path: "land", NeedsAttention: true, AttentionReason: "it waits"}, {ID: "newest", Path: "build"},
	}}
	if srv.shownRun(t.Context(), view); !view.Run.NeedsAttention || view.Attempts[0].NeedsAttention || view.Attempts[1].NeedsAttention || !view.Attempts[2].NeedsAttention || view.Attempts[1].AttentionReason != "it waits" {
		t.Errorf("view %+v", view)
	}
	graph := srv.showGraphRuns(t.Context(), service.AgentGraph{Runs: map[string]service.AgentGraphRun{"wr-gate": {}, "wr-idle": {NeedsAttention: true}}})
	if !graph.Runs["wr-gate"].NeedsAttention || graph.Runs["wr-idle"].NeedsAttention {
		t.Errorf("graph %+v", graph.Runs)
	}
	// What is last known is said to be, and the newest of a run's attempts
	// asks nothing by it; a decision that is sure leads one that is not.
	known := func(id string) service.CardDecision {
		return service.CardDecision{Reason: id, LastKnown: true, Run: &service.WorkDecisionRun{Step: "build"}}
	}
	work.Runs["wr-known"] = &service.RunWork{Decisions: []service.CardDecision{known("maybe")}}
	work.Runs["wr-both"] = &service.RunWork{Decisions: []service.CardDecision{known("maybe"), {Reason: "for sure", Run: &service.WorkDecisionRun{Step: "land"}}}}
	for id, want := range map[string]store.WorkflowRun{
		"wr-known": {NeedsAttention: true, AttentionReason: "maybe", AttentionLastKnown: true}, "wr-both": {NeedsAttention: true, AttentionReason: "for sure"},
	} {
		view := srv.shownRun(t.Context(), &store.WorkflowRunView{Run: store.WorkflowRun{ID: id}, Attempts: []store.WorkflowStepAttempt{{Path: "build", NeedsAttention: true}, {Path: "land"}}})
		if run := view.Run; run.NeedsAttention != want.NeedsAttention || run.AttentionReason != want.AttentionReason || run.AttentionLastKnown != want.AttentionLastKnown || view.Attempts[0].NeedsAttention || view.Attempts[1].NeedsAttention != (id == "wr-both") {
			t.Errorf("%s: %+v", id, view)
		}
	}
	if known := srv.showGraphRuns(t.Context(), service.AgentGraph{Runs: map[string]service.AgentGraphRun{"wr-known": {}}}).Runs["wr-known"]; !known.NeedsAttention || !known.AttentionLastKnown {
		t.Errorf("graph %+v", known)
	}
	if srv.shownRun(t.Context(), nil) != nil {
		t.Error("a run of nothing")
	}
}

// An agent's runs on the graph are ordered by what the engine says of them,
// not by what their steps wait for: one that needs the operator for sure,
// then one that may, then the newest.
func TestTheGraphOrdersAnAgentsRunsByWhatTheyShow(t *testing.T) {
	t.Parallel()
	work := newSurfaceWork(t)
	work.Runs = map[string]*service.RunWork{
		"old":   {Decisions: []service.CardDecision{{Reason: "asks"}}},
		"known": {Decisions: []service.CardDecision{{Reason: "asked", LastKnown: true}}},
	}
	srv := New(workBoard(), nil, nil, ":0")
	srv.SetWorkItems(work)
	places := []service.AgentWorkflowPlace{{RunID: "new"}, {RunID: "mid"}, {RunID: "known"}, {RunID: "old"}}
	graph := srv.showGraphRuns(t.Context(), service.AgentGraph{Agents: map[string]service.AgentGraphPlace{"a": {Workflows: places}},
		Runs: map[string]service.AgentGraphRun{"new": {}, "mid": {NeedsAttention: true}, "known": {}, "old": {}}})
	var got []string
	for _, place := range graph.Agents["a"].Workflows {
		got = append(got, place.RunID)
	}
	if want := []string{"old", "known", "new", "mid"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}
