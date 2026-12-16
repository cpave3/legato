package service

import (
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func checkStates(checks []WatchCheck) map[string]string {
	out := map[string]string{}
	for _, c := range checks {
		out[c.Name] = c.State
	}
	return out
}

func neverOnBase(string) bool { return false }

// With no branch protection and nothing configured, every check on the
// head counts: a failing one is routed (LEG-711, PR #458's go job).
func TestEveryCheckCountsWithoutProtectionOrConfiguration(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "go", State: CheckFailing, Conclusion: "failure", RunID: 10},
		{Name: "web", State: CheckPassing, Conclusion: "success", RunID: 11},
		{Name: "docs", State: CheckPending, RunID: 12},
	}
	got := checkStates(countChecks(head, nil, false, neverOnBase))
	want := map[string]string{"go": CheckFailing, "web": CheckPassing, "docs": CheckPending}
	if len(got) != len(want) {
		t.Fatalf("counted %v, want %v", got, want)
	}
	for name, state := range want {
		if got[name] != state {
			t.Fatalf("counted %v, want %v", got, want)
		}
	}
}

// A failing check that also fails on the base is noted, not routed; one
// that fails on the head only is routed.
func TestAFailingCheckAlsoFailingOnTheBaseIsNotRouted(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "go", State: CheckFailing, Conclusion: "failure", RunID: 1},
		{Name: "lint", State: CheckFailing, Conclusion: "failure", RunID: 2},
	}
	onBase := func(name string) bool { return name == "lint" }
	got := checkStates(countChecks(head, nil, false, onBase))
	if got["go"] != CheckFailing || got["lint"] != CheckFailingOnBase {
		t.Fatalf("counted %v", got)
	}
}

// A check still running is pending, never failing; skipped and neutral
// pass; a cancelled one does not count, and a cancelled run a newer run of
// the same check superseded is ignored.
func TestRunningSkippedAndCancelledChecksDoNotFail(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "go", State: CheckPending, RunID: 5},
		{Name: "skipped", State: CheckPassing, Conclusion: "SKIPPED", RunID: 6},
		{Name: "neutral", State: CheckPassing, Conclusion: "NEUTRAL", RunID: 7},
		{Name: "cancelled", State: CheckFailing, Conclusion: "CANCELLED", RunID: 8},
		{Name: "web", State: CheckFailing, Conclusion: "CANCELLED", RunID: 20},
		{Name: "web", State: CheckPassing, Conclusion: "SUCCESS", RunID: 19},
		{Name: "e2e", State: CheckFailing, Conclusion: "FAILURE", RunID: 30},
		{Name: "e2e", State: CheckPassing, Conclusion: "SUCCESS", RunID: 31},
	}
	got := checkStates(countChecks(head, nil, false, neverOnBase))
	want := map[string]string{"go": CheckPending, "skipped": CheckPassing, "neutral": CheckPassing, "web": CheckPassing, "e2e": CheckPassing}
	if len(got) != len(want) {
		t.Fatalf("counted %v, want %v", got, want)
	}
	for name, state := range want {
		if got[name] != state {
			t.Fatalf("counted %v, want %v", got, want)
		}
	}
}

// Branch protection's required checks count as before, failing even when
// the base fails them too, and absent ones are pending; every other failing
// check counts as well, unless the base fails it.
func TestRequiredChecksCountAndSoDoesAnyOtherFailingCheck(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "extra", State: CheckFailing, Conclusion: "failure", RunID: 3},
		{Name: "build", State: CheckFailing, Conclusion: "failure", RunID: 1, Required: true},
		{Name: "flaky-on-main", State: CheckFailing, Conclusion: "failure", RunID: 4},
		{Name: "cancelled-required", State: CheckFailing, Conclusion: "cancelled", RunID: 5, Required: true},
	}
	onBase := func(name string) bool { return name == "build" || name == "flaky-on-main" }
	explicit := []string{"build", "cancelled-required", "lint"}
	counted := countChecks(head, explicit, true, onBase)
	var names []string
	for _, c := range counted {
		names = append(names, c.Name)
	}
	// The explicit ones first, in their order, then the rest as the head has
	// them.
	if want := []string{"build", "cancelled-required", "lint", "extra", "flaky-on-main"}; !slices.Equal(names, want) {
		t.Fatalf("order %v, want %v", names, want)
	}
	got := checkStates(counted)
	if got["build"] != CheckFailing || got["cancelled-required"] != CheckPending || got["lint"] != CheckPending ||
		got["extra"] != CheckFailing || got["flaky-on-main"] != CheckFailingOnBase {
		t.Fatalf("counted %v", got)
	}
}

