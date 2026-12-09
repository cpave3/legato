package service

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// workNow is when the items of 30 November were drawn: 16:21 there (+11:00).
var workNow = time.Date(2026, 11, 30, 5, 21, 8, 0, time.UTC)

const workHead = "sha-1"

// The parts of an item the table's cases are made of. Each is the plainest
// of its kind; a case changes what it is about.
func workPR(verdict string) WorkPRFact {
	pr := WorkPRFact{Repo: "acme/widget", Number: 7, State: "open", Head: workHead, ReadAt: workNow, ChangedAt: workNow.Add(-time.Hour),
		Verdict: PRVerdict{State: verdict, Label: verdict}}
	switch verdict {
	case PRMerged, PRClosed:
		pr.State = verdict
	case PRReady, PRUnread:
	default:
		pr.Verdict.Reasons = []PRReason{{Kind: verdict, Text: verdict}}
	}
	return pr
}

func workLoop(phase string, change ...func(*WorkLoopFact)) WorkLoopFact {
	loop := WorkLoopFact{ID: "rl-1", Owner: "card", Repo: "Acme/Widget", Open: true, Phase: phase, Pass: 2, Layers: []WorkLayerFact{{Number: 7}}}
	for _, c := range change {
		c(&loop)
	}
	return loop
}

func approvedAt(head string) func(*WorkLoopFact) {
	return func(loop *WorkLoopFact) { loop.Approved, loop.Layers[0].CleanHead = true, head }
}

func closedAs(outcome string) func(*WorkLoopFact) {
	return func(loop *WorkLoopFact) { loop.Open, loop.Outcome = false, outcome }
}

func stewarded(loop *WorkLoopFact) { loop.Stewarding = true }

func held(loop *WorkLoopFact) { loop.Held = true }

func workRun(steps ...WorkStepFact) WorkRunFact {
	return WorkRunFact{ID: "wr-1", Title: "Ticket to merged pull request", Status: "running", Live: true, Steps: steps}
}

func workAgent(activity string) WorkAgentFact {
	return WorkAgentFact{ExecutionID: "ex-1", TaskID: "card", Slot: "main", Status: "running", Activity: activity}
}

func workStep(kind, status string) WorkStepFact {
	return WorkStepFact{Path: "step", Title: "The step", Type: kind, Status: status}
}

