package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The parts of a stall's facts. at is when its clock began.
func quietAgent(at time.Time) WorkFacts {
	agent := workAgent(store.ActivityWorking)
	agent.StartedAt, agent.ActivityAt, agent.LastToolAt = at.Add(-time.Hour), at.Add(-time.Hour), at
	return WorkFacts{TaskID: "card", Agents: []WorkAgentFact{agent}}
}

func stoppedStep(at time.Time) WorkFacts {
	step := workStep("agent.run", "waiting_agent")
	step.Attempt, step.StartedAt = "wa-1", at.Add(-time.Hour)
	step.Agent = &WorkStepAgentFact{TaskID: "card", Slot: "main", ExecutionID: "ex-1", State: WorkAgentRunning, Since: at}
	return WorkFacts{TaskID: "card", Runs: []WorkRunFact{workRun(step)}, Agents: []WorkAgentFact{workAgent("")}}
}

func idleAuthor(at time.Time) *WorkAuthorFact {
	return &WorkAuthorFact{TaskID: "card", State: WorkAgentRunning, ActivityAt: at}
}

func toldLoop(at time.Time) WorkFacts {
	loop := workLoop(ReviewPhaseWaitingForAuthor)
	loop.DeliveredPass, loop.OpenAnswers, loop.Author = 2, 3, idleAuthor(at)
	return WorkFacts{TaskID: "card", Loops: []WorkLoopFact{loop}}
}

func slowPass(at time.Time) WorkFacts {
	loop := workLoop(ReviewPhaseReviewing)
	loop.HostTask = "own"
	loop.Passes = []WorkPassFact{{Pass: 1, State: "posted", StartedAt: at.Add(-time.Hour), EndedAt: at.Add(-time.Minute)}, {Pass: 2, State: "reviewing", StartedAt: at}}
	return WorkFacts{TaskID: "card", Loops: []WorkLoopFact{loop}}
}

func freeSlot(at time.Time) WorkFacts {
	loop := workLoop(ReviewPhaseWaitingForReviewer)
	loop.SlotFreeSince = at
	return WorkFacts{TaskID: "card", Loops: []WorkLoopFact{loop}}
}

func dueStart(at time.Time) WorkFacts {
	loop := workLoop(ReviewPhaseReady)
	loop.WaitingOn, loop.WaitingSince = ReviewWaitingOnStart, at
	return WorkFacts{TaskID: "card", Loops: []WorkLoopFact{loop}}
}

func runningCheck(usual time.Duration) func(time.Time) WorkFacts {
	return func(at time.Time) WorkFacts {
		pr := workPR(PRRunning)
		pr.Running = []WorkCheckFact{{Name: "go", StartedAt: at, Usual: usual}}
		return WorkFacts{TaskID: "card", PRs: []WorkPRFact{pr}, Agents: []WorkAgentFact{workAgent("")}}
	}
}

func failingChecks(at time.Time) WorkFacts {
	pr := workPR(PRFailing)
	pr.Failing = []string{"test"}
	loop := workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)
	loop.Author, loop.Told = idleAuthor(at), []WorkToldFact{{PR: 7, Head: workHead, Since: at}}
	return WorkFacts{TaskID: "card", PRs: []WorkPRFact{pr}, Loops: []WorkLoopFact{loop}}
}

// unapprovedCleanPass is #754's loop (LEG-1115): pass 2 posted clean at the
// head as a COMMENT, nothing runs or fails there, and no approval followed.
func unapprovedCleanPass(at time.Time) WorkFacts {
	loop := workLoop(ReviewPhaseClean)
	loop.AgentAuthor = true
	loop.Passes = []WorkPassFact{{Pass: 1, State: ReviewPassPosted, Verdict: VerdictChanges, EndedAt: at.Add(-time.Hour)},
		{Pass: 2, State: ReviewPassPosted, Verdict: VerdictClean, StartedAt: at.Add(-10 * time.Minute), EndedAt: at,
			Posted: []WorkPinFact{{PR: 7, Head: workHead, Event: ReviewComment}}}}
	return WorkFacts{TaskID: "card", PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{loop}}
}

func pausedStep(at time.Time) WorkFacts {
	step := workStep("git.push", "paused")
	step.EndedAt = at
	return WorkFacts{TaskID: "card", Runs: []WorkRunFact{workRun(step)}}
}

