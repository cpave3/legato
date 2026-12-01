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
func (s *Server) showCardWork(ctx context.Context, columns []ColumnResponse, taskIDs []string) {
	work := s.cardWork(ctx, taskIDs...)
	for _, column := range columns {
		for i := range column.Cards {
			column.Cards[i].Work = work[column.Cards[i].ID]
		}
	}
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
		showRun(run, work[run.ID])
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

func showRun(run *store.WorkflowRun, work *service.RunWork) {
	run.NeedsAttention, run.AttentionReason = false, ""
	if work != nil && len(work.Decisions) > 0 {
		run.NeedsAttention, run.AttentionReason = true, work.Decisions[0].Reason
	}
}

// showRunView is showRuns of one run, with its attempts: the newest of each
// step a decision is of asks. An attempt keeps why its agent stopped.
func showRunView(view *store.WorkflowRunView, work *service.RunWork) {
	if view == nil {
		return
	}
	showRun(&view.Run, work)
	steps := map[string]bool{}
	if work != nil {
		for _, d := range work.Decisions {
			steps[d.Run.Step] = d.Run.Step != ""
		}
	}
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		attempt := &view.Attempts[i]
		attempt.NeedsAttention = steps[attempt.Path]
		delete(steps, attempt.Path)
	}
}

// shownRun is a run as an answer gives it.
func (s *Server) shownRun(ctx context.Context, view *store.WorkflowRunView) *store.WorkflowRunView {
	if view != nil {
		showRunView(view, s.runWork(ctx, view.Run.ID)[view.Run.ID])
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