// Every row of the table: what makes it match, and what is next to it and
// does not.
func TestDeriveTable(t *testing.T) {
	t.Parallel()
	brief := WorkBriefFact{ID: "rb-1", State: BriefReady, Pending: 2, HoldsGate: true}
	withApprovals := func(kind string, n int) WorkPRFact {
		pr := workPR(kind)
		pr.RequiredApprovals = n
		return pr
	}
	stale := workPR(PRUnread)
	stale.Stale = true
	twoReasons := workPR(PRNeedsReview)
	twoReasons.Verdict.Reasons = append(twoReasons.Verdict.Reasons, PRReason{Kind: PRBehind})
	second := workPR(PRRunning)
	second.Number = 8
	forReview := workPR(PRNeedsReview)
	forReview.Number = 9
	ended := func(at time.Time) WorkPRFact {
		pr := workPR(PRMerged)
		pr.ChangedAt = at
		return pr
	}
	inDone := WorkCardFact{Column: "Done", Done: true, EnteredAt: workNow.Add(-time.Hour)}
	for _, tc := range []struct {
		name        string
		facts       WorkFacts
		state, rule string
	}{
		{"a card in Done with nothing", WorkFacts{Card: inDone}, WorkDone, WorkRuleDoneColumn},
		{"every pull request merged", WorkFacts{PRs: []WorkPRFact{ended(workNow)}}, WorkDone, WorkRulePRsEnded},
		{"closed, not merged", WorkFacts{PRs: []WorkPRFact{workPR(PRClosed)}}, WorkDone, WorkRulePRsEnded},
		{"merged with an agent running", WorkFacts{PRs: []WorkPRFact{ended(workNow)}, Agents: []WorkAgentFact{workAgent("idle")}}, WorkBuilding, WorkRuleAgentRunning},
		{"in Done with a pull request open", WorkFacts{Card: inDone, PRs: []WorkPRFact{workPR(PRRunning)}}, WorkBuilding, WorkRuleOpenThread},

		{"nothing at all", WorkFacts{}, WorkParked, WorkRuleNothingLive},
		{"an ended run", WorkFacts{Runs: []WorkRunFact{{ID: "wr-1", Status: "failed"}}}, WorkParked, WorkRuleNothingLive},
		{"an interrupted agent", WorkFacts{Agents: []WorkAgentFact{{Status: "interrupted"}}}, WorkParked, WorkRuleNothingLive},
		{"a plan with nothing live", WorkFacts{Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed"}}}, WorkNeedsDecision, WorkRulePlan},
		{"a swarm's plan with nothing live", WorkFacts{Plans: []WorkPlanFact{{ID: "swarm:card", Status: "proposed", Swarm: true}}}, WorkNeedsDecision, WorkRulePlan},
		{"a decided plan with nothing live", WorkFacts{Plans: []WorkPlanFact{{ID: "p-1", Status: "approved"}}}, WorkParked, WorkRuleNothingLive},
		{"an approval with nothing live, merged", WorkFacts{PRs: []WorkPRFact{ended(workNow)}, Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskApproval, Source: ApprovalSourceCredential}}}, WorkNeedsDecision, WorkRuleApproval},
		{"an action with nothing live", WorkFacts{Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskOperatorItem, Source: "action"}}}, WorkNeedsDecision, WorkRuleQuestion},
		{"a note with nothing live", WorkFacts{Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskOperatorItem, Source: "done"}}}, WorkParked, WorkRuleNothingLive},
		{"a gated brief with nothing live", WorkFacts{Briefs: []WorkBriefFact{brief}}, WorkNeedsDecision, WorkRuleBrief},
		{"a brief that holds no gate with nothing live", WorkFacts{Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefReady, Pending: 2}}}, WorkParked, WorkRuleNothingLive},
		{"a plan of a card in Done", WorkFacts{Card: inDone, Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed"}}}, WorkNeedsDecision, WorkRulePlan},
		{"a plan from before the operator parked it", WorkFacts{Park: &WorkParkFact{Reason: "later", At: workNow}, Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed", UpdatedAt: workNow.Add(-time.Hour)}}}, WorkParked, WorkRuleParked},
		{"a plan since the operator parked it", WorkFacts{Park: &WorkParkFact{Reason: "later", At: workNow.Add(-time.Hour)}, Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed", UpdatedAt: workNow}}}, WorkNeedsDecision, WorkRulePlan},

		{"an operator item's question", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskOperatorItem, Source: "question"}}}, WorkNeedsDecision, WorkRuleQuestion},
		{"a done note", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskOperatorItem, Source: "done"}}}, WorkBuilding, WorkRuleAgentRunning},
		{"an agent's question", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskApproval, Source: ApprovalSourceAgentQuestion}}}, WorkNeedsDecision, WorkRuleQuestion},
		{"a permission", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Asks: []WorkAskFact{{ID: "a-1", Kind: WorkAskApproval, Source: ApprovalSourceCredential}}}, WorkNeedsDecision, WorkRuleApproval},
		{"a terminal that asks", WorkFacts{Agents: []WorkAgentFact{workAgent("waiting")}}, WorkNeedsDecision, WorkRuleAgentAsks},
		{"a plan", WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed"}}}, WorkNeedsDecision, WorkRulePlan},
		{"an approved plan", WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, Plans: []WorkPlanFact{{ID: "p-1", Status: "approved"}}}, WorkBuilding, WorkRuleAgentRunning},
		{"a gate", WorkFacts{Runs: []WorkRunFact{workRun(workStep("gate", "waiting"))}}, WorkNeedsDecision, WorkRuleGate},
		{"a manual step", WorkFacts{Runs: []WorkRunFact{workRun(workStep("task.note", "waiting_manual"))}}, WorkNeedsDecision, WorkRuleManualStep},
		{"a manual step that waits for its agent", WorkFacts{Runs: []WorkRunFact{workRun(WorkStepFact{Path: "step", Status: "waiting_manual", WaitsForAgent: true})}}, WorkBuilding, WorkRuleStepRunning},
		{"a brief that holds its gate", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Briefs: []WorkBriefFact{brief}}, WorkNeedsDecision, WorkRuleBrief},
		{"a brief that holds no gate", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefReady, Pending: 2}}}, WorkNeedsDecision, WorkRuleBrief},
		{"a brief with nothing left", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}, Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefReady}}}, WorkLanding, WorkRuleApproved},
		{"a brief being written", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}, Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefBriefing, Pending: 2}}}, WorkLanding, WorkRuleApproved},
		{"a brief taken out of the queue", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}, Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefReady, Pending: 2, Dismissed: true}}}, WorkLanding, WorkRuleApproved},
		{"a brief taken out that still holds its gate", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Briefs: []WorkBriefFact{{ID: "rb-1", State: BriefReady, Pending: 2, Dismissed: true, HoldsGate: true}}}, WorkNeedsDecision, WorkRuleBrief},
		{"a stuck loop", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck)}}, WorkNeedsDecision, WorkRuleStuckLoop},
		{"another card's stuck loop", WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) { l.Owner = "other" })}}, WorkInReview, WorkRuleLoopOpen},

		{"ready with no loop", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}}, WorkReadyToMerge, WorkRuleLayersReady},
		{"ready and approved", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}}, WorkReadyToMerge, WorkRuleLayersReady},
		{"ready, its loop closed approved", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), closedAs(ReviewOutcomeApproved))}}, WorkReadyToMerge, WorkRuleLayersReady},
		{"ready, its loop cancelled", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseEnded, closedAs(ReviewOutcomeCancelled))}}, WorkReadyToMerge, WorkRuleLayersReady},
		{"ready on GitHub, in review", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseReviewing)}}, WorkInReview, WorkRuleLoopOpen},
		{"ready past the approved head", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt("sha-0"))}}, WorkInReview, WorkRuleHeadMoved},
		{"ready past the head a closed loop approved", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt("sha-0"), closedAs(ReviewOutcomeApproved))}}, WorkBuilding, WorkRuleOpenThread},
		{"pushed to since it was ready", WorkFacts{PRs: []WorkPRFact{stale}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}}, WorkInReview, WorkRuleHeadMoved},
		{"ready but for a check its base fails too", WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRReady))}}, WorkNeedsDecision, WorkRuleMergeDespite},
		{"one of two ready but for a check its base fails too", WorkFacts{PRs: []WorkPRFact{workPR(PRReady), failingToo(workPR(PRReady))}}, WorkNeedsDecision, WorkRuleMergeDespite},
		{"ready but for a check, approved, its steward watching", WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRReady))}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}}, WorkNeedsDecision, WorkRuleMergeDespite},
		{"ready but for a check, in review", WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRReady))}, Loops: []WorkLoopFact{workLoop(ReviewPhaseReviewing)}}, WorkInReview, WorkRuleLoopOpen},
		{"ready but for a check, its agent idle", WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRReady))}, Agents: []WorkAgentFact{workAgent("idle")}}, WorkNeedsDecision, WorkRuleMergeDespite},
		{"a review and a check its base fails too", WorkFacts{PRs: []WorkPRFact{failingToo(workPR(PRNeedsReview))}}, WorkNeedsReview, WorkRuleOnlyReviewLeft},
		{"one of two ready", WorkFacts{PRs: []WorkPRFact{workPR(PRReady), second}}, WorkBuilding, WorkRuleOpenThread},

		{"only a review", WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}}, WorkNeedsReview, WorkRuleOnlyReviewLeft},
		{"one ready, one for review", WorkFacts{PRs: []WorkPRFact{workPR(PRReady), forReview}}, WorkNeedsReview, WorkRuleOnlyReviewLeft},
		{"blocked by protection", WorkFacts{PRs: []WorkPRFact{withApprovals(PRBlocked, 0)}}, WorkBuilding, WorkRuleOpenThread},
		{"blocked by protection that asks for approvals too", WorkFacts{PRs: []WorkPRFact{withApprovals(PRBlocked, 1)}}, WorkBuilding, WorkRuleOpenThread},
		{"a review and behind", WorkFacts{PRs: []WorkPRFact{twoReasons}}, WorkBuilding, WorkRuleOpenThread},
		{"a review, in review by its loop", WorkFacts{PRs: []WorkPRFact{workPR(PRNeedsReview)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseReviewing)}}, WorkInReview, WorkRuleLoopOpen},

		{"a pass under way", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseReviewing)}}, WorkInReview, WorkRuleLoopOpen},
		{"a pass that waits for a reviewer", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseWaitingForReviewer)}}, WorkInReview, WorkRuleLoopOpen},
		{"findings with the author", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Loops: []WorkLoopFact{workLoop(ReviewPhaseWaitingForAuthor)}}, WorkInReview, WorkRuleLoopOpen},
		{"clean, not confirmed", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean)}}, WorkInReview, WorkRuleLoopOpen},
		{"a handoff still being written", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Handoff: &WorkHandFact{State: "in_progress"}, Loops: []WorkLoopFact{workLoop(ReviewPhaseAuthor, func(l *WorkLoopFact) { l.HandoffID, l.Pass = "h", 0 })}}, WorkBuilding, WorkRuleAgentRunning},

		{"approved with checks running", WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}}, WorkLanding, WorkRuleApproved},
		{"closed approved with checks running", WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), closedAs(ReviewOutcomeApproved))}}, WorkLanding, WorkRuleApproved},
		{"approved, the steward watching", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}}, WorkLanding, WorkRuleApproved},
		{"approved, another card's steward watching", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded, func(l *WorkLoopFact) { l.Owner = "other" })}}, WorkLanding, WorkRuleApproved},
		{"approved, the steward watching a check that fails", WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}}, WorkBuilding, WorkRuleApprovedFailing},
		{"approved, another card's steward watching a check that fails", WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded, func(l *WorkLoopFact) { l.Owner = "other" })}}, WorkBuilding, WorkRuleApprovedFailing},
		{"approved, the steward held", WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded, held)}}, WorkBuilding, WorkRuleOpenThread},
		{"approved, held, with checks running", WorkFacts{PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded, held)}}, WorkBuilding, WorkRuleOpenThread},
		{"approved, being marked ready", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Runs: []WorkRunFact{workRun(workStep("github.pr.ready", "running"))}}, WorkLanding, WorkRuleApproved},
		{"approved, marking it ready is paused", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Runs: []WorkRunFact{workRun(workStep("github.pr.ready", "paused"))}}, WorkLanding, WorkRuleApproved},
		{"approved, another step running", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Runs: []WorkRunFact{workRun(workStep("repo.ensure", "running"))}}, WorkBuilding, WorkRuleStepRunning},
		{"approved, closed, still a draft", WorkFacts{PRs: []WorkPRFact{workPR(PRDraft)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), closedAs(ReviewOutcomeApproved))}}, WorkBuilding, WorkRuleOpenThread},
		{"approved, closed, failing, nobody on it", WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), closedAs(ReviewOutcomeApproved))}}, WorkBuilding, WorkRuleOpenThread},
		{"approved, nothing going on", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}}, WorkBuilding, WorkRuleOpenThread},

		{"an agent at work", WorkFacts{Agents: []WorkAgentFact{workAgent("working")}}, WorkBuilding, WorkRuleAgentRunning},
		{"a step under way", WorkFacts{Runs: []WorkRunFact{workRun(workStep("repo.ensure", "running"))}}, WorkBuilding, WorkRuleStepRunning},
		{"a paused step", WorkFacts{Runs: []WorkRunFact{workRun(workStep("repo.ensure", "paused"))}}, WorkBuilding, WorkRuleStepRunning},
		{"failing with nobody on it", WorkFacts{PRs: []WorkPRFact{workPR(PRFailing)}}, WorkBuilding, WorkRuleOpenThread},
		{"never read", WorkFacts{PRs: []WorkPRFact{workPR(PRUnread)}}, WorkBuilding, WorkRuleOpenThread},
		{"handed to this worker", WorkFacts{Handoff: &WorkHandFact{State: "pending"}}, WorkBuilding, WorkRuleOpenThread},

		{"away, its worker of a state this Legato does not know", WorkFacts{Away: &WorkAwayFact{Worker: "box", View: AwayViewWorking, Work: &WorkerWork{WorkState: WorkState{State: "shipping", Rule: "x"}}}}, WorkBuilding, WorkRuleAway},
		{"away, its worker's word", WorkFacts{Away: &WorkAwayFact{HandoffID: "h-1", Work: &WorkerWork{WorkState: WorkState{State: WorkReadyToMerge, Rule: WorkRuleLayersReady}}}, Plans: []WorkPlanFact{{ID: "p-1", Status: "proposed"}}}, WorkReadyToMerge, WorkRuleOfWorker + WorkRuleLayersReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.facts.TaskID = "card"
			got := Derive(tc.facts, workNow)
			if got.State != tc.state || got.Rule != tc.rule {
				t.Fatalf("%s by %s (%s), want %s by %s", got.State, got.Rule, got.Reason, tc.state, tc.rule)
			}
			if got.Reason == "" && tc.facts.Away == nil {
				t.Error("no reason")
			}
			if len(got.Conditions) != 0 || (got.Decision != nil) != (got.Lane == WorkLaneNeedsYou) {
				t.Errorf("conditions %v, decision %v in %s", got.Conditions, got.Decision, got.Lane)
			}
		})
	}
}