// Every threshold: a second before it, at it, and scaled by the multiplier.
func TestStallThresholds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		facts func(at time.Time) WorkFacts
		after time.Duration
		rule  string
		state string
	}{
		{"a working agent calls no tool", quietAgent, 20 * time.Minute, WorkRuleAgentQuiet, WorkStalledNudge},
		{"a step's agent is idle", stoppedStep, 2 * time.Minute, WorkRuleAgentStopped, WorkStalledHealing},
		{"the author was told and is not at work", toldLoop, 10 * time.Minute, WorkRuleAuthorQuiet, WorkStalledNudge},
		{"a review pass goes on", slowPass, 45 * time.Minute, WorkRulePassSlow, WorkStalledNudge},
		{"a reviewer slot is free", freeSlot, 5 * time.Minute, WorkRulePassUnstarted, WorkStalledNudge},
		{"nothing holds the pass back", dueStart, 5 * time.Minute, WorkRulePassUnstarted, WorkStalledNudge},
		{"a check of no known length runs", runningCheck(0), 20 * time.Minute, WorkRuleChecksSlow, WorkStalledNudge},
		{"a quick check runs", runningCheck(3 * time.Minute), 20 * time.Minute, WorkRuleChecksSlow, WorkStalledNudge},
		{"a long check runs", runningCheck(25 * time.Minute), 50 * time.Minute, WorkRuleChecksSlow, WorkStalledNudge},
		{"checks fail", failingChecks, 30 * time.Minute, WorkRuleChecksFailing, WorkStalledNudge},
		{"a clean pass is not an approval on GitHub", unapprovedCleanPass, 5 * time.Minute, WorkRuleApprovalMissing, WorkStalledHealing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, multiplier := range []float64{0, 0.5, 2} {
				after := tc.after
				if multiplier > 0 {
					after = time.Duration(float64(after) * multiplier)
				}
				facts := tc.facts(workNow.Add(-after))
				facts.Limits.Multiplier = multiplier
				if got := Derive(facts, workNow.Add(-time.Second)); got.Lane == WorkLaneStalled {
					t.Errorf("x%v, a second before %s: %s by %s", multiplier, after, got.State, got.Rule)
				}
				for _, late := range []time.Duration{0, time.Second} {
					got := Derive(facts, workNow.Add(late))
					if got.State != tc.state || got.Rule != tc.rule || got.Stall == nil || !got.Stall.Since.Equal(workNow.Add(-after)) {
						t.Errorf("x%v, %s after %s: %s by %s (%+v), want %s by %s", multiplier, late, after, got.State, got.Rule, got.Stall, tc.state, tc.rule)
					}
				}
			}
		})
	}
	if got := Derive(pausedStep(workNow), workNow); got.State != WorkStalledNudge || got.Rule != WorkRuleStepPaused {
		t.Errorf("a step paused now: %s by %s, want it stalled at once", got.State, got.Rule)
	}
	long := slowPass(workNow.Add(-50 * time.Minute))
	if long.Limits.PassTimeout = time.Hour; Derive(long, workNow).Lane == WorkLaneStalled {
		t.Error("a pass of 50 minutes is stalled where the pass timeout is an hour")
	}
}

