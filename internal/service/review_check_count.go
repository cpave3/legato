package service

import (
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// CheckFailingOnBase is a check failing on a pull request's head that also
// fails on its base branch: not the pull request's doing, so it is noted
// on the loop and never routed to the author (LEG-711).
const CheckFailingOnBase = "failing_on_base"

// AnswerOnBase marks a closed check item whose check fails on the base
// too: the Shipping and run pages list it as "also failing on <base>".
const AnswerOnBase = "on_base"

// baseHistoryDepth is how many of the base's newest commits are read for
// the newest completed run of a check (the newest may still be running).
const baseHistoryDepth = 3

// explicitChecks are the checks that count whatever the base does: those
// branch protection requires (the head says so), else the configured ones.
func explicitChecks(head []WatchCheck, configured []string) []string {
	var required []string
	for _, c := range head {
		if c.Required && !slices.Contains(required, c.Name) {
			required = append(required, c.Name)
		}
	}
	if len(required) > 0 {
		return required
	}
	return configured
}

// countChecks are the checks of a pull request's head that count (LEG-711):
// every one, each name once (latestRun). The explicit ones come first, in
// their order, and count as they stand, a cancelled one or one that did not
// run (CheckNotRun) pending a run (with missingPending, one the head lacks
// is pending too). Every other check follows in the head's order: a
// cancelled one or one that did not run is left out, and a failing one the
// base fails too (onBase) is CheckFailingOnBase.
func countChecks(head []WatchCheck, explicit []string, missingPending bool, onBase func(name string) bool) []WatchCheck {
	out := countExplicit(head, explicit, missingPending)
	var seen []string
	for _, c := range head {
		if slices.Contains(seen, c.Name) || slices.Contains(explicit, c.Name) {
			continue
		}
		seen = append(seen, c.Name)
		if c, ok := countOther(head, c.Name, onBase); ok {
			out = append(out, c)
		}
	}
	return out
}

// countExplicit are the explicit checks as they stand: a cancelled one
// pending a re-run, and with missingPending one the head lacks pending.
func countExplicit(head []WatchCheck, explicit []string, missingPending bool) []WatchCheck {
	var out []WatchCheck
	for _, name := range explicit {
		c, ok := latestRun(head, name)
		if !ok && missingPending {
			c, ok = WatchCheck{Name: name, State: CheckPending}, true
		}
		if !ok {
			continue
		}
		if cancelled(c) || c.State == CheckNotRun {
			c.State = CheckPending
		}
		out = append(out, c)
	}
	return out
}

// countOther is a check that is not explicit, if it counts: a cancelled one
// or one that did not run does not, and a failing one the base fails too is
// CheckFailingOnBase.
func countOther(head []WatchCheck, name string, onBase func(name string) bool) (WatchCheck, bool) {
	c, _ := latestRun(head, name)
	if cancelled(c) || c.State == CheckNotRun {
		return c, false
	}
	if c.State == CheckFailing && onBase(name) {
		c.State = CheckFailingOnBase
	}
	return c, true
}

// latestRun is what stands for a check among its runs: of each workflow
// and event that runs it the latest (latestOfGroup), and of those the one
// that says most against it (failing, pending or not run, passing, then
// cancelled), so two workflows with a job of one name never hide each
// other.
func latestRun(checks []WatchCheck, name string) (WatchCheck, bool) {
	var best WatchCheck
	found, required := false, false
	var groups []string
	for _, c := range checks {
		if c.Name != name {
			continue
		}
		required = required || c.Required
		if slices.Contains(groups, c.Group) {
			continue
		}
		groups = append(groups, c.Group)
		latest := latestOfGroup(checks, name, c.Group)
		if !found || checkWeight(latest) > checkWeight(best) {
			best, found = latest, true
		}
	}
	best.Required = required
	return best, found
}

// checkWeight orders the runs of one name in different workflows.
func checkWeight(c WatchCheck) int {
	switch {
	case cancelled(c):
		return 0
	case c.State == CheckFailing:
		return 3
	case c.State == CheckPending, c.State == CheckNotRun:
		return 2
	}
	return 1
}

// latestOfGroup is the run of a check in one group that stands: one not
// cancelled over a cancelled one (a newer push or a re-run superseded it),
// then one not skipped over a skipped one, then the newest (newerCheck).
//
// A skipped run is no result for the head when the head has a real one
// (LEG-1038): a workflow that skips its jobs on a draft skips them when
// the steward turns the pull request into a draft after a check failed,
// and that skipped run must not read as the failure passing, or the
// steward marks it ready again, CI fails again at the same head, and the
// two flip it for ever. A real re-run (an explicit retry) is newer and not
// skipped, so it stands.
func latestOfGroup(checks []WatchCheck, name, group string) WatchCheck {
	var best WatchCheck
	found := false
	for _, c := range checks {
		if c.Name != name || c.Group != group {
			continue
		}
		switch {
		case !found:
		case cancelled(best) != cancelled(c):
			if cancelled(c) {
				continue
			}
		case skipped(best) != skipped(c):
			if skipped(c) {
				continue
			}
		case !newerCheck(c, best):
			continue
		}
		best, found = c, true
	}
	return best
}

// newerCheck says whether a check run is newer than another: of a newer
// workflow run (the larger suite), else a newer attempt of the same one (the
// larger run ID). A re-run of an older workflow run has the largest run ID,
// and is not the newest (#504).
func newerCheck(c, than WatchCheck) bool {
	if c.SuiteID != than.SuiteID {
		return c.SuiteID > than.SuiteID
	}
	return c.RunID > than.RunID
}

// cancelled says a check run was cancelled: GitHub's REST and GraphQL
// spell it in different cases.
func cancelled(c WatchCheck) bool {
	return strings.EqualFold(c.Conclusion, "cancelled")
}

// skipped says a check run completed as skipped: GitHub's REST and
// GraphQL spell it in different cases.
func skipped(c WatchCheck) bool {
	return strings.EqualFold(c.Conclusion, "skipped")
}

// failingOnBase says whether the base fails a check: the newest completed,
// not cancelled run of it among the base's commits (newest first) failed.
// A check the base never finished is not the base's.
func failingOnBase(history [][]WatchCheck, name string) bool {
	for _, commit := range history {
		c, ok := latestRun(commit, name)
		if !ok || c.State == CheckPending || cancelled(c) {
			continue
		}
		return c.State == CheckFailing
	}
	return false
}

// goneChecks are the open check items of a pull request read on an
// earlier head whose check the new head does not run at all (names are
// every check on it): closed, as nothing will report them again. A head
// with no checks yet closes nothing, as its CI may not have started.
func goneChecks(items []store.HandoffReviewItem, number int, head string, names []string) []store.HandoffReviewItem {
	if len(names) == 0 {
		return nil
	}
	var out []store.HandoffReviewItem
	for _, item := range items {
		if item.Kind != ItemCheck || item.PR != number || item.Closed || item.SourceID == head {
			continue
		}
		name, ok := strings.CutPrefix(item.ID, "k-"+strconv.Itoa(number)+"-")
		if !ok || slices.Contains(names, name) {
			continue
		}
		item.Closed = true
		out = append(out, item)
	}
	return out
}
