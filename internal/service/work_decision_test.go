package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A decision without a verb, a target, a predicate that is known, or a thread
// cannot be made.
func TestADecisionNeedsAWayOut(t *testing.T) {
	t.Parallel()
	whole := WorkDecision{ID: "plan:p-1", Kind: WorkDecidePlan, Verb: "Open plan", Target: "/plans/p-1", ClearedWhen: workClearedVerdict}
	if _, err := newWorkDecision(whole); err != nil {
		t.Fatal(err)
	}
	for name, without := range map[string]func(*WorkDecision){
		"a verb":            func(d *WorkDecision) { d.Verb = " " },
		"a target":          func(d *WorkDecision) { d.Target = "" },
		"a predicate":       func(d *WorkDecision) { d.ClearedWhen = "" },
		"a known predicate": func(d *WorkDecision) { d.ClearedWhen = "dismissed" },
		"a thread":          func(d *WorkDecision) { d.ID = "plan:" },
		"its kind in its ID": func(d *WorkDecision) {
			d.ID = "gate:p-1"
		},
	} {
		d := whole
		without(&d)
		if made, err := newWorkDecision(d); err == nil || made != nil {
			t.Errorf("without %s: made %+v", name, made)
		}
	}
}

// decisions are what an item waits for the operator to decide, in order.
func decisions(f WorkFacts) []WorkDecision {
	f.TaskID = "card"
	state := Derive(f, workNow)
	if state.Decision == nil {
		return nil
	}
	return append([]WorkDecision{*state.Decision}, state.Also...)
}

func decisionIDs(f WorkFacts) []string {
	ids := []string{}
	for _, d := range decisions(f) {
		ids = append(ids, d.ID)
	}
	return ids
}

