package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// What may be declared of a work item (LEG-740): what is new is checked
// against what Legato knows of its target, and of every other item's waits.

// errConditionsFull: as many stand on the card as may.
var errConditionsFull = fmt.Errorf("%w: %d stand on it already", ErrConditionInvalid, maxDeclaredConditions)

// checkNew checks a condition that does not stand yet.
func (e *WorkEngine) checkNew(ctx context.Context, by WorkCaller, row store.WorkConditionRow) error {
	standing, err := e.standing(ctx)
	if err != nil || slices.ContainsFunc(standing, row.SameAs) {
		return err
	}
	another := func(other store.WorkConditionRow) bool { return other.TaskID != row.TaskID }
	if len(slices.DeleteFunc(slices.Clone(standing), another)) >= maxDeclaredConditions {
		return errConditionsFull
	}
	for _, check := range []func(context.Context, WorkCaller, store.WorkConditionRow) error{e.refuseUnknownRepo, e.refuseElsewhere, e.refuseMissing} {
		if err := check(ctx, by, row); err != nil {
			return err
		}
	}
	return e.checkDeclared(ctx, row, standing)
}

// standing are the declared conditions that stand, but for those of cards
// away on a worker.
func (e *WorkEngine) standing(ctx context.Context) ([]store.WorkConditionRow, error) {
	rows, err := e.db.ListWorkConditions(ctx, nil)
	if err != nil {
		return nil, err
	}
	away, err := e.db.ListAwayTasks(ctx)
	return slices.DeleteFunc(rows, func(row store.WorkConditionRow) bool { return isAway(away, row.TaskID) }), err
}

func isAway(away []store.AwayTask, taskID string) bool {
	return slices.ContainsFunc(away, func(a store.AwayTask) bool { return a.TaskID == taskID })
}

// refuseUnknownRepo refuses a pull request of a repository Legato does not
// work in, on an agent's word: Legato's token may read more than the agent
// may. Nothing of it is read, or said.
func (e *WorkEngine) refuseUnknownRepo(ctx context.Context, by WorkCaller, row store.WorkConditionRow) error {
	if row.Predicate != WorkPredicateMerged || by.Kind == WorkFromOperator || by.Kind == WorkFromReeve {
		return nil
	}
	repo, _, _ := parseWorkPRID(row.Target)
	if slices.ContainsFunc(e.opts.Repositories, func(known string) bool { return strings.EqualFold(known, repo) }) {
		return nil
	}
	knows, err := e.db.KnowsRepository(ctx, repo)
	if err == nil && !knows {
		err = fmt.Errorf("%w: Legato does not work in %s, so only the operator may name a pull request of it", ErrConditionNotAllowed, repo)
	}
	return err
}

// refuseElsewhere refuses to wait for an instance to run a card with a pull
// request that is not of Legato's own repository: no instance's commit says
// anything of it.
func (e *WorkEngine) refuseElsewhere(ctx context.Context, _ WorkCaller, row store.WorkConditionRow) error {
	if row.Predicate != WorkPredicateRunning || e.opts.OwnRepo == "" {
		return nil
	}
	task, _ := splitRunning(row.Target)
	links, err := e.db.ListWorkLinksOfTasks(ctx, []string{task})
	for _, link := range links {
		if repo, _, ok := parseWorkPRID(link.ThreadID); ok && link.Kind == store.WorkLinkPR && !strings.EqualFold(repo, e.opts.OwnRepo) {
			return fmt.Errorf("%w: running is told of %s alone, and %s of that card is elsewhere: wait for its merge instead", ErrConditionInvalid, e.opts.OwnRepo, link.ThreadID)
		}
	}
	return err
}

// readPRWait is how long what is declared waits for GitHub.
const readPRWait = 10 * time.Second

// refuseMissing reads a pull request that was not read of late, and refuses
// one that is not there. One that cannot be read now is taken at its word.
func (e *WorkEngine) refuseMissing(ctx context.Context, _ WorkCaller, row store.WorkConditionRow) error {
	if row.Predicate != WorkPredicateMerged || e.opts.ReadPR == nil {
		return nil
	}
	rows, err := prStatusRows(ctx, e.db, []string{row.Target})
	if err != nil {
		return err
	}
	if kept, ok := rows[row.Target]; ok && (kept.State == PRMerged || !e.prBehind(kept)) {
		return nil
	}
	if prNotFound(e.readPR(ctx, row.Target)) {
		return fmt.Errorf("%w: GitHub has no pull request %s that Legato may read", ErrConditionInvalid, row.Target)
	}
	return nil
}

func (e *WorkEngine) prBehind(row store.PRStatusRow) bool {
	return e.opts.Budgets.source(WorkSourceGitHub, "", storeTime(row.ReadAt), e.opts.Now()).Behind
}