// What looks like a stall and is none.
func TestNotAStall(t *testing.T) {
	t.Parallel()
	old := workNow.Add(-3 * time.Hour)
	for name, facts := range map[string]func() WorkFacts{
		"a tool call a minute ago": func() WorkFacts { return quietAgent(workNow.Add(-time.Minute)) },
		"a test command that runs for 30 minutes": func() WorkFacts {
			f := quietAgent(old)
			f.Agents[0].ToolSince = workNow.Add(-30 * time.Minute)
			return f
		},
		"a turn that just began": func() WorkFacts {
			f := quietAgent(old)
			f.Agents[0].ActivityAt = workNow.Add(-time.Minute)
			return f
		},
		"stop hooks that check": func() WorkFacts { f := quietAgent(old); f.Agents[0].Gate = "checking codeeval"; return f },
		"a step's agent in the background": func() WorkFacts {
			f := stoppedStep(old)
			f.Runs[0].Steps[0].Agent.Activity = store.ActivityBackground
			return f
		},
		"a step's agent that waits for the Reeve": func() WorkFacts {
			f := stoppedStep(old)
			f.Waits = []WorkWaitFact{{Reason: WorkWaitReeve, Thread: "ex-1"}}
			return f
		},
		"a step's agent that asked the operator": func() WorkFacts {
			f := stoppedStep(old)
			f.Asks = []WorkAskFact{{Kind: WorkAskOperatorItem, Source: "action", ExecutionID: "ex-1"}}
			return f
		},
		"a step held for its hooks": func() WorkFacts {
			f := stoppedStep(old)
			f.Waits = []WorkWaitFact{{Reason: WorkWaitHookGate, Thread: "wr-1:step"}}
			return f
		},
		"an interview": func() WorkFacts { f := stoppedStep(old); f.Runs[0].Steps[0].Type = "agent.interview"; return f },
		"a step that waits for its agent to end": func() WorkFacts {
			f := stoppedStep(old)
			f.Runs[0].Steps[0].EndsOnEnd = true
			return f
		},
		"an author at work on the findings": func() WorkFacts {
			f := toldLoop(old)
			f.Loops[0].Author.Activity, f.Loops[0].Author.LastToolAt = store.ActivityWorking, workNow.Add(-time.Minute)
			return f
		},
		"an author that waits for the Reeve":     func() WorkFacts { f := toldLoop(old); f.Loops[0].Author.Waits = true; return f },
		"a pass with no finding left to answer":  func() WorkFacts { f := toldLoop(old); f.Loops[0].OpenAnswers = 0; return f },
		"a person as the author":                 func() WorkFacts { f := toldLoop(old); f.Loops[0].Author = nil; return f },
		"every reviewer slot taken":              func() WorkFacts { f := freeSlot(old); f.Loops[0].SlotFreeSince = time.Time{}; return f },
		"a loop that waits for its busy author":  func() WorkFacts { f := dueStart(old); f.Loops[0].WaitingOn = ReviewWaitingOnAuthorWorking; return f },
		"a loop that waits for GitHub":           func() WorkFacts { f := dueStart(old); f.Loops[0].WaitingOn = ReviewWaitingOnGitHub; return f },
		"another card's loop":                    func() WorkFacts { f := toldLoop(old); f.Loops[0].Owner = "other"; return f },
		"a status that waits, as no run started": func() WorkFacts { f := runningCheck(0)(old); f.PRs[0].Running = nil; return f },
		"an agent at work while a check is slow": func() WorkFacts {
			f := runningCheck(0)(old)
			f.Agents = quietAgent(workNow.Add(-time.Minute)).Agents
			return f
		},
		"an author at work on the failing check": func() WorkFacts {
			f := failingChecks(old)
			f.Loops[0].Author.Activity, f.Loops[0].Author.LastToolAt = store.ActivityWorking, workNow.Add(-19*time.Minute)
			return f
		},
		"a failing check the author was not told of": func() WorkFacts { f := failingChecks(old); f.Loops[0].Told = nil; return f },
		"a push since":   func() WorkFacts { f := failingChecks(old); f.PRs[0].Stale = true; return f },
		"a held steward": func() WorkFacts { f := failingChecks(old); f.Loops[0].Held = true; return f },
		"a clean pass that approved": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.Loops[0].Passes[1].Posted[0].Event = ReviewApprove
			return f
		},
		"a clean pass that kept its approval": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.Loops[0].Passes[1].Posted[0].Event = ReviewKept
			return f
		},
		"a clean pass whose head moved":  func() WorkFacts { f := unapprovedCleanPass(old); f.PRs[0].Head = "sha-2"; return f },
		"a clean pass pushed on since":   func() WorkFacts { f := unapprovedCleanPass(old); f.PRs[0].Stale = true; return f },
		"a clean pass an outsider wrote": func() WorkFacts { f := unapprovedCleanPass(old); f.Loops[0].AgentAuthor = false; return f },
		"a clean pass whose check runs": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.PRs[0].Running = []WorkCheckFact{{Name: "web", StartedAt: workNow.Add(-time.Minute)}}
			return f
		},
		"a clean pass whose check fails": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.PRs[0].Failing = []string{"web"}
			return f
		},
		"a clean pass back with its author, an answer open": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.Loops[0].Phase, f.Loops[0].OpenAnswers = ReviewPhaseWaitingForAuthor, 1
			return f
		},
		"a pass after the clean one": func() WorkFacts {
			f := unapprovedCleanPass(old)
			f.Loops[0].Pass, f.Loops[0].Phase = 3, ReviewPhaseReviewing
			return f
		},
		"a paused step that is moot": func() WorkFacts { f := pausedStep(old); f.Runs[0].Steps[0].Moot = true; return f },
		"a ready step whose loop reviews on": func() WorkFacts {
			f := pausedStep(old)
			f.Runs[0].Steps[0].Type, f.Loops = ReviewReadyStepType, []WorkLoopFact{workLoop(ReviewPhaseReviewing)}
			return f
		},
		"a step whose agent waits for something, while another works": func() WorkFacts {
			f := stoppedStep(old)
			f.Agents = append(f.Agents, WorkAgentFact{ExecutionID: "ex-2", Slot: "triage", Status: "running", Activity: store.ActivityBackground})
			f.Conditions = []WorkConditionFact{{Predicate: WorkPredicateMerged, Target: "acme/widget#9", Label: "#9 to merge", Known: WorkTargetFact{State: "open"}}}
			return f
		},
		"a working agent whose work waits for something": func() WorkFacts {
			f := quietAgent(old)
			f.Conditions = []WorkConditionFact{{Predicate: WorkPredicateMerged, Target: "acme/widget#9", Label: "#9 to merge", Known: WorkTargetFact{State: "open"}}}
			return f
		},
		"an author that declared a block, with answers open": func() WorkFacts {
			f := toldLoop(old)
			f.Conditions = []WorkConditionFact{{Predicate: WorkPredicateMerged, Target: "acme/widget#9", Label: "#9 to merge", Known: WorkTargetFact{State: "open"}}}
			return f
		},
		"a check told of before the push that is approved now": func() WorkFacts {
			f := failingChecks(old)
			f.Loops[0].ConfirmedAt = workNow.Add(-29 * time.Minute)
			return f
		},
		"an agent of a tool that tells no call's start, for 30 minutes": func() WorkFacts {
			f := quietAgent(workNow.Add(-30 * time.Minute))
			f.Agents[0].NoStarts = true
			return f
		},
		"a step's agent that has not started": func() WorkFacts {
			f := stoppedStep(workNow.Add(-19 * time.Minute))
			f.Runs[0].Steps[0].Agent.Unreported = true
			return f
		},
		"a step whose agent was resumed, not yet recorded": func() WorkFacts {
			f := stoppedStep(old)
			f.Runs[0].Steps[0].Status = "suspended"
			return f
		},
		"what is blocked": func() WorkFacts {
			f := stoppedStep(old)
			f.Runs[0].Steps[0].Status, f.Runs[0].Steps[0].Agent = "paused", nil
			f.Agents = nil
			f.Conditions = []WorkConditionFact{{Predicate: WorkPredicateMerged, Target: "acme/widget#9", Label: "#9 to merge", Known: WorkTargetFact{State: "open"}}}
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := Derive(facts(), workNow); got.Lane == WorkLaneStalled || got.Rule == WorkRuleStalled {
				t.Errorf("%s by %s (%s)", got.State, got.Rule, got.Reason)
			}
		})
	}
	running := quietAgent(workNow.Add(-3 * time.Hour))
	running.Agents[0].ToolSince = workNow.Add(-45 * time.Minute)
	if got := Derive(running, workNow); got.Rule != WorkRuleAgentQuiet {
		t.Errorf("a call that runs for 45 minutes: %s by %s, want stalled", got.State, got.Rule)
	}
}