// Each kind: what makes it enter, with its verb and where it opens, and what
// makes it leave.
func TestEachDecisionEntersAndLeaves(t *testing.T) {
	t.Parallel()
	agents := []WorkAgentFact{workAgent("working")}
	stuck := workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) { l.RunID, l.AuthorTask = "wr-9", "card" })
	for _, tc := range []struct {
		name               string
		facts              WorkFacts
		id, verb, target   string
		leaves             []func(*WorkFacts)
		state, rule, clear string
	}{
		{"plan", WorkFacts{Agents: agents, Plans: []WorkPlanFact{{ID: "p-1", Title: "Do it", Status: "proposed", Revision: 2}}},
			"plan:p-1@2", "Open plan", "/plans/p-1", []func(*WorkFacts){
				func(f *WorkFacts) { f.Plans[0].Status = "approved" }, func(f *WorkFacts) { f.Plans[0].Status = "changes_requested" }, func(f *WorkFacts) { f.Plans[0].Status, f.Plans[0].Revision = "withdrawn", 3 }, func(f *WorkFacts) { f.Plans = nil }},
			WorkNeedsDecision, WorkRulePlan, workClearedVerdict},
		{"swarm plan", WorkFacts{Agents: agents, Plans: []WorkPlanFact{{ID: "swarm:card", Status: "proposed", Swarm: true}}},
			"plan:swarm:card", "Open plan", "/board?highlight_task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Plans = nil }},
			WorkNeedsDecision, WorkRulePlan, workClearedVerdict},
		{"operator item", WorkFacts{Agents: agents, Asks: []WorkAskFact{{Kind: WorkAskOperatorItem, ID: "op-1", Source: "question", Title: "Which?"}}},
			"question:op-1", "Answer", "/agents?task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Asks = nil }},
			WorkNeedsDecision, WorkRuleQuestion, workClearedAnswered},
		{"operator action", WorkFacts{Agents: agents, Asks: []WorkAskFact{{Kind: WorkAskOperatorItem, ID: "op-1", Source: "action", Title: "Run it"}}},
			"question:op-1", "Open request", "/agents?task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Asks = nil }},
			WorkNeedsDecision, WorkRuleQuestion, workClearedAnswered},
		{"agent's question", WorkFacts{Agents: agents, Asks: []WorkAskFact{{Kind: WorkAskApproval, ID: "ap-1", Source: ApprovalSourceAgentQuestion, Title: "Which?"}}},
			"question:ap-1", "Answer", "/agents?approval=ap-1", []func(*WorkFacts){func(f *WorkFacts) { f.Asks = nil }},
			WorkNeedsDecision, WorkRuleQuestion, workClearedAnswered},
		{"approval", WorkFacts{Agents: agents, Asks: []WorkAskFact{{Kind: WorkAskApproval, ID: "ap-1", Source: ApprovalSourceCredential, Title: "Push"}}},
			"approval:ap-1", "Answer", "/agents?approval=ap-1", []func(*WorkFacts){func(f *WorkFacts) { f.Asks = nil }},
			WorkNeedsDecision, WorkRuleApproval, workClearedDecided},
		{"terminal", WorkFacts{Agents: []WorkAgentFact{workAgent("waiting")}},
			"question:ex-1", "Answer", "/agents?task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Agents[0].Activity = "working" }, func(f *WorkFacts) { f.Agents[0].Status = "interrupted" }},
			WorkNeedsDecision, WorkRuleAgentAsks, workClearedAnswered},
		{"brief", WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead))}, Briefs: []WorkBriefFact{{ID: "rb-1", LoopID: "rl-1", State: BriefReady, Pending: 2, HoldsGate: true}}},
			"brief:rb-1", "Work through brief", "/review/brief/rl-1", []func(*WorkFacts){
				func(f *WorkFacts) { f.Briefs[0].Pending, f.Briefs[0].HoldsGate = 0, false }, func(f *WorkFacts) { f.Briefs[0].State = "stale" }},
			WorkNeedsDecision, WorkRuleBrief, workClearedBrief},
		{"gate", WorkFacts{Runs: []WorkRunFact{workRun(WorkStepFact{Path: "ask", Title: "Merge now?", Type: "gate", Status: "waiting"})}},
			"gate:wr-1:ask", "Merge now?", "/workflows/runs/wr-1", []func(*WorkFacts){
				func(f *WorkFacts) { f.Runs[0].Steps = nil }, func(f *WorkFacts) { f.Runs[0].Live = false }, func(f *WorkFacts) { f.Runs[0].Steps[0].Moot = true }},
			WorkNeedsDecision, WorkRuleGate, workClearedSettled},
		{"manual step", WorkFacts{Runs: []WorkRunFact{workRun(WorkStepFact{Path: "note", Type: "task.note", Status: "waiting_manual"})}},
			"manual_step:wr-1:note", "note", "/workflows/runs/wr-1", []func(*WorkFacts){
				func(f *WorkFacts) { f.Runs[0].Steps[0].Status = "running" }, func(f *WorkFacts) { f.Runs[0].Steps[0].WaitsForAgent = true }},
			WorkNeedsDecision, WorkRuleManualStep, workClearedSettled},
		{"stuck review", WorkFacts{Loops: []WorkLoopFact{stuck}},
			"stuck_review:rl-1", "Decide", "/workflows/runs/wr-9", []func(*WorkFacts){
				func(f *WorkFacts) { f.Loops[0].Phase = ReviewPhaseReady }, func(f *WorkFacts) { f.Loops[0].Open = false }},
			WorkNeedsDecision, WorkRuleStuckLoop, workClearedUnstuck},
		{"merge", WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}},
			"merge:acme/widget#7", "Merge #7", "https://github.com/acme/widget/pull/7", []func(*WorkFacts){
				func(f *WorkFacts) { f.PRs[0] = workPR(PRMerged) }, func(f *WorkFacts) { f.PRs[0] = workPR(PRRunning) },
				func(f *WorkFacts) { f.PRs[0] = workPR(PRUnread); f.PRs[0].Stale = true }},
			WorkReadyToMerge, WorkRuleLayersReady, workClearedMerge},
		{"review", WorkFacts{Operator: "cam", PRs: []WorkPRFact{workPR(PRNeedsReview)}},
			"review:acme/widget#7", "Review #7", "https://github.com/acme/widget/pull/7", []func(*WorkFacts){
				func(f *WorkFacts) { f.PRs[0].ApprovedBy = []string{"Cam"} }, func(f *WorkFacts) { f.PRs[0] = workPR(PRRunning) },
				func(f *WorkFacts) { f.PRs[0] = workPR(PRChangesRequested) }},
			WorkNeedsReview, WorkRuleOnlyReviewLeft, workClearedReview},
		{"bring home", WorkFacts{Away: &WorkAwayFact{HandoffID: "h-1", Worker: "box", View: AwayViewDone, Ended: AwayViewDone}},
			"bring_home:h-1", "Bring home", "/board?highlight_task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Away = nil }, func(f *WorkFacts) { f.Away.View, f.Away.Ended = AwayViewComingBack, "" }},
			WorkNeedsDecision, WorkRuleBringHome, workClearedHome},
		{"cycle", WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, Cycle: "A waits for B, B waits for A", Conditions: []WorkConditionFact{{ID: 4, Label: "#12 to merge"}}},
			"cycle:card", "Break the loop", "/board?highlight_task=card", []func(*WorkFacts){func(f *WorkFacts) { f.Cycle = "" }},
			WorkNeedsDecision, WorkRuleCycle, workClearedCycle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := decisions(tc.facts)
			if len(got) != 1 {
				t.Fatalf("decisions %+v, want one", got)
			}
			d := got[0]
			if d.ID != tc.id || d.Verb != tc.verb || d.Target != tc.target || d.ClearedWhen != tc.clear || d.Reason == "" || d.Since.IsZero() {
				t.Errorf("decision %+v, want %s %q at %s until %s", d, tc.id, tc.verb, tc.target, tc.clear)
			}
			tc.facts.TaskID = "card"
			state := Derive(tc.facts, workNow)
			if state.State != tc.state || state.Rule != tc.rule || state.Lane != WorkLaneNeedsYou {
				t.Errorf("%s by %s in %s", state.State, state.Rule, state.Lane)
			}
			if d.cleared(&tc.facts, workNow) {
				t.Error("cleared while it stands")
			}
			for i, leave := range tc.leaves {
				left := tc.facts
				raw, _ := json.Marshal(tc.facts)
				left = WorkFacts{}
				if err := json.Unmarshal(raw, &left); err != nil {
					t.Fatal(err)
				}
				leave(&left)
				if ids := decisionIDs(left); len(ids) != 0 {
					t.Errorf("way out %d leaves %v", i, ids)
				}
				if !d.cleared(&left, workNow) {
					t.Errorf("way out %d: its predicate does not hold", i)
				}
			}
		})
	}
}