// A check that fails holds the merge, required or not, and whether or not the
// base fails it too; so does one that runs. The verdict every surface shares
// says as it did.
func TestACheckThatFailsOrRunsHoldsTheMerge(t *testing.T) {
	t.Parallel()
	check := func(name, state string) PRCheck { return PRCheck{Name: name, State: state} }
	for _, tc := range []struct {
		name           string
		checks         []PRCheck
		change         func(*PRStatus)
		verdict, state string
		reason         string
	}{
		{"all pass", []PRCheck{check("go", CheckPassing)}, nil, PRReady, WorkReadyToMerge, "#7 is ready to merge"},
		{"one was cancelled", []PRCheck{check("docs", CheckCancelled)}, nil, PRReady, WorkReadyToMerge, "#7 is ready to merge"},
		{"one fails on the base too", []PRCheck{check("e2e", CheckFailingOnBase), check("go", CheckPassing)}, nil, PRReady, WorkNeedsDecision, "#7 is mergeable, but e2e failing (also failing on main)"},
		{"two do, on a base that is not known", []PRCheck{check("e2e", CheckFailingOnBase), check("lint", CheckFailingOnBase)}, func(s *PRStatus) { s.BaseBranch = "" }, PRReady, WorkNeedsDecision, "#7 is mergeable, but e2e, lint failing (also failing on its base)"},
		{"one that is not required fails", []PRCheck{check("e2e", CheckFailing)}, nil, PRFailing, WorkNeedsDecision, "#7 is mergeable, but e2e failing"},
		{"one fails, another on the base too", []PRCheck{check("e2e", CheckFailing), check("lint", CheckFailingOnBase)}, nil, PRFailing, WorkNeedsDecision, "#7 is mergeable, but e2e failing, lint failing (also failing on main)"},
		{"one that is required fails", []PRCheck{{Name: "go", State: CheckFailing, Required: true}}, func(s *PRStatus) { s.MergeState = "BLOCKED" }, PRFailing, WorkBuilding, "#7 is open: CI failing: go"},
		{"one that is not required runs", []PRCheck{check("e2e", CheckPending)}, nil, PRRunning, WorkBuilding, "#7 is open: Checks running (e2e)"},
		{"a review is left, and one fails on the base too", []PRCheck{check("e2e", CheckFailingOnBase)}, func(s *PRStatus) { s.ReviewDecision, s.MergeState = "REVIEW_REQUIRED", "BLOCKED" }, PRNeedsReview, WorkNeedsReview, "#7 waits for a required review · #7: e2e failing (also failing on main)"},
		{"the review is left, and one runs", []PRCheck{check("e2e", CheckPending)}, func(s *PRStatus) { s.ReviewDecision, s.MergeState = "REVIEW_REQUIRED", "BLOCKED" }, PRRunning, WorkBuilding, "#7 is open: Checks running (e2e)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newEngineFixture(t)
			f.task("card")
			change := func(s *PRStatus) {
				s.Checks = tc.checks
				if tc.change != nil {
					tc.change(s)
				}
			}
			f.opened("card", 7, "feat-7", "main", change)
			f.sweepAll()
			if item := f.wantState("card", tc.state); item.Reason != tc.reason {
				t.Errorf("because %q, want %q", item.Reason, tc.reason)
			}
			status := prStatuses(context.Background(), f.db, "acme/widget", []int{7})[7]
			if got := status.Verdict().State; got != tc.verdict {
				t.Errorf("its verdict is %s, want %s", got, tc.verdict)
			}
		})
	}
	// What else goes on is said first, while someone is on it.
	at, own := failingToo(workPR(PRReady)), workPR(PRFailing)
	own.MergeState, own.Failing = "UNSTABLE", []string{"e2e"}
	for want, f := range map[string]WorkFacts{
		"The agent is working · #7 is mergeable, but e2e failing (also failing on main)": {PRs: []WorkPRFact{at}, Agents: []WorkAgentFact{workAgent("working")}},
		"Approved · #7 is mergeable, but e2e failing":                                    {PRs: []WorkPRFact{own}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}},
	} {
		f.TaskID = "card"
		if got := Derive(f, workNow); got.Reason != want {
			t.Errorf("because %q, want %q", got.Reason, want)
		}
	}
}