// GitHub unreadable stalls nothing, and keeps what was stalled.
func TestASourceBehindStallsNothing(t *testing.T) {
	t.Parallel()
	for name, facts := range map[string]WorkFacts{
		"failing": failingChecks(workNow.Add(-time.Hour)), "running": runningCheck(0)(workNow.Add(-time.Hour)),
		"approval missing": unapprovedCleanPass(workNow.Add(-6 * time.Minute)),
	} {
		fresh := Derive(facts, workNow)
		if fresh.Stall == nil {
			t.Fatalf("%s: not stalled while GitHub is read", name)
		}
		facts.Behind = []string{WorkSourceGitHub}
		if got := Derive(facts, workNow); got.Lane == WorkLaneStalled {
			t.Errorf("%s, GitHub unreadable: %s by %s", name, got.State, got.Rule)
		}
		facts.StalledBy = fresh.Stall.Key
		if got := Derive(facts, workNow); got.Lane != WorkLaneStalled {
			t.Errorf("%s, stalled before GitHub was unreadable: %s by %s, want it kept", name, got.State, got.Rule)
		}
	}
}

func actsOf(facts *WorkFacts, kind string, at ...time.Time) {
	for _, a := range at {
		facts.StallActs = append(facts.StallActs, WorkStallActFact{Key: Derive(*facts, workNow).Stall.Key, Kind: kind, At: a})
	}
}

// Healing has three tries, ten minutes in all; then it is a nudge's.
func TestHealingHasThreeTries(t *testing.T) {
	t.Parallel()
	facts := stoppedStep(workNow.Add(-20 * time.Minute))
	got := Derive(facts, workNow)
	if h := got.Stall.Healing; got.State != WorkStalledHealing || h == nil || h.Act != WorkActPrompt || h.Try != 1 || h.Of != 3 || !h.NextAt.Equal(workNow.Add(-18*time.Minute)) {
		t.Fatalf("%+v, want its first try of three due", got.Stall)
	}
	actsOf(&facts, store.WorkStallTry, workNow.Add(-18*time.Minute))
	if h := Derive(facts, workNow.Add(-17*time.Minute)).Stall.Healing; h == nil || h.Try != 2 || !h.NextAt.Equal(workNow.Add(-18*time.Minute+200*time.Second)) {
		t.Errorf("after one try: %+v", h)
	}
	actsOf(&facts, store.WorkStallTry, workNow.Add(-14*time.Minute), workNow.Add(-10*time.Minute))
	if got := Derive(facts, workNow.Add(-10*time.Minute+199*time.Second)); got.State != WorkStalledHealing {
		t.Errorf("while its third try works: %s", got.State)
	}
	got = Derive(facts, workNow.Add(-10*time.Minute+200*time.Second))
	if got.State != WorkStalledNudge || got.Stall.Nudge == nil || got.Stall.Nudge.Act != WorkActPrompt || got.Stall.Healing != nil {
		t.Errorf("after three tries: %s %+v", got.State, got.Stall)
	}
}