// Choices come with a decision that is one of several acts.
func TestTheChoicesOfADecision(t *testing.T) {
	t.Parallel()
	choices := func(f WorkFacts) string {
		var out []string
		for _, c := range decisions(f)[0].Choices {
			out = append(out, c.ID)
		}
		return strings.Join(out, " ")
	}
	agentAuthored := func(l *WorkLoopFact) { l.AuthorTask, l.RunID = "card", "wr-1" }
	if got := choices(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, agentAuthored)}}); got != "another_pass message end" {
		t.Errorf("a stuck review: %s", got)
	}
	if got := choices(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck)}}); got != "another_pass end" {
		t.Errorf("a person's stuck review: %s", got)
	}
	if got := choices(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, agentAuthored, func(l *WorkLoopFact) { l.HandoffID = "h" })}}); got != "another_pass message" {
		t.Errorf("a handoff's stuck review: %s", got)
	}
	if got := choices(WorkFacts{Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, agentAuthored, stewarded, func(l *WorkLoopFact) { l.ApprovalStands = true })}}); got != "watch_again message end" {
		t.Errorf("a steward stuck at its watch: %s", got)
	}
	if got := choices(WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, Cycle: "x", Conditions: []WorkConditionFact{{ID: 4, Label: "#12 to merge"}, {Label: "worked out"}}}); got != "clear_condition:4" {
		t.Errorf("a loop: %s", got)
	}
}

// A stall's decision leaves with its progress.
func TestAStallsDecisionLeavesWithProgress(t *testing.T) {
	t.Parallel()
	f := WorkFacts{TaskID: "card", Runs: []WorkRunFact{workRun(WorkStepFact{Path: "do", Type: "agent.run", Status: "waiting_agent", Attempt: "wa-1", Agent: &WorkStepAgentFact{TaskID: "card", State: WorkAgentGone, Since: workNow.Add(-time.Hour)}})}}
	state := Derive(f, workNow)
	if state.Decision == nil || state.Decision.Kind != WorkDecideStall || state.Decision.Verb != "Decide" || len(state.Decision.Choices) == 0 || state.Decision.Target != "/workflows/runs/wr-1" {
		t.Fatalf("%+v", state.Decision)
	}
	moved := f
	moved.Runs = []WorkRunFact{workRun(WorkStepFact{Path: "do", Type: "agent.run", Status: "waiting_agent", Attempt: "wa-2", Agent: &WorkStepAgentFact{TaskID: "card", State: WorkAgentRunning, Activity: "working"}})}
	if !state.Decision.cleared(&moved, workNow) || len(decisionIDs(moved)) != 0 {
		t.Error("it stands after its step went on")
	}
}

// A loop stuck on an author that could not be told is the operator's until it
// goes on: that the author's session runs says nothing of whether it can be.
func TestAStuckReviewWaitsUntilTheReconcilerHasItGoOn(t *testing.T) {
	t.Parallel()
	f := WorkFacts{TaskID: "card", Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) {
		l.Reason = reviewAuthorUntold + ofFeedback + " within 10m"
		l.Author = &WorkAuthorFact{TaskID: "card", State: WorkAgentRunning, Activity: "idle"}
	})}}
	d := Derive(f, workNow).Decision
	if d == nil || d.Kind != WorkDecideStuck {
		t.Fatalf("the decision is %+v, want the stuck review's", d)
	}
	f.Loops[0].Phase = ReviewPhaseWaitingForAuthor
	if !d.cleared(&f, workNow) {
		t.Error("it stands after the loop went on")
	}
}

