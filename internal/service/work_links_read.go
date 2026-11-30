package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// What other services read of whose work a thread is, by the rules of
// work_links.go as the rows are now.

// linkedPRTask is the board task a pull request belongs to, or "": a task
// that tracks it on one of its branches first (a stack's middle pull request
// too), else owner lookup. branch may be what GitHub says it is of.
func linkedPRTask(ctx context.Context, db *store.Store, owners ReviewRunOwners, repo string, number int, branch string) string {
	if tracked := trackedPRTask(ctx, db, repo, number); tracked != "" || owners == nil {
		return tracked
	}
	matches, err := owners.Lookup(ctx, OwnerQuery{Repo: repo, PR: number, Branch: branch})
	if err != nil || len(matches) == 0 {
		return ""
	}
	return matches[0].Task.ID
}

// trackedPRTask is the board task that tracks a pull request on one of its
// branches (the first, by ID), or "".
func trackedPRTask(ctx context.Context, db *store.Store, repo string, number int) string {
	places, err := db.ListWorkPRsByID(ctx, []string{WorkPRID(repo, number)})
	if err != nil {
		return ""
	}
	if ids := trackedBy(places); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// taskRuns lists a task's runs, newest first: those that are its work, those
// that name it or whose steps worked on it, and every run above them.
func taskRuns(ctx context.Context, db *store.Store, taskID string) ([]store.WorkflowRun, error) {
	naming, err := db.WorkRunIDsNaming(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	linked, err := db.ListWorkLinksForTasks(ctx, taskID)
	if err != nil {
		return nil, err
	}
	seeds := slices.Clone(naming)
	for _, link := range linked {
		if link.Kind == store.WorkLinkRun {
			seeds = append(seeds, link.ThreadID)
		}
	}
	o := newWorkOwners(db)
	listed := map[string]bool{}
	for _, run := range o.readRuns(ctx, seeds) {
		if slices.Contains(naming, run.ID) || o.run(ctx, run.ID).Task == taskID {
			o.markLine(listed, run.ID)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	return db.ListWorkflowRunsByID(ctx, slices.Collect(maps.Keys(listed)))
}

// markLine marks a run and every run above it, among those read.
func (o *workOwners) markLine(marked map[string]bool, id string) {
	for run := o.runs[id]; run != nil && !marked[run.ID]; run = o.runs[run.ParentRunID] {
		marked[run.ID] = true
	}
}

// openReviewLoop is an open review loop, whose work it is, and the step that
// waits on it ("" when none does).
type openReviewLoop struct {
	store.ReviewLoop
	Owner workOwner
	Path  string
}

// handoff says a handed-off card hosts the loop: its author is the card's
// own agent.
func (l openReviewLoop) handoff() bool {
	return l.HandoffID != "" || l.OwnerKind == store.ReviewLoopOwnerHandoff
}

// author is the task whose agent the loop's reviewer answers to, "" for a
// loop no card owns.
func (l openReviewLoop) author() string {
	switch {
	case l.handoff():
		return l.HostTask
	case l.Owner.Via != WorkViaHostTask:
		return l.Owner.Named
	case l.Owner.Task != l.HostTask:
		return l.Owner.Task // the card of the run that hosts it
	}
	return ""
}

// openReviewLoops are the review loops agents are related through, by host
// task: a handoff's while its handoff is open, and a run's while one of its
// steps waits on it (reviewWaitingSteps).
func openReviewLoops(ctx context.Context, db *store.Store) ([]openReviewLoop, error) {
	loops, err := db.ListOpenReviewLoops(ctx)
	if err != nil {
		return nil, err
	}
	waiting, err := reviewLoopSteps(ctx, db)
	if err != nil {
		return nil, err
	}
	o := newWorkOwners(db)
	var out []openReviewLoop
	for _, rec := range loops {
		if rec.Phase == ReviewPhaseEnded || rec.Phase == ReviewPhaseSkipped {
			continue
		}
		path, waits := waiting[rec.RunID]
		l := openReviewLoop{ReviewLoop: rec, Owner: o.reviewLoop(ctx, &rec), Path: path}
		if l.handoff() {
			if waits, err = handoffOpen(ctx, db, l.HostTask); err != nil {
				return nil, err
			}
		}
		if waits {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b openReviewLoop) int { return strings.Compare(a.HostTask, b.HostTask) })
	return out, o.err
}

// reviewLoopSteps is the step each run waits on its review loop in: the one
// the run is at, the newest it started.
func reviewLoopSteps(ctx context.Context, db *store.Store) (map[string]string, error) {
	attempts, err := db.ListWaitingWorkflowAttemptsByExecutors(ctx, slices.Sorted(maps.Keys(reviewWaitingSteps)))
	if err != nil {
		return nil, err
	}
	waiting := map[string]string{}
	for _, attempt := range attempts { // oldest first
		waiting[attempt.RunID] = attempt.Path
	}
	return waiting, nil
}

// handoffOpen says a card's handoff is open.
func handoffOpen(ctx context.Context, db *store.Store, card string) (bool, error) {
	_, err := db.OpenHandoffForTask(ctx, card)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