// An agent that went on for a while after it was prompted made progress: its
// tries start again. One that only answered did not.
func TestProgressStartsTheTriesAgain(t *testing.T) {
	t.Parallel()
	facts := stoppedStep(workNow.Add(-3 * time.Minute))
	agent := facts.Runs[0].Steps[0].Agent
	agent.LastToolAt = workNow.Add(-3 * time.Hour)
	actsOf(&facts, store.WorkStallTry, workNow.Add(-3*time.Hour), workNow.Add(-2*time.Hour), workNow.Add(-2*time.Hour+time.Minute))
	if got := Derive(facts, workNow); got.State != WorkStalledNudge {
		t.Fatalf("three tries, no progress: %s %+v", got.State, got.Stall)
	}
	agent.LastToolAt = workNow.Add(-2*time.Hour + 11*time.Minute)
	if got := Derive(facts, workNow); got.State != WorkStalledNudge {
		t.Fatalf("it answered: %s %+v", got.State, got.Stall)
	}
	agent.LastToolAt = workNow.Add(-3 * time.Minute)
	if got := Derive(facts, workNow); got.State != WorkStalledHealing || got.Stall.Healing.Try != 1 {
		t.Fatalf("it worked on for hours: %s %+v", got.State, got.Stall)
	}
	facts.StallActs = append(facts.StallActs, WorkStallActFact{Key: facts.StallActs[0].Key, Kind: store.WorkStallTry, At: workNow, MovedAt: agent.LastToolAt})
	if got := Derive(facts, workNow); got.State != WorkStalledHealing || got.Stall.Healing.Try != 2 {
		t.Fatalf("after its first try since: %s %+v", got.State, got.Stall)
	}
}

// The author the reconciler tries to reach is healing for ten minutes from
// when it first could not be told, whenever Legato started.
func TestAnAuthorThatCannotBeToldIsHealing(t *testing.T) {
	t.Parallel()
	facts := func(ago time.Duration) WorkFacts {
		f := toldLoop(workNow)
		f.Loops[0].DeliveredPass, f.Loops[0].AwaySince, f.Loops[0].AuthorAway = 1, workNow.Add(-ago), "it has not bound"
		return f
	}
	got := Derive(facts(150*time.Second), workNow)
	if h := got.Stall.Healing; got.State != WorkStalledHealing || got.Rule != WorkRuleAuthorAway || h.Act != WorkActReconcile || h.Try != 3 || h.Of != 10 || !h.NextAt.Equal(workNow.Add(30*time.Second)) {
		t.Errorf("%s by %s: %+v", got.State, got.Rule, h)
	}
	if got := Derive(facts(10*time.Minute), workNow); got.State != WorkStalledNudge || got.Stall.Nudge.Act != WorkActAuthor {
		t.Errorf("after ten minutes: %s %+v", got.State, got.Stall)
	}
}

// An interrupted agent that a step waits on is resumed; one that cannot be
// is the operator's.
func TestAnInterruptedStepAgent(t *testing.T) {
	t.Parallel()
	facts := stoppedStep(workNow.Add(-3 * time.Minute))
	facts.Agents = nil
	facts.Runs[0].Steps[0].Status = "suspended"
	facts.Runs[0].Steps[0].Agent.State = WorkAgentInterrupted
	if got := Derive(facts, workNow); got.State != WorkStalledHealing || got.Stall.Healing.Act != WorkActResume {
		t.Errorf("interrupted: %s %+v", got.State, got.Stall)
	}
	facts.Runs[0].Steps[0].Agent.State = WorkAgentGone
	if got := Derive(facts, workNow); got.State != WorkNeedsDecision || got.Rule != WorkRuleStalled || got.Decision == nil || len(got.Decision.Choices) == 0 {
		t.Errorf("gone: %s by %s %+v", got.State, got.Rule, got.Decision)
	}
}