// What is never a decision.
func TestWhatIsNeverADecision(t *testing.T) {
	t.Parallel()
	waitsForReeve := []WorkWaitFact{{Reason: WorkWaitReeve, Thread: "ex-1"}}
	by := func(pr WorkPRFact, author string) WorkPRFact {
		pr.Author = author
		return pr
	}
	auto := workPR(PRReady)
	auto.AutoMerge = true
	queued := workPR(PRReady)
	queued.InMergeQueue = true
	failing := workPR(PRFailing)
	failing.MergeState, failing.Failing = "UNSTABLE", []string{"e2e"}
	waitOn := func(pr string) []WorkConditionFact {
		return []WorkConditionFact{{Predicate: WorkPredicateMerged, Target: "acme/widget#3", On: pr, Label: "#3 to merge", Known: WorkTargetFact{State: "open"}}}
	}
	for name, f := range map[string]WorkFacts{
		"the Reeve could answer":            {Agents: []WorkAgentFact{workAgent("waiting")}, Waits: waitsForReeve},
		"an agent could: it works":          {Agents: []WorkAgentFact{workAgent("working")}, PRs: []WorkPRFact{failing}},
		"an agent could: it is idle":        {Agents: []WorkAgentFact{workAgent("idle")}, PRs: []WorkPRFact{failing}},
		"an agent could: it can be resumed": {Agents: []WorkAgentFact{{Status: "interrupted"}}, PRs: []WorkPRFact{failing}},
		"the steward could":                 {PRs: []WorkPRFact{failing}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)}},
		"a teammate could merge":            {Operator: "cam", PRs: []WorkPRFact{by(workPR(PRReady), "alice")}, Conditions: []WorkConditionFact{{Predicate: WorkPredicateMergedBy, Target: "acme/widget#7", On: "acme/widget#7", Label: "alice to merge #7", Known: WorkTargetFact{State: PRReady}}}},
		"GitHub merges it: auto-merge":      {PRs: []WorkPRFact{auto}},
		"GitHub merges it: its merge queue": {PRs: []WorkPRFact{queued}},
		"CI fails":                          {PRs: []WorkPRFact{workPR(PRFailing)}},
		"CI fails with someone on it":       {PRs: []WorkPRFact{workPR(PRFailing)}, Agents: []WorkAgentFact{workAgent("working")}},
		"conflicts":                         {PRs: []WorkPRFact{workPR(PRConflicts)}, Agents: []WorkAgentFact{workAgent("idle")}},
		"changes requested":                 {PRs: []WorkPRFact{workPR(PRChangesRequested)}, Agents: []WorkAgentFact{workAgent("idle")}},
		"an idle agent":                     {Agents: []WorkAgentFact{workAgent("idle")}},
		"an interrupted agent":              {Agents: []WorkAgentFact{{Status: "interrupted", Activity: "waiting"}}},
		"an agent that has not bound": {Agents: []WorkAgentFact{workAgent("")}, Loops: []WorkLoopFact{workLoop(ReviewPhaseWaitingForAuthor, func(l *WorkLoopFact) {
			l.AuthorAway, l.AwaySince = "agent card has not bound its native endpoint", workNow
		})}},
		"an unmet condition":                 {PRs: []WorkPRFact{workPR(PRReady)}, Conditions: waitOn("")},
		"an unmet condition of the PR":       {PRs: []WorkPRFact{workPR(PRReady)}, Conditions: waitOn("acme/widget#7")},
		"approved at another head":           {PRs: []WorkPRFact{workPR(PRReady)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt("sha-0"))}},
		"for review, approved elsewhere":     {PRs: []WorkPRFact{workPR(PRNeedsReview)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseClean, approvedAt("sha-0"))}},
		"a review the operator cannot give":  {Operator: "cam", PRs: []WorkPRFact{by(workPR(PRNeedsReview), "Cam")}},
		"information: a done note":           {Agents: []WorkAgentFact{workAgent("idle")}, Asks: []WorkAskFact{{Kind: WorkAskOperatorItem, ID: "op-1", Source: "done"}, {Kind: WorkAskOperatorItem, ID: "op-2", Source: "other"}}},
		"information: a finished run":        {Agents: []WorkAgentFact{workAgent("idle")}, Runs: []WorkRunFact{{ID: "wr-1", Status: "failed"}}},
		"another item's stuck review":        {PRs: []WorkPRFact{workPR(PRRunning)}, Loops: []WorkLoopFact{workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) { l.Owner = "other" })}},
		"a paused ready step that is healed": {Runs: []WorkRunFact{workRun(WorkStepFact{Path: "ready", Type: "github.pr.ready", Status: "paused", ErrorCode: "ready_failed", EndedAt: workNow})}},
	} {
		if ids := decisionIDs(f); len(ids) != 0 {
			t.Errorf("%s: %v", name, ids)
		}
		f.TaskID = "card"
		if lane := Derive(f, workNow).Lane; lane == WorkLaneNeedsYou {
			t.Errorf("%s is in Needs you", name)
		}
	}
	if got := Derive(WorkFacts{TaskID: "card", PRs: []WorkPRFact{auto}}, workNow); got.State != WorkLanding || got.Reason != "#7 merges by itself: auto-merge is on" {
		t.Errorf("auto-merge: %s (%s)", got.State, got.Reason)
	}
}