// What a worker that sends no state says of a card, as the board words it,
// is a state: the worker's word is in the reason.
func TestAnOlderWorkersWordIsAState(t *testing.T) {
	t.Parallel()
	for view, want := range map[string]string{
		AwayViewNeedsYou: WorkNeedsDecision, AwayViewInReview: WorkInReview,
		AwayViewStarting: WorkBuilding, AwayViewWorking: WorkBuilding, AwayViewIdle: WorkBuilding, AwayViewEnded: WorkBuilding,
		AwayViewInterrupted: WorkBuilding, AwayViewComingBack: WorkBuilding,
		AwayViewUnreachable: WorkBuilding, AwayViewNotAccepted: WorkBuilding,
	} {
		got := Derive(WorkFacts{TaskID: "card", Card: WorkCardFact{EnteredAt: workNow.Add(-time.Hour)}, Away: &WorkAwayFact{HandoffID: "h-1", Worker: "box", View: view}}, workNow)
		if reason := "Away on box: " + words(view); got.State != want || got.Lane != workLanes[want] || got.Rule != WorkRuleAway || got.Reason != reason {
			t.Errorf("%s: %s in %q by %s (%s), want %s by away (%s)", view, got.State, got.Lane, got.Rule, got.Reason, want, reason)
		}
	}
	// What the worker is done with, failed or lost is the operator's to bring
	// home.
	for view, verb := range map[string]string{AwayViewDone: "Bring home", AwayViewFailed: "Bring home", AwayViewLost: "Take back"} {
		got := Derive(WorkFacts{TaskID: "card", Away: &WorkAwayFact{HandoffID: "h-1", Worker: "box", View: view, Ended: view}}, workNow)
		if reason := "Away on box: " + words(view); got.State != WorkNeedsDecision || got.Rule != WorkRuleBringHome || got.Reason != reason || got.Decision.Verb != verb {
			t.Errorf("%s: %s by %s (%s), %+v", view, got.State, got.Rule, got.Reason, got.Decision)
		}
	}
	if got := Derive(WorkFacts{Away: &WorkAwayFact{State: "sending"}}, workNow); got.State != WorkBuilding || got.Reason != "Away on a worker: sending" {
		t.Errorf("not sent yet: %s (%s)", got.State, got.Reason)
	}
}