// Two nudges without progress are the decision; each is offered again once
// its threshold has passed, and progress starts again.
func TestTwoNudgesMakeADecision(t *testing.T) {
	t.Parallel()
	facts := failingChecks(workNow.Add(-2 * time.Hour))
	offered := func(at time.Time) bool {
		s := Derive(facts, at)
		return s.State == WorkStalledNudge && s.Stall.Nudge.Offered
	}
	if !offered(workNow) {
		t.Fatal("not offered")
	}
	actsOf(&facts, store.WorkStallNudge, workNow)
	if offered(workNow.Add(30*time.Minute-time.Second)) || !offered(workNow.Add(30*time.Minute)) {
		t.Error("the second nudge is not offered just when the threshold passed again")
	}
	actsOf(&facts, store.WorkStallNudge, workNow.Add(30*time.Minute))
	if got := Derive(facts, workNow.Add(time.Hour-time.Second)); got.State != WorkStalledNudge || got.Stall.Nudge.Offered {
		t.Errorf("while the second may work: %s %+v", got.State, got.Stall)
	}
	got := Derive(facts, workNow.Add(time.Hour))
	if got.State != WorkNeedsDecision || got.Rule != WorkRuleStalled || got.Lane != WorkLaneNeedsYou || got.Decision == nil || got.Decision.Verb != "Decide" || len(got.Decision.Choices) == 0 {
		t.Errorf("after two: %s by %s, %+v", got.State, got.Rule, got.Decision)
	}
	facts.PRs[0].Head, facts.Loops[0].Layers[0].CleanHead, facts.Loops[0].Told[0].Head = "sha-2", "sha-2", "sha-2"
	if got := Derive(facts, workNow.Add(time.Hour)); got.State != WorkStalledNudge || got.Stall.Nudge.Nudges != 0 {
		t.Errorf("after a push: %s %+v, want the count to start again", got.State, got.Stall)
	}
}

// A slow check's nudge goes to the slot of the agent that runs.
func TestASlowCheckNudgesTheAgentThatRuns(t *testing.T) {
	t.Parallel()
	facts := runningCheck(0)(workNow.Add(-time.Hour))
	facts.Agents[0].Slot = "triage"
	if got := Derive(facts, workNow); got.State != WorkStalledNudge || got.Stall.Nudge.On != (WorkActOn{TaskID: "card", Slot: "triage"}) {
		t.Errorf("%s %+v", got.State, got.Stall)
	}
}

// The Reeve's one nudge is of a stall since its thread last made progress.
func TestTheReevesNudgeComesBackWithProgress(t *testing.T) {
	t.Parallel()
	facts := stoppedStep(workNow.Add(-40 * time.Minute))
	agent := facts.Runs[0].Steps[0].Agent
	agent.LastToolAt = workNow.Add(-5 * time.Hour)
	actsOf(&facts, store.WorkStallTry, workNow.Add(-4*time.Hour), workNow.Add(-4*time.Hour), workNow.Add(-4*time.Hour))
	actsOf(&facts, store.WorkStallNudge, workNow.Add(-3*time.Hour))
	facts.StallActs[3].By = WorkFromReeve
	may := func() error {
		state := Derive(facts, workNow)
		return mayNudge(&facts, &state, WorkCaller{Kind: WorkFromReeve})
	}
	if err := may(); !errors.Is(err, ErrNudgeNotAllowed) {
		t.Fatalf("nudged once, no progress: %v", err)
	}
	agent.LastToolAt = workNow.Add(-2 * time.Hour)
	actsOf(&facts, store.WorkStallTry, workNow.Add(-30*time.Minute), workNow.Add(-25*time.Minute), workNow.Add(-20*time.Minute))
	for i := range facts.StallActs[4:] {
		facts.StallActs[4+i].MovedAt = agent.LastToolAt
	}
	if err := may(); err != nil {
		t.Fatalf("after it worked on, and stalled again: %v", err)
	}
}

// A slow check of an item with no agent to tell is the operator's.
func TestASlowCheckWithNoAgent(t *testing.T) {
	t.Parallel()
	facts := runningCheck(0)(workNow.Add(-time.Hour))
	facts.Agents = nil
	if got := Derive(facts, workNow); got.State != WorkNeedsDecision || got.Rule != WorkRuleStalled {
		t.Errorf("%s by %s", got.State, got.Rule)
	}
}

// A ready step the reconciler cannot run again for its gate is the
// operator's, and any other is healing.
func TestAPausedReadyStep(t *testing.T) {
	t.Parallel()
	facts := func(code, gate string) WorkFacts {
		f := pausedStep(workNow.Add(-30 * time.Second))
		f.Runs[0].Steps[0].Type, f.Runs[0].Steps[0].ErrorCode = ReviewReadyStepType, code
		loop := workLoop(ReviewPhaseClean, approvedAt(workHead))
		loop.HumanGate = gate
		f.Loops = []WorkLoopFact{loop}
		f.PRs = []WorkPRFact{workPR(PRDraft)}
		return f
	}
	if got := Derive(facts(ReviewRefusalNotApprovedAtHeads, "none"), workNow); got.State != WorkStalledHealing || got.Stall.Healing.Act != WorkActReconcile {
		t.Errorf("not approved at heads: %s %+v", got.State, got.Stall)
	}
	if got := Derive(facts(ReviewRefusalReadyFailed, "none"), workNow); got.State != WorkStalledHealing || got.Stall.Healing.Act != WorkActRetry || got.Stall.Healing.Of != 3 {
		t.Errorf("GitHub failed: %s %+v", got.State, got.Stall)
	}
	if got := Derive(facts(ReviewRefusalNotApprovedAtHeads, HumanGateReady), workNow); got.State != WorkNeedsDecision || got.Rule != WorkRuleStalled {
		t.Errorf("gated: %s by %s", got.State, got.Rule)
	}
}

