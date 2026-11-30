package service

import (
	"slices"
	"strings"
	"testing"
)

// Every predicate over every thing that may be known of its target. A source
// past its budget answers nothing, but for what cannot change any more.
func TestEachPredicateAnswersFromItsTarget(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for _, tc := range []struct {
		predicate string
		target    WorkTargetFact
		want      string
	}{
		{WorkPredicateClosed, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateClosed, WorkTargetFact{State: WorkTargetOpen}, WorkUnmet},
		{WorkPredicateClosed, WorkTargetFact{State: WorkTargetClosed}, WorkMet},
		{WorkPredicateClosed, WorkTargetFact{State: WorkTargetOpen, Behind: true}, WorkUnknown},
		{WorkPredicateClosed, WorkTargetFact{State: WorkTargetClosed, Behind: true}, WorkUnknown},

		{WorkPredicateMerged, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateMerged, WorkTargetFact{State: WorkTargetOpen}, WorkUnmet},
		{WorkPredicateMerged, WorkTargetFact{State: PRMerged}, WorkMet},
		{WorkPredicateMerged, WorkTargetFact{State: PRClosed}, WorkUnmet},
		{WorkPredicateMerged, WorkTargetFact{State: WorkTargetOpen, Behind: true}, WorkUnknown},
		{WorkPredicateMerged, WorkTargetFact{State: PRMerged, Behind: true}, WorkMet},

		{WorkPredicateDecided, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateDecided, WorkTargetFact{State: WorkNeedsDecision}, WorkUnmet},
		{WorkPredicateDecided, WorkTargetFact{State: WorkInReview}, WorkMet},
		{WorkPredicateDecided, WorkTargetFact{State: WorkNeedsDecision, Behind: true}, WorkUnknown},
		{WorkPredicateDecided, WorkTargetFact{State: WorkInReview, Behind: true}, WorkUnknown},

		{WorkPredicateRunning, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateRunning, WorkTargetFact{State: WorkTargetOpen}, WorkUnmet},
		{WorkPredicateRunning, WorkTargetFact{State: WorkTargetOpen, Behind: true}, WorkUnknown},
		{WorkPredicateRunning, WorkTargetFact{State: PRMerged}, WorkUnknown},
		{WorkPredicateRunning, WorkTargetFact{State: PRMerged, Contains: &no}, WorkUnmet},
		{WorkPredicateRunning, WorkTargetFact{State: PRMerged, Contains: &yes}, WorkMet},

		{WorkPredicateReviewedBy, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateReviewedBy, WorkTargetFact{State: PRNeedsReview}, WorkUnmet},
		{WorkPredicateReviewedBy, WorkTargetFact{State: PRReady}, WorkMet},
		{WorkPredicateReviewedBy, WorkTargetFact{State: PRUnread}, WorkUnknown},
		{WorkPredicateReviewedBy, WorkTargetFact{State: PRNeedsReview, Behind: true}, WorkUnknown},

		{WorkPredicateWaits, WorkTargetFact{}, WorkUnknown},
		{WorkPredicateWaits, WorkTargetFact{State: WorkTargetOpen}, WorkUnmet},

		{"tea_break", WorkTargetFact{State: WorkTargetClosed}, WorkUnknown},
	} {
		c := WorkConditionFact{Predicate: tc.predicate, Known: tc.target}
		if got := c.answer(); got != tc.want {
			t.Errorf("%s of %+v is %s, want %s", tc.predicate, tc.target, got, tc.want)
		}
	}
}

func waitsFor(predicate, target string, state string) WorkConditionFact {
	return WorkConditionFact{Predicate: predicate, Target: target, Label: target, Source: WorkFromOperator, Reason: "why", Known: WorkTargetFact{State: state}}
}

func approvedBy(login string, pr WorkPRFact) WorkPRFact {
	pr.ApprovedBy = []string{login}
	return pr
}

// failingToo is a pull request with a check that fails on its base too.
func failingToo(pr WorkPRFact) WorkPRFact {
	pr.BaseBranch, pr.FailingOnBase = "main", []string{"e2e"}
	return pr
}