// A worker's word for a state is taken, its lane is not: that is the state's
// own, and done leaves Done when this Legato's day of its last progress ends.
func TestAWorkersStateIsInItsOwnLane(t *testing.T) {
	t.Parallel()
	brisbane := time.FixedZone("AEST", 10*60*60)
	ended := time.Date(2026, 11, 30, 13, 59, 0, 0, time.UTC) // 23:59 there
	for _, tc := range []struct {
		name, state, sent string
		progress, now     time.Time
		lane              string
	}{
		{"parked, sent as needs you", WorkParked, WorkLaneNeedsYou, ended, workNow, ""},
		{"building, sent with none", WorkBuilding, "", ended, workNow, WorkLaneMoving},
		{"done, on its day", WorkDone, "", ended, time.Date(2026, 11, 30, 23, 59, 59, 0, brisbane), WorkLaneDone},
		{"done, the day after", WorkDone, WorkLaneDone, ended, time.Date(2026, 12, 1, 0, 0, 0, 0, brisbane), ""},
		{"done, by a clock a little ahead", WorkDone, "", ended, ended.Add(-time.Minute), WorkLaneDone},
		{"done, in a year", WorkDone, WorkLaneDone, ended.AddDate(1, 0, 0), ended, ""},
		{"done, with no progress known", WorkDone, WorkLaneDone, time.Time{}, workNow, ""},
	} {
		got := Derive(WorkFacts{TaskID: "card", Away: &WorkAwayFact{Work: &WorkerWork{WorkState: WorkState{State: tc.state, Lane: tc.sent, Rule: "r", LastProgressAt: tc.progress}}}}, tc.now)
		if got.State != tc.state || got.Lane != tc.lane {
			t.Errorf("%s: %s in %q, want %q", tc.name, got.State, got.Lane, tc.lane)
		}
	}
}