// A moving item says when half the threshold of the first of its clocks to
// run out is over.
func TestAMovingItemSaysWhenItIsSlow(t *testing.T) {
	t.Parallel()
	began := workNow.Add(-5 * time.Minute)
	for name, tc := range map[string]struct {
		facts WorkFacts
		want  time.Duration
	}{
		"a quiet agent":     {quietAgent(began), workStallQuietAgent / 2},
		"a review pass":     {slowPass(began), workStallPass / 2},
		"a check that runs": {runningCheck(0)(began), workStallChecks / 2},
	} {
		if got := Derive(tc.facts, workNow); got.Lane != WorkLaneMoving || got.Slow == nil || !got.Slow.Since.Equal(began) || !got.Slow.At.Equal(began.Add(tc.want)) {
			t.Errorf("%s: %s, slow %+v, want at %s", name, got.State, got.Slow, began.Add(tc.want))
		}
	}
	scaled := quietAgent(began)
	scaled.Limits.Multiplier = 2
	if got := Derive(scaled, workNow); got.Slow == nil || !got.Slow.At.Equal(began.Add(workStallQuietAgent)) {
		t.Errorf("scaled: slow %+v", got.Slow)
	}
	if got := Derive(quietAgent(workNow.Add(-time.Hour)), workNow); got.Lane != WorkLaneStalled || got.Slow != nil {
		t.Errorf("stalled: %s, slow %+v", got.State, got.Slow)
	}
	behind := runningCheck(0)(began)
	if behind.Behind = []string{WorkSourceGitHub}; Derive(behind, workNow).Slow != nil {
		t.Error("slow by checks that were not read on time")
	}
}

// A stalled loop offers what its thread takes now, and no more: what its run
// page offers.
func TestTheChoicesOfAStalledLoop(t *testing.T) {
	t.Parallel()
	began := workNow.Add(-24 * time.Hour)
	nudged := func(f WorkFacts) WorkFacts {
		f.Loops[0].RunID, f.Loops[0].HandoffID = "wr-1", ""
		for range workNudges {
			s := f.stalls(workNow)[0]
			f.StallActs = append(f.StallActs, WorkStallActFact{Key: s.key(), Kind: workActNudge, At: workNow.Add(-12 * time.Hour)})
		}
		return f
	}
	agent := func(f WorkFacts) WorkFacts { f.Loops[0].AuthorTask = "card"; return f }
	for name, tc := range map[string]struct {
		facts WorkFacts
		want  string
	}{
		"with an agent":                 {agent(toldLoop(began)), "open_run another_pass message"},
		"with a person":                 {toldLoop(began), "open_run another_pass"},
		"in a pass":                     {agent(slowPass(began)), "open_run"},
		"waiting for a pass":            {agent(dueStart(began)), "open_run"},
		"a steward that watches":        {agent(failingChecks(began)), "open_run stop_watching end"},
		"a steward's pass after a push": {agent(stewardedLoop(slowPass(began))), "open_run end"},
		"a steward's author, in a pass": {agent(stewardedLoop(toldLoop(began))), "open_run end"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := Derive(nudged(tc.facts), workNow)
			if got.Decision == nil || got.Decision.Kind != WorkDecideStall {
				t.Fatalf("%s by %s, %+v", got.State, got.Rule, got.Decision)
			}
			var ids []string
			for _, c := range got.Decision.Choices {
				ids = append(ids, c.ID)
			}
			if strings.Join(ids, " ") != tc.want {
				t.Errorf("%v, want %s", ids, tc.want)
			}
		})
	}
}

func stewardedLoop(f WorkFacts) WorkFacts { stewarded(&f.Loops[0]); return f }