// A pull request that GitHub would merge though a check fails is a merge that
// names what fails, once nobody else can do anything about it. It is never
// ready to merge.
func TestAMergeDespiteFailingChecks(t *testing.T) {
	t.Parallel()
	own := workPR(PRFailing)
	own.MergeState, own.Failing = "UNSTABLE", []string{"e2e"}
	base := failingToo(workPR(PRReady))
	watched := workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)
	for name, f := range map[string]WorkFacts{
		"its own":                         {PRs: []WorkPRFact{own}},
		"its base's":                      {PRs: []WorkPRFact{base}},
		"its base's, its agent idle":      {PRs: []WorkPRFact{base}, Agents: []WorkAgentFact{workAgent("idle")}},
		"its base's, its steward at hand": {PRs: []WorkPRFact{base}, Loops: []WorkLoopFact{watched}},
	} {
		f.TaskID = "card"
		got := Derive(f, workNow)
		if got.State != WorkNeedsDecision || got.Rule != WorkRuleMergeDespite || got.Decision == nil || !strings.HasPrefix(got.Decision.Verb, "Merge #7 despite e2e failing") || !strings.Contains(got.Reason, "e2e failing") {
			t.Errorf("%s: %s by %s (%s), %+v", name, got.State, got.Rule, got.Reason, got.Decision)
		}
	}
	// One that GitHub merges by itself is none, and says nothing of another.
	itself, other := base, workPR(PRReady)
	itself.AutoMerge, other.Number = true, 8
	if f := (WorkFacts{TaskID: "card", PRs: []WorkPRFact{itself, other}}); Derive(f, workNow).Rule == WorkRuleMergeDespite {
		t.Errorf("auto-merge despite a check: %+v", Derive(f, workNow))
	}
	if ids := decisionIDs(WorkFacts{PRs: []WorkPRFact{base}, Agents: []WorkAgentFact{workAgent("working")}}); len(ids) != 0 {
		t.Errorf("its agent works: %v", ids)
	}
}

// One row for each item: what is asked first, then what frees most, then the
// oldest; the rest are beside it.
func TestOneDecisionLeads(t *testing.T) {
	t.Parallel()
	pr := func(number, frees int) WorkPRFact {
		pr := workPR(PRReady)
		pr.Number, pr.Frees = number, frees
		return pr
	}
	if ids := decisionIDs(WorkFacts{PRs: []WorkPRFact{pr(7, 0), pr(8, 2)}}); !slices.Equal(ids, []string{"merge:acme/widget#8", "merge:acme/widget#7"}) {
		t.Errorf("what frees most leads: %v", ids)
	}
	// A stack of its own merges from the bottom.
	bottom, top := pr(7, 0), pr(8, 5)
	bottom.HeadBranch, top.BaseBranch = "one", "one"
	if ids := decisionIDs(WorkFacts{PRs: []WorkPRFact{bottom, top}}); !slices.Equal(ids, []string{"merge:acme/widget#7"}) {
		t.Errorf("the bottom of its stack: %v", ids)
	}
	plan := func(id string, ago time.Duration) WorkPlanFact {
		return WorkPlanFact{ID: id, Status: "proposed", UpdatedAt: workNow.Add(-ago)}
	}
	f := WorkFacts{Agents: []WorkAgentFact{workAgent("working")}, Plans: []WorkPlanFact{plan("p-1", time.Minute), plan("p-2", time.Hour)}}
	if ids := decisionIDs(f); !slices.Equal(ids, []string{"plan:p-2", "plan:p-1"}) {
		t.Errorf("the oldest leads: %v", ids)
	}
	f.Asks = []WorkAskFact{{Kind: WorkAskApproval, ID: "ap-1", Source: ApprovalSourceCredential, Title: "Push", CreatedAt: workNow}}
	if ids := decisionIDs(f); !slices.Equal(ids, []string{"approval:ap-1", "plan:p-2", "plan:p-1"}) {
		t.Errorf("what is asked leads: %v", ids)
	}
	// A new revision of a plan is a decision of its own; a terminal that asks
	// what an approval says is asked once, and one beside a note of what was
	// done is asked.
	f.Agents[0].Activity, f.Asks[0].ExecutionID = "waiting", "ex-1"
	if ids := decisionIDs(f); len(ids) != 3 {
		t.Errorf("asked twice: %v", ids)
	}
	f.Asks[0] = WorkAskFact{Kind: WorkAskOperatorItem, ID: "op-1", Source: "done", ExecutionID: "ex-1"}
	if ids := decisionIDs(f); !slices.Equal(ids, []string{"question:ex-1", "plan:p-2", "plan:p-1"}) {
		t.Errorf("a note hides what the agent asks: %v", ids)
	}
	first := WorkFacts{Agents: []WorkAgentFact{workAgent("idle")}, Plans: []WorkPlanFact{{ID: "p", Status: "proposed", Revision: 2}}, Open: []WorkOpenFact{{ID: "plan:p@1", Since: workNow.Add(-time.Hour)}}}
	if d := decisions(first); len(d) != 1 || d[0].ID != "plan:p@2" || !d[0].Since.Equal(workNow) {
		t.Errorf("a second revision: %+v", d)
	}
}

