package service

import (
	"context"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// What decisions need besides the facts and conditions (LEG-742): who the
// operator is on GitHub, whose pull requests are Legato's, what the item had
// to decide when it was last worked out, and how much it frees.

// readOperator reads who the operator is on GitHub, which pull requests
// Legato's Apps opened, and the decisions the items had.
func (r *workConditionReader) readOperator(ctx context.Context) error {
	operator, err := r.db.GetInstanceValue(ctx, operatorLoginKey)
	if err != nil {
		return err
	}
	apps, err := workAppLogins(ctx, r.db, r.opts)
	if err != nil {
		return err
	}
	for id, f := range r.facts {
		f.Operator = operator
		for i := range f.PRs {
			f.PRs[i].ByApp = f.PRs[i].Author != "" && anyLogin(apps, f.PRs[i].Author)
		}
		if row, ok := r.before[id]; ok {
			f.open(workOfRow(row).WorkState)
		}
	}
	return nil
}

// workAppLogins are the logins of Legato's GitHub Apps, learned and configured.
func workAppLogins(ctx context.Context, db *store.Store, opts WorkEngineOptions) ([]string, error) {
	learned, err := db.GitHubAppLogins(ctx)
	return append(learned, botLogins(opts.AppLogins)...), err
}

// open keeps the decisions of a state, and since when each can be decided.
func (f *WorkFacts) open(had WorkState) {
	if had.Decision == nil {
		return
	}
	for _, d := range append([]WorkDecision{*had.Decision}, had.Also...) {
		f.Open = append(f.Open, WorkOpenFact{ID: d.ID, Since: d.Since})
	}
}

// fromMerges adds the merges that are another person's: of a pull request
// they opened that is ready, at the head its review loop approves.
func (r *workConditionReader) fromMerges(context.Context) error {
	r.eachOpen(func(f *WorkFacts, pr *WorkPRFact) {
		if who := f.mergerOf(pr); who != "" && pr.mergesItself() == "" && pr.Verdict.State == PRReady && f.loopAllows(pr) {
			c := f.waitFor(WorkPredicateMergedBy, pr.id(), WorkFromMerge, who)
			c.On, c.Known = pr.id(), WorkTargetFact{State: pr.Verdict.State, Behind: r.opts.Budgets.source(WorkSourceGitHub, "", pr.ReadAt, r.now).Behind}
		}
	})
	return nil
}

// readFrees counts what waits for each item, and for each merge of one with
// several, as the rows have it.
func (r *workConditionReader) readFrees(ctx context.Context) error {
	rows, err := r.db.ListWaitingWorkItems(ctx)
	if err != nil {
		return err
	}
	items := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, workOfRow(row))
	}
	waiting := newWorkWaiting(items)
	for id, f := range r.facts {
		f.Frees = waiting.unblocked(id).Count
		for i := range f.PRs {
			target := workTarget{WorkPredicateMerged, f.PRs[i].id()}
			waits := slices.DeleteFunc(slices.Clone(waiting.onTarget[target]), func(item *WorkItem) bool { return item.TaskID == id })
			f.PRs[i].Frees = waiting.through(waits, id).Count
		}
	}
	return nil
}