// readPR reads a pull request, for so long: what comes later is kept all the
// same.
func (e *WorkEngine) readPR(ctx context.Context, target string) error {
	if err := e.readPRNow(ctx, target); !errors.Is(err, errReadPRLate) {
		return err
	}
	return nil
}

// errReadPRLate is a read of a pull request that takes too long.
var errReadPRLate = errors.New("GitHub did not answer in time")

// readPRNow reads a pull request, for so long.
func (e *WorkEngine) readPRNow(ctx context.Context, target string) error {
	repo, number, _ := parseWorkPRID(target)
	wait := e.opts.ReadPRWait
	if wait == 0 {
		wait = readPRWait
	}
	read := make(chan error, 1)
	go func() { read <- e.opts.ReadPR(context.WithoutCancel(ctx), repo, number) }()
	select {
	case err := <-read:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return errReadPRLate
	}
}

// checkDeclared refuses a condition that is met, that nothing can meet, or
// that closes a loop.
func (e *WorkEngine) checkDeclared(ctx context.Context, row store.WorkConditionRow, standing []store.WorkConditionRow) error {
	facts, err := e.describe(ctx, append(standing, row))
	if err != nil {
		return err
	}
	conditions := facts[row.TaskID].Conditions
	asked := &conditions[len(conditions)-1]
	switch {
	case asked.answer() == WorkMet:
		return fmt.Errorf("%w: it would wait for %s", ErrConditionMet, asked.Label)
	case asked.Predicate == WorkPredicateMerged && asked.Known.State == PRClosed:
		return fmt.Errorf("%w: %s was closed without merging", ErrConditionInvalid, asked.Target)
	}
	return e.refuseLoop(ctx, row.TaskID, facts)
}

// refuseLoop refuses what was declared of every item when, with what each
// waits for besides, it holds an item in a loop, over what findCycles finds
// one in.
func (e *WorkEngine) refuseLoop(ctx context.Context, taskID string, declared map[string]*WorkFacts) error {
	graph := workGraph{}
	r := &workConditionReader{db: e.db, facts: map[string]*WorkFacts{}}
	err := r.addKept(ctx, graph, func(item WorkItem) []WorkCondition {
		if f := declared[item.TaskID]; f != nil {
			f.lastAnswers(item.Conditions)
		}
		return slices.DeleteFunc(item.Conditions, func(c WorkCondition) bool { return c.ID != 0 })
	})
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(declared)) {
		graph.add(id, declared[id].Card.Key, unmetOf(declared[id].conditions()))
	}
	if err := r.addStacks(ctx, graph); err != nil {
		return err
	}
	if loop := graph.cycle(taskID); loop != "" {
		return fmt.Errorf("%w: %s", ErrConditionCycle, loop)
	}
	return nil
}

// describe reads what is known of declared conditions, as facts of their
// items that hold nothing else.
func (e *WorkEngine) describe(ctx context.Context, rows []store.WorkConditionRow) (map[string]*WorkFacts, error) {
	r := &workConditionReader{db: e.db, opts: e.opts, now: e.opts.Now(), facts: map[string]*WorkFacts{}, states: map[string]WorkTargetFact{}, tickets: map[string]time.Time{}}
	for _, row := range rows {
		if r.facts[row.TaskID] == nil {
			r.facts[row.TaskID] = &WorkFacts{TaskID: row.TaskID}
			r.ids = append(r.ids, row.TaskID)
		}
		r.addDeclared(row)
	}
	for _, step := range []func(context.Context) error{r.readPRTargets, r.readCardTargets, r.readMerges, r.readTicketTimes, r.know} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	items, err := e.db.ListWorkCards(ctx, r.ids)
	for _, item := range items {
		r.facts[item.ID].Card.Key = firstNonEmpty(strings.TrimSpace(item.RemoteID), item.ID)
	}
	return r.facts, err
}

func (e *WorkEngine) declared(ctx context.Context, rows []store.WorkConditionRow) ([]DeclaredCondition, error) {
	facts, err := e.describe(ctx, rows)
	if err != nil {
		return nil, err
	}
	out := []DeclaredCondition{}
	for _, row := range rows {
		for _, c := range facts[row.TaskID].Conditions {
			if c.ID == row.ID {
				out = append(out, DeclaredCondition{ID: row.ID, TaskID: row.TaskID, Predicate: row.Predicate, Target: row.Target, Label: c.Label,
					Source: row.Source, DeclaredBy: row.DeclaredBy, Reason: row.Reason, CreatedAt: row.CreatedAt})
			}
		}
	}
	return out, nil
}