// Since when it is decidable is kept from when it was first seen.
func TestSinceWhenItIsDecidable(t *testing.T) {
	t.Parallel()
	first := workNow.Add(-3 * time.Hour)
	f := WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}}
	if got := decisions(f)[0].Since; !got.Equal(f.PRs[0].ChangedAt) {
		t.Errorf("since %s", got)
	}
	f.Open = []WorkOpenFact{{ID: "merge:acme/widget#7", Since: first}}
	if got := decisions(f)[0].Since; !got.Equal(first) {
		t.Errorf("since %s, want %s", got, first)
	}
}

// itemsOf30November are the items of the page that was drawn, worked out from
// their facts.
func itemsOf30November(t *testing.T, change func(*WorkFacts)) []WorkItem {
	t.Helper()
	var items []WorkItem
	for _, key := range []string{"AG-11041", "ATD-6", "CE-7", "CE-8", "LEG-730", "LEG-731", "PROP-608", "PROP-629", "ST-5"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "work_items", key+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var facts WorkFacts
		if err := json.Unmarshal(raw, &facts); err != nil {
			t.Fatal(err)
		}
		if change != nil {
			change(&facts)
		}
		item := WorkItem{TaskID: key, Key: key, Title: facts.Card.Title, WorkState: Derive(facts, workNow), Behind: behindSources(facts.Sources(workNow, WorkBudgets{}))}
		items = append(items, item)
	}
	addUnblocks(items)
	return items
}

// Page 1 of the design: four rows, in this order.
func TestTheRowsOf30November(t *testing.T) {
	t.Parallel()
	rows := needsYou(itemsOf30November(t, nil))
	if want := []string{"LEG-731", "PROP-629", "AG-11041", "ATD-6"}; !slices.Equal(rows.Items, want) || len(rows.MayNeedYou) != 0 || rows.Min != 4 || rows.Max != 4 {
		t.Fatalf("rows %+v, want %v", rows, want)
	}
	var verbs []string
	for _, item := range itemsOf30November(t, nil) {
		if item.Decision != nil {
			verbs = append(verbs, item.Key+" "+item.Decision.Verb)
		}
	}
	if want := []string{"AG-11041 Review #2170", "ATD-6 Review #2202", "LEG-731 Merge #511", "PROP-629 Decide"}; !slices.Equal(verbs, want) {
		t.Errorf("verbs %v, want %v", verbs, want)
	}
}

// GitHub past its budget: what rests on it is last known, unranked, and the
// count is a range.
func TestTheRowsWithGitHubBehind(t *testing.T) {
	t.Parallel()
	items := itemsOf30November(t, func(f *WorkFacts) {
		for i := range f.PRs {
			f.PRs[i].ReadAt = workNow.Add(-24 * time.Minute)
		}
	})
	rows := needsYou(items)
	if !slices.Equal(rows.Items, []string{"PROP-629"}) || !slices.Equal(rows.MayNeedYou, []string{"AG-11041", "ATD-6", "LEG-731"}) || rows.Min != 1 || rows.Max != 4 {
		t.Fatalf("rows %+v", rows)
	}
	for _, item := range items {
		if item.Decision != nil && item.lastKnown() != (item.Key != "PROP-629") {
			t.Errorf("%s last known: %v", item.Key, item.lastKnown())
		}
	}
}

