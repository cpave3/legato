package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Pure eval schedules (LEG-930, spec LEG-905 § Pure evals, Schedules): a
// pure eval's schedule is in the workflow grammar, with catch_up: skip by
// default. Its due times are keyed by eval and due time (the cells' due_at,
// RFC 3339 in UTC), so a due time makes every cell once whichever tick, or
// process, reaches it first. TickSchedules runs in the process that serves
// the broker, on the starter's tick.

// TickSchedules makes the cells of each scheduled pure eval's latest due
// time, when it fell within the last few minutes (the workflow schedules'
// window); an older one was missed while no Legato ticked, and is skipped,
// unless the schedule says catch_up: once: then the newest missed due time
// runs once, late, for an eval that has run before and has no cells since
// it. A schedule with enabled: false makes none. It returns what it made,
// by eval name, and the errors joined.
func (p *EvalPure) TickSchedules(ctx context.Context) ([]EvalPureRun, error) {
	now := p.opts.Now()
	loaded := p.evals(ctx)
	slices.SortFunc(loaded, func(a, b workflowengine.LoadedEval) int { return strings.Compare(a.Name, b.Name) })
	var out []EvalPureRun
	var errs []error
	for _, l := range loaded {
		e := l.Eval
		if !l.Valid || e == nil || e.Kind != workflowengine.EvalPure || e.Schedule == nil {
			continue
		}
		if e.Schedule.Enabled != nil && !*e.Schedule.Enabled {
			continue
		}
		due, ok := p.dueNow(ctx, l, now)
		if !ok {
			continue
		}
		run, err := p.run(ctx, l, EvalPureRunRequest{DueAt: due.UTC().Format(time.RFC3339)})
		if err != nil {
			errs = append(errs, fmt.Errorf("eval %s: %w", l.Name, err))
			continue
		}
		if len(run.Cells) > 0 {
			out = append(out, run)
		}
	}
	return out, errors.Join(errs...)
}

// dueNow is the due time of an eval's schedule to run now: its latest,
// within the tick window, or with catch_up: once the newest missed one
// that no cells cover yet.
func (p *EvalPure) dueNow(ctx context.Context, l workflowengine.LoadedEval, now time.Time) (time.Time, bool) {
	schedule := l.Eval.Schedule
	due, ok := schedule.Prev(now.Add(time.Nanosecond), p.opts.Zone)
	if !ok {
		return time.Time{}, false
	}
	if now.Sub(due) <= scheduleTickWindow {
		return due, true
	}
	if l.Eval.ScheduleCatchUp() != workflowengine.CatchUpOnce {
		return time.Time{}, false
	}
	latest, err := p.db.LatestPureEvalDueAt(ctx, l.Name)
	if err != nil || latest == "" {
		// An eval that never ran has nothing to catch up.
		return time.Time{}, false
	}
	last, err := time.Parse(time.RFC3339, latest)
	if err != nil || !last.Before(due) {
		return time.Time{}, false
	}
	return due, true
}