// An item that waits for something is blocked unless a thread of it can move
// without that, whoever says it waits; what lands after another never offers
// its merge.
func TestWhenAnItemIsBlocked(t *testing.T) {
	t.Parallel()
	unmet := waitsFor(WorkPredicateMerged, "acme/widget#1", WorkTargetOpen)
	unknown := waitsFor(WorkPredicateMerged, "acme/widget#1", "")
	lastKnown := unknown
	lastKnown.Last = WorkUnmet
	lastMet := unknown
	lastMet.Last = WorkUnknown
	on := func(number string) WorkConditionFact {
		c := unmet
		c.On, c.Source = "acme/widget#"+number, WorkFromStack
		return c
	}
	second := workPR(PRReady)
	second.Number, second.HeadBranch, second.BaseBranch = 8, "feat-8", "feat-7"
	first := workPR(PRReady)
	first.HeadBranch = "feat-7"
	failingTop := workPR(PRFailing)
	failingTop.Number, failingTop.BaseBranch = 8, "feat-7"
	theirs := waitsFor(WorkPredicateReviewedBy, "acme/widget#7", PRNeedsReview)
	theirs.On = "acme/widget#7"
	with := func(f WorkFacts, conditions ...WorkConditionFact) WorkFacts {
		f.Conditions = conditions
		return f
	}
	ready := WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}}
	stacked := WorkFacts{PRs: []WorkPRFact{first, second}}
	approved := workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)
	others := workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) { l.Owner = "other" })
	for _, tc := range []struct {
		name        string
		facts       WorkFacts
		state, rule string
	}{
		{"ready", with(ready, unmet), WorkBlocked, WorkRuleCondition},
		{"ready, unknown", with(ready, unknown), WorkReadyToMerge, WorkRuleLayersReady},
		{"ready, unknown, unmet when last known", with(ready, lastKnown), WorkBlocked, WorkRuleCondition},
		{"ready, unknown before too", with(ready, lastMet), WorkReadyToMerge, WorkRuleLayersReady},
		{"ready, met", with(ready, waitsFor(WorkPredicateMerged, "acme/widget#1", PRMerged)), WorkReadyToMerge, WorkRuleLayersReady},
		{"only a review", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}}, unmet), WorkBlocked, WorkRuleCondition},
		{"approved, its steward watching, failing", with(WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}, Loops: []WorkLoopFact{approved}}, unmet), WorkBlocked, WorkRuleCondition},
		{"approved, checks running", with(WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{approved}}, on("7")), WorkBlocked, WorkRuleCondition},
		{"in review", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseReviewing)}}, on("7")), WorkInReview, WorkRuleLoopOpen},
		{"waits for a reviewer", with(WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseWaitingForReviewer)}}, unmet), WorkInReview, WorkRuleLoopOpen},
		{"its author is away", with(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseWaitingForAuthor, func(l *WorkLoopFact) { l.AuthorAway = "gone" })}}, unmet), WorkInReview, WorkRuleLoopOpen},
		{"past the approved head", with(WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt("sha-0"))}}, unmet), WorkInReview, WorkRuleHeadMoved},
		{"in another card's stopped loop", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}, Loops: []WorkLoopFact{others}}, unmet), WorkBlocked, WorkRuleCondition},
		{"its own loop stopped", with(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck)}}, unmet), WorkNeedsDecision, WorkRuleStuckLoop},
		{"its agent works", with(WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, PRs: []WorkPRFact{workPR(PRReady)}}, unmet), WorkBuilding, WorkRuleAgentRunning},
		{"its agent works, approved", with(WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{approved}}, unmet), WorkBuilding, WorkRuleAgentRunning},
		{"its agent runs a job", with(WorkFacts{Agents: []WorkAgentFact{workAgent("background")}}, unmet), WorkBuilding, WorkRuleAgentRunning},
		{"its agent is idle", with(WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}}, unmet), WorkBlocked, WorkRuleCondition},
		{"a step under way", with(WorkFacts{Runs: []WorkRunFact{workRun(workStep("repo.ensure", "running"))}}, unmet), WorkBuilding, WorkRuleStepRunning},
		{"a loop of steps under way, its step waiting", with(WorkFacts{Runs: []WorkRunFact{workRun(workStep("", "running"), workStep("github.pr.review.wait", "waiting"))}}, unmet), WorkBlocked, WorkRuleCondition},
		{"a paused step", with(WorkFacts{Runs: []WorkRunFact{workRun(workStep("github.pr.ready", "paused"))}}, unmet), WorkBlocked, WorkRuleCondition},
		{"a gate", with(WorkFacts{Runs: []WorkRunFact{workRun(workStep("gate", "waiting"))}}, unmet), WorkNeedsDecision, WorkRuleGate},
		{"nothing live", with(WorkFacts{}, unmet), WorkParked, WorkRuleNothingLive},
		{"done", with(WorkFacts{PRs: []WorkPRFact{workPR(PRMerged)}}, unmet), WorkDone, WorkRulePRsEnded},

		{"the only pull request stacked on another's", with(ready, on("7")), WorkBlocked, WorkRuleCondition},
		{"stacked, a draft", with(WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}}, on("7")), WorkBuilding, WorkRuleOpenThread},
		{"stacked, failing", with(WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}}, on("7")), WorkBuilding, WorkRuleOpenThread},
		{"stacked, checks running", with(WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}}, on("7")), WorkBuilding, WorkRuleOpenThread},
		{"stacked, a review needed", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}}, on("7")), WorkNeedsReview, WorkRuleOnlyReviewLeft},
		{"stacked, a review given, another needed", with(WorkFacts{PRs: []WorkPRFact{approvedBy("zoe", workPR(PRNeedsReview))}}, on("7")), WorkBlocked, WorkRuleCondition},
		{"stacked, the review someone else's", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}}, on("7"), theirs), WorkBlocked, WorkRuleCondition},
		{"stacked, a review needed, approved by its loop", with(WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}, Loops: []WorkLoopFact{approved}}, on("7")), WorkBlocked, WorkRuleCondition},
		{"stacked, approved by its loop", with(WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{approved}}, on("7")), WorkBlocked, WorkRuleCondition},
		{"stacked, ready but for a check its base fails too", with(WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRReady))}}, on("7")), WorkBuilding, WorkRuleOpenThread},
		{"stacked, its author idle, a draft", with(WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, PRs: []WorkPRFact{workPR(PRDraft)}}, on("7")), WorkBuilding, WorkRuleAgentRunning},
		{"stacked, its author idle, ready", with(WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, PRs: []WorkPRFact{workPR(PRReady)}}, on("7")), WorkBlocked, WorkRuleCondition},
		{"the bottom of its stack on another's, the top failing", with(WorkFacts{PRs: []WorkPRFact{first, failingTop}}, on("7")), WorkBuilding, WorkRuleOpenThread},
		{"a draft that waits as a whole", with(WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}}, unmet), WorkBlocked, WorkRuleCondition},
		{"the bottom of its stack on another's", with(stacked, on("7")), WorkBlocked, WorkRuleCondition},
		{"the top of its stack on another's", with(stacked, on("8")), WorkReadyToMerge, WorkRuleLayersReady},

		{"a loop of conditions", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Conditions: []WorkConditionFact{unmet}, Cycle: "A waits for B"}, WorkNeedsDecision, WorkRuleCycle},
		{"away, with a condition of its main", WorkFacts{Away: &WorkAwayFact{Work: &WorkerWork{WorkState: WorkState{State: WorkBuilding, Rule: "x"}}}, Conditions: []WorkConditionFact{unmet}}, WorkBuilding, "worker:x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.facts.TaskID = "card"
			if got := Derive(tc.facts, workNow); got.State != tc.state || got.Rule != tc.rule {
				t.Errorf("%s by %s (%s), want %s by %s", got.State, got.Rule, got.Reason, tc.state, tc.rule)
			}
		})
	}
	if got := Derive(with(stacked, on("8")), workNow); strings.Contains(got.Reason, "#8") || !strings.Contains(got.Reason, "#7") {
		t.Errorf("the top of a stack that waits offers its merge: %q", got.Reason)
	}
	got := Derive(WorkFacts{PRs: ready.PRs, Conditions: []WorkConditionFact{waitsFor(WorkPredicateMerged, "#1 to merge", WorkTargetOpen), waitsFor(WorkPredicateClosed, "LEG-1 to close", WorkTargetOpen)}}, workNow)
	if want := "Waits for #1 to merge (why), and 1 more"; got.Reason != want || got.Lane != WorkLaneBlocked {
		t.Errorf("in %q because %q, want %q", got.Lane, got.Reason, want)
	}
}