func TestExplicitChecksAreTheRequiredElseTheConfigured(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{{Name: "a", Required: true}, {Name: "b"}, {Name: "a", Required: true}}
	if got := explicitChecks(head, []string{"c"}); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("with protection: %v", got)
	}
	if got := explicitChecks([]WatchCheck{{Name: "b"}}, []string{"c"}); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("without: %v", got)
	}
}

// The base fails a check when the newest completed run of it among the
// base's newest commits failed: a run still going, or a cancelled one, is
// passed over for an older commit's.
func TestFailingOnBaseReadsTheNewestCompletedRun(t *testing.T) {
	t.Parallel()
	history := [][]WatchCheck{
		{{Name: "go", State: CheckPending}, {Name: "web", State: CheckPassing, Conclusion: "SUCCESS"}, {Name: "docs", State: CheckFailing, Conclusion: "CANCELLED"}},
		{{Name: "go", State: CheckFailing, Conclusion: "FAILURE"}, {Name: "web", State: CheckFailing, Conclusion: "FAILURE"}, {Name: "docs", State: CheckFailing, Conclusion: "FAILURE"}},
	}
	for name, want := range map[string]bool{"go": true, "web": false, "docs": true, "missing": false} {
		if got := failingOnBase(history, name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

// A check failing on the base too closes its item as noted on the base,
// never handled by the author; it opens again when only the head fails it,
// and a pass clears the note.
func TestACheckFailingOnTheBaseIsNotedOnAClosedItem(t *testing.T) {
	t.Parallel()
	s := &ReviewPassService{opts: ReviewPassOptions{}}
	s.opts.Now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	l := ReviewLoop{TaskID: "T-1", Repo: "cpave3/legato"}
	loop := &store.HandoffReview{TaskID: "T-1", Pass: 2}

	item, write, fresh := s.applyCheck(l, loop, 458, "head1", CheckResult{Name: "go", State: CheckFailingOnBase, Conclusion: "failure", URL: "u"}, store.HandoffReviewItem{}, false)
	if !write || fresh || !item.Closed || item.Answer != AnswerOnBase || item.Kind != ItemCheck || item.ID != "k-458-go" || !item.Delivered {
		t.Fatalf("new on-base item %+v, write %v, fresh %v", item, write, fresh)
	}
	if _, write, _ := s.applyCheck(l, loop, 458, "head1", CheckResult{Name: "go", State: CheckFailingOnBase}, item, true); write {
		t.Fatal("rewrote an unchanged on-base item")
	}

	// Main is green again and the head still fails: the author's.
	again, write, fresh := s.applyCheck(l, loop, 458, "head1", CheckResult{Name: "go", State: CheckFailing, Conclusion: "failure"}, item, true)
	if !write || !fresh || again.Closed || again.Answer != "" || again.Version != item.Version+1 {
		t.Fatalf("reopened %+v, write %v, fresh %v", again, write, fresh)
	}

	// An open item whose check the base now fails too is closed, noted.
	closed, write, _ := s.applyCheck(l, loop, 458, "head2", CheckResult{Name: "go", State: CheckFailingOnBase}, again, true)
	if !write || !closed.Closed || closed.Answer != AnswerOnBase {
		t.Fatalf("closed %+v", closed)
	}

	// It passes: the note goes.
	passed, write, _ := s.applyCheck(l, loop, 458, "head3", CheckResult{Name: "go", State: CheckPassing}, closed, true)
	if !write || !passed.Closed || passed.Answer != "" {
		t.Fatalf("passed %+v", passed)
	}
}

// An open check item whose check the new head does not run at all is
// closed; one read on this head, or on a head with no checks yet, stays.
func TestACheckGoneFromTheNewHeadClosesItsItem(t *testing.T) {
	t.Parallel()
	items := []store.HandoffReviewItem{
		{ID: "k-7-docs", Kind: ItemCheck, PR: 7, SourceID: "old"},
		{ID: "k-7-go", Kind: ItemCheck, PR: 7, SourceID: "old"},
		{ID: "k-7-web", Kind: ItemCheck, PR: 7, SourceID: "new"},
		{ID: "k-8-docs", Kind: ItemCheck, PR: 8, SourceID: "old"},
		{ID: "k-7-lint", Kind: ItemCheck, PR: 7, SourceID: "old", Closed: true},
		{ID: "c-7-1", Kind: ItemComment, PR: 7, SourceID: "old"},
	}
	closed := goneChecks(items, 7, "new", []string{"go"})
	if len(closed) != 1 || closed[0].ID != "k-7-docs" || !closed[0].Closed {
		t.Fatalf("closed %+v", closed)
	}
	if closed := goneChecks(items, 7, "new", nil); len(closed) != 0 {
		t.Fatalf("closed on a head with no checks yet: %+v", closed)
	}
}

// A check item belongs to the head it failed on (LEG-719): once the check
// passes, the item closes whatever answered it, a reply included; a check
// still failing on the new head leaves a replied item open.
func TestAPassingCheckClosesItsItemWhateverAnsweredIt(t *testing.T) {
	t.Parallel()
	s := &ReviewPassService{opts: ReviewPassOptions{}}
	s.opts.Now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
	l := ReviewLoop{TaskID: "T-1", Repo: "cpave3/legato"}
	loop := &store.HandoffReview{TaskID: "T-1", Pass: 1}
	for _, answer := range []string{"", AnswerFixed, AnswerReplied} {
		open := store.HandoffReviewItem{ID: "k-470-go", Kind: ItemCheck, PR: 470, SourceID: "headA", Answer: answer, Version: 1}
		item, write, fresh := s.applyCheck(l, loop, 470, "headB", CheckResult{Name: "go", State: CheckPassing}, open, true)
		if !write || fresh || !item.Closed {
			t.Fatalf("answer %q: item %+v, write %v, fresh %v", answer, item, write, fresh)
		}
	}
	replied := store.HandoffReviewItem{ID: "k-470-go", Kind: ItemCheck, PR: 470, SourceID: "headA", Answer: AnswerReplied, Version: 1}
	item, _, fresh := s.applyCheck(l, loop, 470, "headB", CheckResult{Name: "go", State: CheckFailing, Conclusion: "failure"}, replied, true)
	if item.Closed || fresh || item.Answer != AnswerReplied {
		t.Fatalf("still failing: item %+v, fresh %v", item, fresh)
	}
}

// Of several workflow runs of one check on a head the newest run stands,
// and its newest attempt: an older run re-run green, whose check runs have
// the larger IDs, never hides a newer run's failure (#504).
func TestTheNewestWorkflowRunOfACheckStands(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "go", State: CheckFailing, Conclusion: "failure", SuiteID: 9, RunID: 60},
		{Name: "go", State: CheckPassing, Conclusion: "success", SuiteID: 8, RunID: 99},
		{Name: "web", State: CheckFailing, Conclusion: "failure", SuiteID: 9, RunID: 61},
		{Name: "web", State: CheckPassing, Conclusion: "success", SuiteID: 9, RunID: 62},
	}
	got := checkStates(countChecks(head, nil, false, neverOnBase))
	if got["go"] != CheckFailing || got["web"] != CheckPassing {
		t.Fatalf("counted %v", got)
	}
}

// A run skipped (as a workflow skips its jobs on a draft) or cancelled
// after a real result at the same head is no result: the failure stands,
// whether the check counts as required or not, and the pull request's
// verdict says so too (LEG-1038). A real re-run after it stands.
func TestASkippedOrCancelledRunIsNoResultOverARealOne(t *testing.T) {
	t.Parallel()
	failed := WatchCheck{Name: "go", State: CheckFailing, Conclusion: "FAILURE", SuiteID: 8, RunID: 60, Group: "ci/pull_request"}
	for name, tc := range map[string]struct {
		later []WatchCheck
		want  string
	}{
		"skipped on the draft":                {[]WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SKIPPED", SuiteID: 9, RunID: 70, Group: "ci/pull_request"}}, CheckFailing},
		"skipped, in REST's spelling":         {[]WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "skipped", SuiteID: 9, RunID: 70, Group: "ci/pull_request"}}, CheckFailing},
		"cancelled":                           {[]WatchCheck{{Name: "go", State: CheckFailing, Conclusion: "CANCELLED", SuiteID: 9, RunID: 70, Group: "ci/pull_request"}}, CheckFailing},
		"skipped, then cancelled":             {[]WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SKIPPED", SuiteID: 9, RunID: 70, Group: "ci/pull_request"}, {Name: "go", State: CheckFailing, Conclusion: "CANCELLED", SuiteID: 10, RunID: 80, Group: "ci/pull_request"}}, CheckFailing},
		"a real re-run that passes":           {[]WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SUCCESS", SuiteID: 8, RunID: 90, Group: "ci/pull_request"}}, CheckPassing},
		"a re-run after the skip that passes": {[]WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SKIPPED", SuiteID: 9, RunID: 70, Group: "ci/pull_request"}, {Name: "go", State: CheckPassing, Conclusion: "SUCCESS", SuiteID: 8, RunID: 90, Group: "ci/pull_request"}}, CheckPassing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			head := append([]WatchCheck{failed}, tc.later...)
			for _, explicit := range [][]string{nil, {"go"}} {
				if got := checkStates(countChecks(head, explicit, false, neverOnBase)); got["go"] != tc.want {
					t.Errorf("explicit %v: counted %v, want go %s", explicit, got, tc.want)
				}
			}
			status := newPRStatus("acme/widget", PRWatch{Number: 7, State: "open", HeadSHA: "h", Checks: head}, time.Time{})
			if got := status.Checks[0].State; got != tc.want {
				t.Errorf("the verdict's check is %s, want %s", got, tc.want)
			}
		})
	}
	// Skipped alone is a check that does not run: it passes, as before.
	only := []WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SKIPPED", SuiteID: 9, RunID: 70}}
	if got := checkStates(countChecks(only, nil, false, neverOnBase)); got["go"] != CheckPassing {
		t.Fatalf("a check only ever skipped counted %v", got)
	}
}

// A check run's conclusion says whether it ran: action_required (GitHub
// held the workflow, for a conflict or an approval) and stale did not, so
// they neither pass nor fail; skipped and neutral pass; everything else that
// completed failed (LEG-1113).
func TestACompletedCheckRunsStateFollowsWhetherItRan(t *testing.T) {
	t.Parallel()
	for conclusion, want := range map[string]string{
		"success": CheckPassing, "SUCCESS": CheckPassing, "neutral": CheckPassing, "skipped": CheckPassing, "SKIPPED": CheckPassing,
		"action_required": CheckNotRun, "ACTION_REQUIRED": CheckNotRun, "stale": CheckNotRun, "STALE": CheckNotRun,
		"failure": CheckFailing, "timed_out": CheckFailing, "TIMED_OUT": CheckFailing, "startup_failure": CheckFailing, "cancelled": CheckFailing,
	} {
		if got := completedCheckState(conclusion); got != want {
			t.Errorf("%s: %q, want %q", conclusion, got, want)
		}
	}
}

// A check that did not run is never failing: an explicit one waits to run,
// pending, and any other is left out, as a cancelled one is (LEG-1113).
func TestAChecksThatDidNotRunIsPendingWhenExplicitElseLeftOut(t *testing.T) {
	t.Parallel()
	head := []WatchCheck{
		{Name: "build", State: CheckNotRun, Conclusion: "action_required", RunID: 1, Required: true},
		{Name: "maintenance-mode", State: CheckNotRun, Conclusion: "action_required", RunID: 2},
		{Name: "lint", State: CheckNotRun, Conclusion: "stale", RunID: 3},
		{Name: "web", State: CheckPassing, Conclusion: "success", RunID: 4},
	}
	got := checkStates(countChecks(head, []string{"build"}, true, neverOnBase))
	want := map[string]string{"build": CheckPending, "web": CheckPassing}
	if len(got) != len(want) || got["build"] != want["build"] || got["web"] != want["web"] {
		t.Fatalf("counted %v, want %v", got, want)
	}
}

// A pass that kept an earlier approval across a push records that
// approval's ID on its pin, so the ready check counts, and its dismissal
// is seen, at the new head (LEG-1113).
func TestAKeptApprovalAtAMovedHeadIsTheCountedApproval(t *testing.T) {
	t.Parallel()
	reviews := []readyReview{{Pass: 2, Head: "bbb", Event: ReviewKept, ReviewID: 41}, {Pass: 1, Head: "aaa", Event: ReviewApprove, ReviewID: 41}}
	if got := countedApproval(reviews, "bbb"); got != 41 {
		t.Fatalf("counted %d; want the kept approval 41", got)
	}
	// Kept at an unmoved head: the APPROVE at that head below it counts.
	same := []readyReview{{Pass: 2, Head: "aaa", Event: ReviewKept}, {Pass: 1, Head: "aaa", Event: ReviewApprove, ReviewID: 40}}
	if got := countedApproval(same, "aaa"); got != 40 {
		t.Fatalf("counted %d; want 40", got)
	}
}