func TestEachStateHasItsLane(t *testing.T) {
	t.Parallel()
	for state, lane := range map[string]string{
		WorkNeedsDecision: WorkLaneNeedsYou, WorkReadyToMerge: WorkLaneNeedsYou, WorkNeedsReview: WorkLaneNeedsYou,
		WorkInReview: WorkLaneMoving, WorkLanding: WorkLaneMoving, WorkBuilding: WorkLaneMoving, WorkDone: WorkLaneDone,
		WorkParked: "", WorkBlocked: WorkLaneBlocked, WorkStalledNudge: WorkLaneStalled, WorkStalledHealing: WorkLaneStalled,
	} {
		if got := inWorkState(state, "", "").Lane; got != lane {
			t.Errorf("%s is in %q, want %q", state, got, lane)
		}
	}
}

// Done leaves its lane at the midnight of the place the engine runs in.
func TestDoneLeavesItsLaneAtLocalMidnight(t *testing.T) {
	t.Parallel()
	brisbane := time.FixedZone("AEST", 10*60*60)
	merged := workPR(PRMerged)
	merged.ChangedAt = time.Date(2026, 11, 30, 13, 59, 0, 0, time.UTC) // 23:59 there
	facts := WorkFacts{TaskID: "card", PRs: []WorkPRFact{merged}}
	for _, tc := range []struct {
		now  time.Time
		lane string
	}{
		{time.Date(2026, 11, 30, 23, 59, 59, 0, brisbane), WorkLaneDone},
		{time.Date(2026, 12, 1, 0, 0, 0, 0, brisbane), ""},
		{time.Date(2026, 12, 1, 0, 0, 0, 0, brisbane).UTC(), WorkLaneDone}, // still the 30th in UTC
	} {
		if got := Derive(facts, tc.now); got.State != WorkDone || got.Lane != tc.lane {
			t.Errorf("at %s: %s in %q, want done in %q", tc.now, got.State, got.Lane, tc.lane)
		}
	}
}

func TestDeriveGivesThePassAndTheLastProgress(t *testing.T) {
	t.Parallel()
	passed := workNow.Add(-7 * time.Minute)
	loop := workLoop(ReviewPhaseWaitingForReviewer)
	loop.Passes = []WorkPassFact{{Pass: 2, StartedAt: passed.Add(-time.Hour), EndedAt: passed}}
	got := Derive(WorkFacts{TaskID: "card", Card: WorkCardFact{EnteredAt: workNow.Add(-48 * time.Hour)}, Loops: []WorkLoopFact{loop}}, workNow)
	if got.Pass != 3 || !got.LastProgressAt.Equal(passed) {
		t.Fatalf("pass %d, last progress %s; want pass 3 (the one to come) and %s", got.Pass, got.LastProgressAt, passed)
	}
}

// A source past its budget marks the item, and changes no state by itself.
func TestASourcePastItsBudgetMarksTheItemAndKeepsItsState(t *testing.T) {
	t.Parallel()
	facts := func(age time.Duration) WorkFacts {
		pr, newer := workPR(PRReady), workPR(PRReady)
		pr.ReadAt = workNow.Add(-age)
		return WorkFacts{TaskID: "card", ReadAt: workNow, PRs: []WorkPRFact{newer, pr}, Ticket: &WorkTicketFact{ReadAt: workNow.Add(-age)}}
	}
	for _, tc := range []struct {
		age    time.Duration
		behind []string
	}{
		{10 * time.Minute, []string{}},
		{10*time.Minute + time.Second, []string{WorkSourceGitHub}},
		{15*time.Minute + time.Second, []string{WorkSourceGitHub, WorkSourceTickets}},
	} {
		f := facts(tc.age)
		if got := behindSources(f.Sources(workNow, WorkBudgets{})); !slices.Equal(got, tc.behind) {
			t.Errorf("%s old: behind %v, want %v", tc.age, got, tc.behind)
		}
		if got := Derive(f, workNow); got.State != WorkReadyToMerge {
			t.Errorf("%s old: %s, want ready_to_merge still", tc.age, got.State)
		}
	}
	never := WorkFacts{ReadAt: workNow, PRs: []WorkPRFact{{State: "open"}}, Away: &WorkAwayFact{WorkerID: "w", ReadAt: workNow.Add(-61 * time.Second)}}
	if got := behindSources(never.Sources(workNow, WorkBudgets{})); !slices.Equal(got, []string{WorkSourceGitHub, WorkSourceWorker}) {
		t.Errorf("a pull request never read and a worker silent for 61 s: behind %v", got)
	}
}