// A slow pass's nudge goes to the reviewer slot of the card its reviewer
// runs on: the work's own card, not the loop's host task (LEG-774).
func TestASlowPassNudgesTheReviewerOnTheCardItRunsOn(t *testing.T) {
	t.Parallel()
	nudged := func(facts WorkFacts) WorkActOn {
		t.Helper()
		got := Derive(facts, workNow.Add(time.Hour))
		if got.State != WorkStalledNudge || got.Stall == nil || got.Stall.Nudge == nil {
			t.Fatalf("%s %+v", got.State, got.Stall)
		}
		return WorkActOn{TaskID: got.Stall.Nudge.On.TaskID, Slot: got.Stall.Nudge.On.Slot}
	}
	facts := slowPass(workNow)
	facts.Loops[0].ReviewerTask = "card"
	if on := nudged(facts); on != (WorkActOn{TaskID: "card", Slot: SlotReviewer}) {
		t.Errorf("nudges %+v, want the card's reviewer", on)
	}
	facts.Loops[0].ReviewerTask = ""
	if on := nudged(facts); on != (WorkActOn{TaskID: "own", Slot: SlotReviewer}) {
		t.Errorf("a loop whose reviewer runs on its host: nudges %+v", on)
	}
}

// A pass whose start Legato refused says why, not that nothing holds it
// back (LEG-1040).
func TestAnUnstartedPassNamesWhatRefusedItsStart(t *testing.T) {
	t.Parallel()
	facts := dueStart(workNow.Add(-time.Hour))
	if got := Derive(facts, workNow); !strings.Contains(got.Reason, "nothing holds it back") {
		t.Fatalf("no refusal: %q", got.Reason)
	}
	facts.Loops[0].Reason = "Legato could not start pass 3: disk I/O error"
	if got := Derive(facts, workNow); got.Rule != WorkRulePassUnstarted || got.Reason != "Review pass 3 hasn't started: Legato could not start pass 3: disk I/O error" {
		t.Fatalf("%s: %q", got.Rule, got.Reason)
	}
}

// A clean pass that is not an approval on GitHub says so, heals by the
// reconciler for ten minutes, then is the operator's decision (LEG-1115).
func TestACleanPassNotApprovedOnGitHubHealsThenIsTheOperatorsDecision(t *testing.T) {
	t.Parallel()
	got := Derive(unapprovedCleanPass(workNow.Add(-6*time.Minute)), workNow)
	if got.State != WorkStalledHealing || got.Stall.Healing.Act != WorkActReconcile ||
		!strings.Contains(got.Reason, "Approved in Legato, not on GitHub: pass 2 was clean at sha-1, but #7 has no approval from legato-reviews there") {
		t.Errorf("%s by %s: %q %+v", got.State, got.Rule, got.Reason, got.Stall)
	}
	if got := Derive(unapprovedCleanPass(workNow.Add(-16*time.Minute)), workNow); got.Rule != WorkRuleStalled {
		t.Errorf("past healing: %s by %s, want the operator's decision", got.State, got.Rule)
	}
}

// A loop whose clean pass is not yet an approval on GitHub never says the
// author has findings: in #754 the author owed nothing (LEG-1115).
func TestACleanPassWaitingForItsApprovalSaysSo(t *testing.T) {
	t.Parallel()
	for name, phase := range map[string]string{"clean": ReviewPhaseClean, "back with the author": ReviewPhaseWaitingForAuthor} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := unapprovedCleanPass(workNow)
			f.Loops[0].Phase = phase
			f.PRs[0].Running = []WorkCheckFact{{Name: "web", StartedAt: workNow}}
			got := Derive(f, workNow.Add(time.Minute))
			if got.Reason != "Review pass 2 is clean: not approved on GitHub yet" {
				t.Errorf("reason %q", got.Reason)
			}
		})
	}
}

// The wait for a missing approval starts again when a check settles, holds
// back with the author too, and is not taken for an approval because Legato
// confirmed the head (a steward's re-entry, a handoff) (LEG-1115).
func TestAMissingApprovalsClock(t *testing.T) {
	t.Parallel()
	settled := unapprovedCleanPass(workNow.Add(-time.Hour))
	settled.PRs[0].ChangedAt = workNow.Add(-4 * time.Minute)
	if got := Derive(settled, workNow); got.Lane == WorkLaneStalled {
		t.Errorf("4 minutes after a check settled: %s by %s", got.State, got.Rule)
	}
	authors := unapprovedCleanPass(workNow.Add(-6 * time.Minute))
	authors.Loops[0].Phase = ReviewPhaseWaitingForAuthor
	if got := Derive(authors, workNow); got.Rule != WorkRuleApprovalMissing {
		t.Errorf("back with an author that owes nothing: %s by %s", got.State, got.Rule)
	}
	confirmed := unapprovedCleanPass(workNow.Add(-6 * time.Minute))
	approvedAt(workHead)(&confirmed.Loops[0])
	if got := Derive(confirmed, workNow); got.Rule != WorkRuleApprovalMissing {
		t.Errorf("confirmed at the head, still a COMMENT on GitHub: %s by %s (%s)", got.State, got.Rule, got.Reason)
	}
}