// What an item waits for is listed whatever its state: not what is met, nor
// what an item that is done, or away, waited for.
func TestAnItemListsWhatItWaitsFor(t *testing.T) {
	t.Parallel()
	open := waitsFor(WorkPredicateMerged, "acme/widget#1", WorkTargetOpen)
	open.ID, open.DeclaredBy, open.OfTask, open.OfKey = 4, "op", "other", "LEG-1"
	held := waitsFor(WorkPredicateMerged, "acme/widget#2", "")
	held.Last = WorkUnmet
	unknown := waitsFor(WorkPredicateMerged, "acme/widget#3", "")
	conditions := []WorkConditionFact{open, held, unknown, waitsFor(WorkPredicateMerged, "acme/widget#4", PRMerged)}
	want := []WorkCondition{
		{ID: 4, Predicate: WorkPredicateMerged, Target: "acme/widget#1", Label: "acme/widget#1", Source: WorkFromOperator, DeclaredBy: "op", Reason: "why", Answer: WorkUnmet, Of: &WorkConditionOf{TaskID: "other", Key: "LEG-1"}},
		{Predicate: WorkPredicateMerged, Target: "acme/widget#2", Label: "acme/widget#2", Source: WorkFromOperator, Reason: "why", Answer: WorkUnmet, LastKnown: true},
		{Predicate: WorkPredicateMerged, Target: "acme/widget#3", Label: "acme/widget#3", Source: WorkFromOperator, Reason: "why", Answer: WorkUnknown},
	}
	got := Derive(WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Conditions: conditions}, workNow).Conditions
	if !slices.EqualFunc(got, want, sameCondition) {
		t.Errorf("waits for %+v, want %+v", got, want)
	}
	for name, f := range map[string]WorkFacts{
		"done":                 {PRs: []WorkPRFact{workPR(PRMerged)}, Conditions: conditions},
		"away on a worker":     {Away: &WorkAwayFact{Work: &WorkerWork{WorkState: WorkState{State: WorkBuilding}}}, Conditions: conditions},
		"away on an older one": {Away: &WorkAwayFact{View: AwayViewWorking}, Conditions: conditions},
	} {
		if got := Derive(f, workNow).Conditions; got == nil || len(got) != 0 {
			t.Errorf("%s: waits for %+v", name, got)
		}
	}
	worker := []WorkCondition{{Predicate: WorkPredicateClosed, Target: "LEG-9", Answer: WorkUnmet}}
	away := WorkFacts{Away: &WorkAwayFact{Work: &WorkerWork{WorkState: WorkState{State: WorkBlocked, Conditions: worker}}}, Conditions: conditions}
	if got := Derive(away, workNow); got.State != WorkBlocked || got.Lane != WorkLaneBlocked || !slices.EqualFunc(got.Conditions, worker, sameCondition) {
		t.Errorf("a worker's: %s in %q waits for %+v", got.State, got.Lane, got.Conditions)
	}
}

func sameCondition(a, b WorkCondition) bool {
	if (a.Of == nil) != (b.Of == nil) || (a.Of != nil && *a.Of != *b.Of) {
		return false
	}
	a.Of, b.Of = nil, nil
	return a == b
}