// Derive reads no store and no clock: its files import only the plain
// packages below, name no function of time that reads the clock, and call no
// function of this package that is declared elsewhere.
func TestDeriveReadsNoStoreAndNoClock(t *testing.T) {
	t.Parallel()
	callable := []string{"append", "float64", "int", "len", "make", "max", "min", "T"}
	files := map[string]*ast.File{}
	for _, name := range []string{"work_state.go", "work_stall.go", "work_predicates.go", "work_decision.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = file
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				callable = append(callable, fn.Name.Name)
			}
		}
	}
	local := map[string]bool{"row": true, "name": true, "answer": true, "of": true}
	for name, file := range files {
		for _, imported := range file.Imports {
			if path, _ := strconv.Unquote(imported.Path.Value); !slices.Contains([]string{"fmt", "slices", "strings", "time"}, path) {
				t.Errorf("%s imports %s", name, path)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "time" && slices.Contains([]string{"Now", "Since", "Until", "After", "Tick", "Local"}, n.Sel.Name) {
					t.Errorf("%s names time.%s", name, n.Sel.Name)
				}
			case *ast.CallExpr:
				if fn, ok := n.Fun.(*ast.Ident); ok && !local[fn.Name] && !slices.Contains(callable, fn.Name) {
					t.Errorf("%s calls %s, which is not declared in it", name, fn.Name)
				}
			}
			return true
		})
	}
}

// The activity and status words Derive matches are the store's.
func TestDeriveKnowsTheWordsOfItsFacts(t *testing.T) {
	t.Parallel()
	agent := workAgent("waiting")
	if got := Glance(GlanceInput{Status: agent.Status, Activity: agent.Activity}); got != GlanceNeedsYou {
		t.Errorf("an agent that waits has the glance %s", got)
	}
	if WorkflowStepPaused != "paused" || WorkflowStepWaiting != "waiting" || (&gateExecutor{}).Type() != "gate" {
		t.Error("a step's status or type has another name")
	}
}

// The items of 2026-11-30, as the design drew them, kept as their facts.
// The state is what this slice can say of each; then is what a later ticket
// changes it to, with the facts that ticket adds.
func TestTheItemsOf30November(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, state, rule, then string }{
		{"LEG-731", WorkReadyToMerge, WorkRuleLayersReady, ""},
		{"PROP-629", WorkNeedsDecision, WorkRuleStuckLoop, ""},
		{"AG-11041", WorkNeedsReview, WorkRuleOnlyReviewLeft, ""},
		{"LEG-730", WorkBlocked, WorkRuleCondition, ""},
		{"CE-8", WorkBlocked, WorkRuleCondition, ""},
		{"PROP-608", WorkBlocked, WorkRuleCondition, ""},
		{"CE-7", WorkStalledHealing, WorkRuleStepPaused, ""},
		{"ST-5", WorkStalledNudge, WorkRuleChecksFailing, ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join("testdata", "work_items", tc.key+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var facts WorkFacts
			if err := json.Unmarshal(raw, &facts); err != nil {
				t.Fatal(err)
			}
			if got := Derive(facts, workNow); got.State != tc.state || got.Rule != tc.rule {
				t.Errorf("%s by %s (%s), want %s by %s", got.State, got.Rule, got.Reason, tc.state, tc.rule)
			}
			wantPlausible(t, &facts)
			if tc.key == "CE-7" { // try 2 of 3 at 16:22
				if h := Derive(facts, workNow).Stall.Healing; h == nil || h.Try != 2 || h.Of != 3 || !h.NextAt.Equal(time.Date(2026, 11, 30, 5, 22, 0, 0, time.UTC)) {
					t.Errorf("healing %+v", h)
				}
			}
			if behind := behindSources(facts.Sources(workNow, WorkBudgets{})); len(behind) != 0 {
				t.Errorf("behind %v, want every source in budget", behind)
			}
		})
	}
}

// wantPlausible says facts are of things in the order they happen: none after
// now, a run before its steps and the passes of its loop, and an open loop of
// a run or a handoff.
func wantPlausible(t *testing.T, f *WorkFacts) {
	t.Helper()
	created := map[string]time.Time{}
	inOrder := func(what string, times ...time.Time) {
		t.Helper()
		times = append(times, workNow)
		for i := range times[1:] {
			if times[i].IsZero() || times[i].After(times[i+1]) {
				t.Errorf("%s: %s, then %s", what, times[i], times[i+1])
			}
		}
	}
	for _, run := range f.Runs {
		created[run.ID] = run.CreatedAt
		if definition := map[string]string{"review-loop": "Review loop", "ticket-to-merged-pr": "Ticket to merged pull request"}[run.Workflow]; definition != run.Title {
			t.Errorf("run %s of %s is titled %q", run.ID, run.Workflow, run.Title)
		}
		for _, step := range run.Steps {
			inOrder("run "+run.ID+" step "+step.Path, run.CreatedAt, step.StartedAt, run.ProgressAt)
		}
		if run.ParentRunID != "" {
			inOrder("run "+run.ID, created[run.ParentRunID], run.CreatedAt)
		}
	}
	for _, loop := range f.Loops {
		if loop.Open && loop.Owner == f.TaskID && loop.HandoffID == "" && created[loop.RunID].IsZero() {
			t.Errorf("loop %s is of no run", loop.ID)
		}
		last := loop.CreatedAt
		if loop.Owner != f.TaskID {
			created[loop.RunID] = loop.CreatedAt // of another item's run
		}
		for _, pass := range loop.Passes {
			inOrder(fmt.Sprintf("loop %s pass %d", loop.ID, pass.Pass), created[loop.RunID], last, pass.StartedAt, pass.EndedAt)
			last = pass.EndedAt
		}
		if len(loop.Passes) != loop.Pass || (loop.Approved && loop.ConfirmedAt.Before(last)) {
			t.Errorf("loop %s is at pass %d of %d, confirmed at %s", loop.ID, loop.Pass, len(loop.Passes), loop.ConfirmedAt)
		}
	}
	for _, agent := range f.Agents {
		inOrder("agent "+agent.ExecutionID, agent.StartedAt)
	}
}