// A card away on a worker has the worker's decisions; one the worker asks for
// without any this Legato can read is taken there.
func TestTheDecisionsOfACardAwayOnAWorker(t *testing.T) {
	t.Parallel()
	merge := WorkDecision{ID: "merge:acme/widget#7", Kind: WorkDecideMerge, Verb: "Merge #7", Target: "https://github.com/acme/widget/pull/7", ClearedWhen: workClearedMerge, Since: workNow}
	says := func(view, state string, d *WorkDecision) WorkFacts {
		ended := ""
		if view == AwayViewDone {
			ended = view
		}
		return WorkFacts{TaskID: "card", Away: &WorkAwayFact{HandoffID: "h-1", Worker: "box", View: view, Ended: ended, Work: &WorkerWork{WorkState: WorkState{State: state, Rule: "r", Reason: "why", Decision: d}}}}
	}
	question := WorkDecision{ID: "question:op-1", Kind: WorkDecideQuestion, Verb: "Answer", Target: "/agents", ClearedWhen: workClearedAnswered, Since: workNow}
	plan := WorkDecision{ID: "plan:p@1", Kind: WorkDecidePlan, Verb: "Open plan", Target: "/plans/p", ClearedWhen: workClearedVerdict, Since: workNow}
	with := func(f WorkFacts, also ...WorkDecision) WorkFacts {
		f.Away.Work.Also = also
		return f
	}
	for name, tc := range map[string]struct {
		facts WorkFacts
		state string
		want  []string
	}{
		"its own, with more":             {with(says(AwayViewIdle, WorkNeedsDecision, &question), plan, merge), WorkNeedsDecision, []string{"question:op-1", "merge:acme/widget#7", "plan:p@1"}},
		"another leads here":             {with(says(AwayViewIdle, WorkNeedsDecision, &plan), question), WorkNeedsDecision, []string{"question:op-1", "plan:p@1"}},
		"its own":                        {says(AwayViewIdle, WorkReadyToMerge, &merge), WorkReadyToMerge, []string{"merge:acme/widget#7"}},
		"its own, and done there":        {says(AwayViewDone, WorkReadyToMerge, &merge), WorkNeedsDecision, []string{"bring_home:h-1", "merge:acme/widget#7"}},
		"an older worker's":              {says(AwayViewNeedsYou, WorkNeedsDecision, nil), WorkNeedsDecision, []string{"away:h-1"}},
		"one with a kind it cannot read": {says(AwayViewIdle, WorkNeedsDecision, &WorkDecision{ID: "x:1", Kind: "x", Verb: "X", Target: "/", ClearedWhen: "x"}), WorkNeedsDecision, []string{"away:h-1"}},
		"none: it builds":                {says(AwayViewWorking, WorkBuilding, &merge), WorkBuilding, nil},
	} {
		got := Derive(tc.facts, workNow)
		if ids := decisionIDs(tc.facts); got.State != tc.state || strings.Join(ids, " ") != strings.Join(tc.want, " ") {
			t.Errorf("%s: %s with %v, want %s with %v", name, got.State, ids, tc.state, tc.want)
		}
	}
}

