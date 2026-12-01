package service

import (
	"context"
	"slices"
)

// What of an item's reviews is current, marked for its page alone (Show): a
// pass may be pinned at a head that an earlier approval was not of, and an
// item keeps the loops and briefs that later ones replaced.

// markCurrent marks the layers approved at the head their pull request is at,
// and the briefs that stand. heads is where each pull request is, by ID: one
// not read, or pushed to since its read, is not in it.
func (f *WorkFacts) markCurrent(heads map[string]string) {
	for i := range f.Loops {
		loop := &f.Loops[i]
		for j := range loop.Layers {
			layer := &loop.Layers[j]
			layer.Approved = layer.CleanHead != "" && heads[WorkPRID(loop.Repo, layer.Number)] == layer.CleanHead
		}
	}
	for i := range f.Briefs {
		f.Briefs[i].Current = f.currentBrief(&f.Briefs[i])
	}
}

// currentBrief says a brief is the newest of a loop that nothing replaced.
func (f *WorkFacts) currentBrief(brief *WorkBriefFact) bool {
	newer := func(b WorkBriefFact) bool { return b.LoopID == brief.LoopID && b.Revision > brief.Revision }
	if slices.ContainsFunc(f.Briefs, newer) {
		return false
	}
	i := slices.IndexFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.ID == brief.LoopID })
	return i >= 0 && !f.replaced(&f.Loops[i])
}

// replaced says newer loops hold every pull request of a closed one.
func (f *WorkFacts) replaced(old *WorkLoopFact) bool {
	if old.Open || len(old.Layers) == 0 {
		return false
	}
	return !slices.ContainsFunc(old.Layers, func(layer WorkLayerFact) bool {
		pr := &WorkPRFact{Repo: old.Repo, Number: layer.Number}
		return !slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.CreatedAt.After(old.CreatedAt) && loop.layer(pr) != nil })
	})
}

// heads are where the item's own pull requests are.
func (f *WorkFacts) heads() map[string]string {
	out := map[string]string{}
	for i := range f.PRs {
		if pr := &f.PRs[i]; pr.Head != "" && !pr.Stale {
			out[pr.id()] = pr.Head
		}
	}
	return out
}

// readCurrent reads where the pull requests of other cards in the item's
// loops are, and marks what is current.
func (r *workThreadsReader) readCurrent(ctx context.Context) error {
	heads, others := r.f.heads(), map[string][]int{}
	for _, loop := range r.f.Loops {
		for _, layer := range loop.Layers {
			others[loop.Repo] = append(others[loop.Repo], layer.Number)
		}
	}
	for repo, numbers := range others {
		rows, err := r.db.PRStatuses(ctx, repo, numbers)
		if err != nil {
			return err
		}
		for number, row := range rows {
			if status, read := keptStatus(row); read && !status.Stale && status.Head != "" {
				heads[WorkPRID(repo, number)] = status.Head
			}
		}
	}
	r.f.markCurrent(heads)
	return nil
}