// An approved pull request that branch protection still blocks does not wait
// for a review; one the required review blocks does.
func TestAProtectionBlockIsNoReviewBeforeItsVerdictSaysSo(t *testing.T) {
	t.Parallel()
	read := func(decision string) WorkFacts {
		status := PRStatus{Repo: "acme/widget", Number: 7, State: "open", Head: workHead, Mergeable: "MERGEABLE", MergeState: "BLOCKED",
			RequiredApprovals: 1, ReviewDecision: decision, ReadAt: workNow}
		pr := workPR(PRReady)
		pr.RequiredApprovals, pr.Verdict = status.RequiredApprovals, status.Verdict()
		return WorkFacts{PRs: []WorkPRFact{pr}}
	}
	if got := Derive(read("APPROVED"), workNow); got.State == WorkNeedsReview {
		t.Errorf("approved and blocked: %+v", got)
	}
	for _, decision := range []string{"REVIEW_REQUIRED", ""} {
		if got := Derive(read(decision), workNow); got.State != WorkNeedsReview {
			t.Errorf("decision %q: %+v", decision, got)
		}
	}
}

// factsOf are the facts of a fixture.
func factsOf(t *testing.T, key string) WorkFacts {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "work_items", key+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var facts WorkFacts
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	return facts
}

// An ask does not go because nothing runs: an agent that proposed a plan and
// ended, a plan of a card in Done, and a question left by an ended agent are
// the operator's until answered.
func TestAnAskOfWhatIsAtRest(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]struct{ decision, rule, rest string }{
		"plan-parked":    {"plan:pl-parked@1", WorkRulePlan, WorkParked},
		"plan-done":      {"plan:pl-done@1", WorkRulePlan, WorkDone},
		"question-ended": {"question:op-ended", WorkRuleQuestion, WorkParked},
	} {
		facts := factsOf(t, key)
		got := Derive(facts, workNow)
		if got.State != WorkNeedsDecision || got.Rule != want.rule || got.Lane != WorkLaneNeedsYou || got.Decision == nil || got.Decision.ID != want.decision {
			t.Errorf("%s is %s by %s, %+v", key, got.State, got.Rule, got.Decision)
		}
		for i := range facts.Plans {
			facts.Plans[i].Status = "approved"
		}
		facts.Asks = nil
		if got := Derive(facts, workNow); got.State != want.rest || got.Decision != nil {
			t.Errorf("%s, answered, is %s", key, got.State)
		}
	}
}

// An approved pull request a counted check of which fails at the head the
// review approved is never landing, nor "checks running" (LEG-1038): its
// author fixes it, and once told and idle past the threshold it is stalled,
// the check named either way.
func TestAnApprovedPullRequestWithAFailingCheckIsNotLanding(t *testing.T) {
	t.Parallel()
	told := workNow.Add(-5 * time.Minute)
	at := func(f WorkFacts, now time.Time) WorkState { return Derive(f, now) }
	if got := at(failingChecks(told), workNow); got.State != WorkBuilding || got.Rule != WorkRuleApprovedFailing || got.Reason != "Approved, but #7: test failing" {
		t.Errorf("told 5 minutes ago: %s by %s (%q)", got.State, got.Rule, got.Reason)
	}
	working := failingChecks(workNow.Add(-time.Hour))
	working.Loops[0].Author.Activity, working.Loops[0].Author.ActivityAt = "working", workNow.Add(-2*time.Minute)
	working.Loops[0].Author.LastToolAt = workNow.Add(-time.Minute)
	if got := at(working, workNow); got.State != WorkBuilding || got.Rule != WorkRuleApprovedFailing {
		t.Errorf("its author at work on it: %s by %s (%q)", got.State, got.Rule, got.Reason)
	}
	got := at(failingChecks(told), told.Add(31*time.Minute))
	if got.Lane != WorkLaneStalled || got.Rule != WorkRuleChecksFailing || !strings.Contains(got.Reason, "test failing") {
		t.Errorf("told 31 minutes ago, its author idle: %s by %s (%q)", got.State, got.Rule, got.Reason)
	}
}