// What likely needs the operator next: what lands first, then what is
// furthest through review, then what has waited longest.
func TestTheNextLikelyDecision(t *testing.T) {
	t.Parallel()
	item := func(key, state, rule string, pass int, ago time.Duration) WorkItem {
		return WorkItem{TaskID: "t-" + key, Key: key, WorkState: WorkState{State: state, Lane: workLanes[state], Rule: rule, Pass: pass, LastProgressAt: workNow.Add(-ago)}}
	}
	landing, merges := item("A-1", WorkLanding, WorkRuleApproved, 0, time.Minute), item("A-2", WorkLanding, WorkRuleMergesItself, 0, time.Hour)
	first, second := item("A-3", WorkInReview, WorkRuleLoopOpen, 1, time.Hour), item("A-4", WorkInReview, WorkRuleLoopOpen, 2, time.Minute)
	building := item("A-5", WorkBuilding, WorkRuleAgentRunning, 0, time.Hour)
	for name, tc := range map[string]struct {
		items []WorkItem
		want  *WorkNext
	}{
		"nothing":   {nil, nil},
		"building":  {[]WorkItem{building, merges}, nil},
		"in review": {[]WorkItem{building, first, second}, &WorkNext{TaskID: "t-A-4", Key: "A-4", Text: "merge A-4, after review pass 2"}},
		"landing":   {[]WorkItem{first, second, merges, landing}, &WorkNext{TaskID: "t-A-1", Key: "A-1", Text: "merge A-1, once it is ready"}},
		"no pass":   {[]WorkItem{item("A-6", WorkInReview, WorkRuleLoopOpen, 0, 0)}, &WorkNext{TaskID: "t-A-6", Key: "A-6", Text: "merge A-6, after its review"}},
	} {
		got := needsYou(tc.items).Next
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// What a decision's choices, or its one act, are taken on: the step that waits,
// the request that is asked.
func TestWhatADecisionIsTakenOn(t *testing.T) {
	t.Parallel()
	loop := workLoop(ReviewPhaseStuck, func(l *WorkLoopFact) { l.RunID = "wr-1" })
	for name, tc := range map[string]struct {
		facts WorkFacts
		want  WorkActOn
	}{
		"a gate":      {WorkFacts{Runs: []WorkRunFact{workRun(WorkStepFact{Path: "ask", Type: "gate", Status: "waiting"})}}, WorkActOn{RunID: "wr-1", Step: "ask"}},
		"a loop":      {WorkFacts{Loops: []WorkLoopFact{loop}, Runs: []WorkRunFact{workRun(WorkStepFact{Path: "steward", Type: ReviewWaitStepType, Status: "waiting"})}}, WorkActOn{LoopID: "rl-1", RunID: "wr-1", Step: "steward"}},
		"one no step": {WorkFacts{Loops: []WorkLoopFact{loop}, Runs: []WorkRunFact{workRun(WorkStepFact{Path: "fix", Type: "agent.run", Status: "waiting"})}}, WorkActOn{LoopID: "rl-1"}},
		"a question":  {WorkFacts{Asks: []WorkAskFact{{Kind: WorkAskApproval, Source: ApprovalSourceAgentQuestion, ID: "ap-1"}}, Agents: []WorkAgentFact{workAgent("working")}}, WorkActOn{ID: "ap-1"}},
		"a merge":     {WorkFacts{PRs: []WorkPRFact{workPR(PRReady)}}, WorkActOn{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := decisions(tc.facts)
			if len(got) != 1 || got[0].On != tc.want {
				t.Errorf("%+v, want on %+v", got, tc.want)
			}
		})
	}
}

// A question the Reeve did not answer in time is the operator's, until it is
// answered, the agent works again or it asks the operator itself. One the
// Reeve has is the Reeve's. Only a question opens a wait (LEG-1026), so a
// report never puts the item in Needs you.
func TestAQuestionTheReeveDidNotAnswer(t *testing.T) {
	t.Parallel()
	facts := func(wait, activity, glance string) WorkFacts {
		agent := workAgent(activity)
		agent.ExecutionID, agent.Glance = "ex-1", glance
		return WorkFacts{TaskID: "card", Agents: []WorkAgentFact{agent}, Waits: []WorkWaitFact{{Reason: WorkWaitReeve, Thread: "ex-1", Detail: wait}}}
	}
	unanswered := facts(ReeveWaitUnanswered, "", GlanceNeedsYou)
	got := Derive(unanswered, workNow)
	if got.State != WorkNeedsDecision || got.Rule != WorkRuleAgentAsks || got.Decision == nil || got.Decision.ID != "question:ex-1" ||
		got.Decision.On.TaskID == "" || !strings.HasSuffix(got.Reason, "asked the Reeve a question it has not answered") {
		t.Fatalf("unanswered: %+v", got)
	}
	if got := Derive(facts(ReeveWaitUnanswered, "waiting", GlanceNeedsYou), workNow); got.Decision == nil {
		t.Errorf("unanswered at its prompt: %+v", got)
	}
	asks := facts(ReeveWaitUnanswered, "", GlanceNeedsYou)
	asks.Asks = []WorkAskFact{{ID: "op-1", Kind: WorkAskOperatorItem, Source: "question", ExecutionID: "ex-1"}}
	if got := Derive(asks, workNow); got.Decision == nil || got.Decision.ID != "question:op-1" || len(got.Also) != 0 {
		t.Errorf("asked of the operator too: %+v", got)
	}
	answered := facts(ReeveWaitUnanswered, "", GlanceNeedsYou)
	answered.Waits = nil
	for name, f := range map[string]WorkFacts{
		"the Reeve has it": facts(ReeveWaitOpen, "", GlanceWorking), "it works again": facts(ReeveWaitUnanswered, "working", GlanceWorking),
		"a finished report": facts(ReeveWaitUnanswered, "", GlanceFinished), "answered": answered,
	} {
		if got := Derive(f, workNow); got.Decision != nil {
			t.Errorf("%s: %+v", name, got.Decision)
		}
	}
	// A review brief whose gate waits still shows beside it (LEG-787: a
	// Reeve wait once hid the brief).
	gated := facts(ReeveWaitUnanswered, "", GlanceNeedsYou)
	gated.Briefs = []WorkBriefFact{{ID: "rb-1", LoopID: "rl-1", State: BriefReady, Pending: 1, HoldsGate: true}}
	got = Derive(gated, workNow)
	kinds := []string{}
	if got.Decision != nil {
		kinds = append(kinds, got.Decision.Kind)
	}
	for _, also := range got.Also {
		kinds = append(kinds, also.Kind)
	}
	if !slices.Contains(kinds, WorkDecideBrief) || !slices.Contains(kinds, WorkDecideQuestion) {
		t.Errorf("brief gate beside an unanswered question: %+v", got)
	}
}
