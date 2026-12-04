package server

import (
	"context"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// What other answers show of the work (LEG-746): each is read from the state
// engine in one batch for the whole answer. Without the engine, or while it
// cannot be read, an answer says nothing of the work; nothing here works a
// state out instead.

// readWork reads the work of some things by their IDs, none without the
// engine.
func readWork[T any](ctx context.Context, items WorkItems, ids []string, read func(WorkItems, context.Context, []string) (map[string]T, error)) map[string]T {
	if items == nil || len(ids) == 0 {
		return nil
	}
	work, err := read(items, ctx, ids)
	// codeeval-ignore lost-errors/log-and-continue: documented above: while the engine cannot be read an answer says nothing of the work, and nothing works a state out instead
	if err != nil {
		log.Printf("work items: %v", err)
	}
	return work
}

// cardWork is the work of some cards, by card.
func (s *Server) cardWork(ctx context.Context, taskIDs ...string) map[string]*service.CardWork {
	return readWork(ctx, s.workItems, taskIDs, WorkItems.CardWork)
}

// showCardWork puts the work on the cards of a board: one read for all.
func (s *Server) showCardWork(ctx context.Context, columns []ColumnResponse, taskIDs []string) map[string]*service.CardWork {
	work := s.cardWork(ctx, taskIDs...)
	for _, column := range columns {
		for i := range column.Cards {
			column.Cards[i].Work = work[column.Cards[i].ID]
		}
	}
	return work
}

// agentWork is the work of the item each agent is tied to, by execution.
func (s *Server) agentWork(ctx context.Context, agents []service.AgentSession) map[string]*service.CardWork {
	ids := make([]string, 0, len(agents))
	for _, agent := range agents {
		ids = append(ids, agent.ExecutionID)
	}
	return readWork(ctx, s.workItems, ids, WorkItems.AgentWork)
}

// runWork is what some runs show of the work, by run.
func (s *Server) runWork(ctx context.Context, runIDs ...string) map[string]*service.RunWork {
	return readWork(ctx, s.workItems, runIDs, WorkItems.RunWork)
}

// showRuns has each run say it needs the operator when a decision of its item
// is of it, and why: what a run's own steps wait for says nothing of that.
func (s *Server) showRuns(ctx context.Context, runs ...*store.WorkflowRun) {
	ids := make([]string, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	work := s.runWork(ctx, ids...)
	for _, run := range runs {
		work[run.ID].ShowRun(run)
	}
}

// listedRuns are the runs of a list, to show.
func listedRuns(runs []store.WorkflowRun) []*store.WorkflowRun {
	out := make([]*store.WorkflowRun, len(runs))
	for i := range runs {
		out[i] = &runs[i]
	}
	return out
}

// shownRun is a run as an answer gives it.
func (s *Server) shownRun(ctx context.Context, view *store.WorkflowRunView) *store.WorkflowRunView {
	if view != nil {
		s.runWork(ctx, view.Run.ID)[view.Run.ID].ShowView(view)
	}
	return view
}

// newestRuns are each workflow's newest run, to show.
func newestRuns(stats *service.WorkflowStats) []*store.WorkflowRun {
	var out []*store.WorkflowRun
	for _, stat := range stats.Workflows {
		if stat.Last != nil {
			out = append(out, stat.Last)
		}
	}
	return out
}
