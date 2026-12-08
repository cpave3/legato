package service

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Decisions (LEG-742): the only way into Needs you. A decision is one act
// that only the operator can take, with one button, where it opens, and a
// named predicate over the facts that clears it: one without any of these
// cannot be made. Pure, as Derive is (work_state.go): each is offered from
// the facts, and stands until its predicate holds.

// The kinds of decision. A decision's ID is its kind and its thread.
const (
	WorkDecidePlan       = "plan"
	WorkDecideQuestion   = "question"
	WorkDecideApproval   = "approval"
	WorkDecideBrief      = "brief"
	WorkDecideGate       = "gate"
	WorkDecideManualStep = "manual_step"
	WorkDecideStuck      = "stuck_review"
	WorkDecideMerge      = "merge"
	WorkDecideReview     = "review"
	WorkDecideBringHome  = "bring_home"
	WorkDecideStall      = "stall"
	WorkDecideCycle      = "cycle"
	// WorkDecideAway is a card away on a worker that asks for the operator
	// without a decision this Legato can read: it is taken there.
	WorkDecideAway = "away"
)

// What clears a decision (WorkDecision.ClearedWhen).
const (
	workClearedVerdict  = "plan_verdict"
	workClearedAnswered = "answered"
	workClearedDecided  = "decided"
	workClearedBrief    = "brief_worked_through"
	workClearedSettled  = "step_settled"
	workClearedUnstuck  = "review_not_stuck"
	workClearedMerge    = "merged_or_not_ready"
	workClearedReview   = "reviewed_or_not_needed"
	workClearedHome     = "handoff_closed"
	workClearedProgress = "progress"
	workClearedCycle    = "loop_broken"
	workClearedAway     = "worker_moved_on"
)

// WorkDecision is the act only the operator can take.
type WorkDecision struct {
	// ID is the kind and the thread (merge:acme/widget#12): stable while the
	// decision stands.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Verb is the button's words, Target where it opens: an address of
	// Legato's web UI, or of GitHub.
	Verb   string `json:"verb"`
	Target string `json:"target"`
	Reason string `json:"reason,omitempty"`
	// Since is since when it can be decided.
	Since time.Time `json:"since,omitzero"`
	// ClearedWhen names the predicate that clears it.
	ClearedWhen string `json:"cleared_when"`
	// Choices are the acts of one that is more than one (Decide).
	Choices []WorkAction `json:"choices,omitempty"`
	// Run is the live run it is of, and that run's step: the run's page shows
	// it. Nil for one that is no run's.
	Run *WorkDecisionRun `json:"run,omitempty"`
	// On is what its choices, or its one act, are taken on: a step of a run, a
	// review loop, an agent, a request. Zero where it is only opened.
	On WorkActOn `json:"on,omitzero"`
	// GitHub says it rests on what GitHub was read to say.
	GitHub bool `json:"github,omitempty"`
	// Unblocks are what waits for its item, as it is served; LastKnown says
	// it rests on a source past its budget.
	Unblocks  *WorkUnblocks `json:"unblocks,omitempty"`
	LastKnown bool          `json:"last_known,omitempty"`
	// Waiting is what the operator pressed of it that the truth has not caught
	// up with, as it is served.
	Waiting *WorkWaiting `json:"waiting,omitempty"`
}

// WorkDecisionRun names a run, and a step of it by its path ("" for none
// that can be told).
type WorkDecisionRun struct {
	ID   string `json:"id"`
	Step string `json:"step,omitempty"`
}

// workCleared are the predicates. Each says whether a decision's thread no
// longer waits for the operator.
var workCleared = map[string]func(*WorkFacts, *WorkDecision, time.Time) bool{
	workClearedVerdict: planHasVerdict, workClearedAnswered: isAnswered, workClearedDecided: isAnswered, workClearedBrief: briefDone,
	workClearedSettled: stepSettled, workClearedUnstuck: reviewUnstuck, workClearedMerge: mergeGone, workClearedReview: reviewGone,
	workClearedHome: isHome, workClearedProgress: stallMoved, workClearedCycle: cycleBroken, workClearedAway: workerMovedOn,
}

// newWorkDecision is a decision, refused without a verb, a target, a thread,
// or a predicate that is known: what has no way out cannot be made.
func newWorkDecision(d WorkDecision) (*WorkDecision, error) {
	switch {
	case d.Kind == "" || d.thread() == "":
		return nil, fmt.Errorf("decision %q is of no thread", d.ID)
	case strings.TrimSpace(d.Verb) == "":
		return nil, fmt.Errorf("decision %s has no verb", d.ID)
	case strings.TrimSpace(d.Target) == "":
		return nil, fmt.Errorf("decision %s has no target", d.ID)
	case workCleared[d.ClearedWhen] == nil:
		return nil, fmt.Errorf("decision %s is cleared by no known predicate (%q)", d.ID, d.ClearedWhen)
	}
	return &d, nil
}

// thread is the thread a decision is of, "" for an ID that is not its kind's.
func (d *WorkDecision) thread() string {
	thread, of := strings.CutPrefix(d.ID, d.Kind+":")
	if !of {
		return ""
	}
	return thread
}

func (d *WorkDecision) cleared(f *WorkFacts, now time.Time) bool {
	return workCleared[d.ClearedWhen](f, d, now)
}

// workOffer is a decision with the state its item is in when it leads.
type workOffer struct {
	decision WorkDecision
	state    *WorkState
}

// WorkOpenFact is a decision the item had when it was last worked out, and
// since when it can be decided.
type WorkOpenFact struct {
	ID    string    `json:"id"`
	Since time.Time `json:"since"`
}

// workNeedsYou is an item with a decision: the one that leads, and the rest
// beside it.
func workNeedsYou(f *WorkFacts, now time.Time) *WorkState {
	return f.led(f.offers(now))
}

// led is the state of an item with these decisions, nil for none.
func (f *WorkFacts) led(offers []workOffer) *WorkState {
	if len(offers) == 0 {
		return nil
	}
	slices.SortStableFunc(offers, func(a, b workOffer) int { return f.compareOffers(&a.decision, &b.decision) })
	state := *offers[0].state
	state.Decision, state.Also = &offers[0].decision, nil
	for _, o := range offers[1:] {
		state.Also = append(state.Also, o.decision)
	}
	return &state
}

// compareOffers puts what is asked first, then what frees most, then the
// oldest.
func (f *WorkFacts) compareOffers(a, b *WorkDecision) int {
	for _, by := range []int{a.asked() - b.asked(), f.frees(b) - f.frees(a), a.Since.Compare(b.Since)} {
		if by != 0 {
			return by
		}
	}
	return strings.Compare(a.ID, b.ID)
}

// asked is 0 of a question or an approval, 1 of another.
func (d *WorkDecision) asked() int {
	if d.Kind == WorkDecideQuestion || d.Kind == WorkDecideApproval {
		return 0
	}
	return 1
}

// frees is how many items wait for what a decision is of: the merge of one of
// several pull requests frees what waits for that merge, any other all that
// waits for the item.
func (f *WorkFacts) frees(d *WorkDecision) int {
	if (d.Kind == WorkDecideMerge || d.Kind == WorkDecideReview) && len(f.openPRs()) > 1 {
		if pr := f.prNamed(d.thread()); pr != nil {
			return pr.Frees
		}
	}
	return f.Frees
}

// offers are the decisions of the item that stand.
func (f *WorkFacts) offers(now time.Time) []workOffer {
	var out []workOffer
	for _, of := range []func(time.Time) []workOffer{f.offerAsks, f.offerAgents, f.offerPlans, f.offerSteps, f.offerBriefs, f.offerReviews, f.offerCycle, f.offerMerges, f.offerReviewing, f.offerStalls} {
		for _, o := range of(now) {
			if d := f.admit(o.decision, now); d != nil {
				o.decision = *d
				out = append(out, o)
			}
		}
	}
	return out
}

// admit makes a decision, since when it was first seen, nil for one whose
// predicate holds.
func (f *WorkFacts) admit(d WorkDecision, now time.Time) *WorkDecision {
	made, err := newWorkDecision(d)
	if err != nil || made.cleared(f, now) {
		return nil
	}
	if made.Run == nil {
		made.Run = f.runOf(made)
	}
	for _, open := range f.Open {
		if open.ID == made.ID {
			made.Since = open.Since
		}
	}
	if made.Since.IsZero() {
		made.Since = now.UTC()
	}
	return made
}

// runOf is the live run a decision is of, by its thread: nil for none.
func (f *WorkFacts) runOf(d *WorkDecision) *WorkDecisionRun {
	execution := f.executionOf(d)
	if run := f.stepOf(d, execution); run != nil {
		return run
	}
	for _, brief := range f.Briefs {
		if d.Kind == WorkDecideBrief && brief.ID == d.thread() {
			return f.runOfLoop(brief.LoopID)
		}
	}
	for _, agent := range f.Agents {
		// One kept after its run ended asks of itself.
		if execution != "" && agent.ExecutionID == execution && f.runsNow(agent.RunID) {
			return &WorkDecisionRun{ID: agent.RunID}
		}
	}
	return nil
}

// runsNow says a run of the item is live.
func (f *WorkFacts) runsNow(id string) bool {
	return slices.ContainsFunc(f.Runs, func(run WorkRunFact) bool { return run.ID == id && run.Live })
}

// executionOf is the agent a decision is of, by what it asks, by its plan or
// by itself: "" for none.
func (f *WorkFacts) executionOf(d *WorkDecision) string {
	for _, ask := range f.Asks {
		if ask.ID == d.thread() {
			return ask.ExecutionID
		}
	}
	for _, agent := range f.Agents {
		if agent.ExecutionID == d.thread() {
			return agent.ExecutionID
		}
	}
	for _, plan := range f.Plans {
		if d.Kind == WorkDecidePlan && plan.thread() == d.thread() {
			return plan.ExecutionID
		}
	}
	return ""
}

// stepOf is the step of a live run that waits for a decision, nil for none.
func (f *WorkFacts) stepOf(d *WorkDecision, execution string) *WorkDecisionRun {
	for i := range f.Runs {
		for j := range f.Runs[i].Steps {
			step := &f.Runs[i].Steps[j]
			if f.Runs[i].Live && step.isOf(d, execution) {
				return &WorkDecisionRun{ID: f.Runs[i].ID, Step: step.Path}
			}
		}
	}
	return nil
}

// isOf says a step waits for the agent a decision is of, or for the merge it
// is of.
func (step *WorkStepFact) isOf(d *WorkDecision, execution string) bool {
	if execution != "" && step.Agent != nil && step.Agent.ExecutionID == execution {
		return true
	}
	return (d.Kind == WorkDecideMerge || d.Kind == WorkDecideReview) && step.PR != "" && strings.EqualFold(step.PR, d.thread())
}

// runOfLoop is the run whose loop this is, at the step that waits on it.
func (f *WorkFacts) runOfLoop(loopID string) *WorkDecisionRun {
	for _, loop := range f.Loops {
		if loop.ID != loopID || loop.RunID == "" {
			continue
		}
		run := &WorkDecisionRun{ID: loop.RunID}
		for i := range f.Runs {
			if f.Runs[i].ID == loop.RunID {
				run.Step = f.Runs[i].waitingOnLoop()
			}
		}
		return run
	}
	return nil
}

// waitingOnLoop is the path of a run's step that waits on its review loop.
func (run *WorkRunFact) waitingOnLoop() string {
	for i := range run.Steps {
		if run.Steps[i].OnLoop {
			return run.Steps[i].Path
		}
	}
	return ""
}

// offer is a decision that makes its item needs_decision by a rule.
func offer(rule string, d WorkDecision) workOffer {
	return workOffer{decision: d, state: inWorkState(WorkNeedsDecision, rule, "%s", d.Reason)}
}

// Where decisions open.
func onBoard(taskID string) string { return "/board?highlight_task=" + taskID }

func onAgent(taskID string) string { return "/agents?task=" + taskID }

func onRun(runID string) string { return "/workflows/runs/" + runID }

// address is where a pull request is.
func (pr *WorkPRFact) address() string {
	return nameOr(pr.URL, fmt.Sprintf("https://github.com/%s/pull/%d", pr.Repo, pr.Number))
}

// offerAsks are the questions and approvals that wait, and what an agent asks
// the operator to do. What it only says is information.
func (f *WorkFacts) offerAsks(time.Time) []workOffer {
	var out []workOffer
	for _, ask := range f.Asks {
		d := WorkDecision{Verb: "Answer", Since: ask.CreatedAt, Target: "/agents?approval=" + ask.ID, ClearedWhen: workClearedAnswered, On: WorkActOn{ID: ask.ID}}
		switch {
		case ask.Kind == WorkAskOperatorItem && ask.Source == "question":
			d.Kind, d.Reason, d.Target = WorkDecideQuestion, "Asks you: "+ask.Title, onAgent(f.TaskID)
		case ask.Kind == WorkAskOperatorItem && ask.Source == "action":
			d.Kind, d.Reason, d.Target, d.Verb = WorkDecideQuestion, "Asks you to: "+ask.Title, onAgent(f.TaskID), "Open request"
		case ask.Kind == WorkAskApproval && ask.Source == ApprovalSourceAgentQuestion:
			d.Kind, d.Reason = WorkDecideQuestion, "The agent asks: "+ask.Title
		case ask.Kind == WorkAskApproval:
			d.Kind, d.Reason, d.ClearedWhen = WorkDecideApproval, "Waits for your approval: "+ask.Title, workClearedDecided
		default:
			continue
		}
		d.ID = d.Kind + ":" + ask.ID
		rule := WorkRuleQuestion
		if d.Kind == WorkDecideApproval {
			rule = WorkRuleApproval
		}
		out = append(out, offer(rule, d))
	}
	return out
}

// isAnswered says nobody asks what a decision answers any more.
func isAnswered(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	asked := slices.ContainsFunc(f.Asks, func(ask WorkAskFact) bool { return ask.ID == d.thread() })
	waits := slices.ContainsFunc(f.Agents, func(agent WorkAgentFact) bool {
		return agent.ExecutionID == d.thread() && (f.asksInTerminal(&agent) || f.unanswered(&agent))
	})
	return !asked && !waits
}

// asksInTerminal says an agent waits at its own prompt for the operator: what
// it asks is not asked of them already, and not of the Reeve.
func (f *WorkFacts) asksInTerminal(agent *WorkAgentFact) bool {
	return agent.running() && agent.Activity == "waiting" &&
		!f.askedBy(agent) && !slices.ContainsFunc(f.Waits, func(wait WorkWaitFact) bool { return wait.onReeve(agent) })
}

// askedBy says something an agent asks has a record of its own.
func (f *WorkFacts) askedBy(agent *WorkAgentFact) bool {
	return slices.ContainsFunc(f.Asks, func(ask WorkAskFact) bool {
		return ask.asks() && ask.ExecutionID != "" && ask.ExecutionID == agent.ExecutionID
	})
}

// onReeve says an agent waits on the Reeve's answer.
func (wait *WorkWaitFact) onReeve(agent *WorkAgentFact) bool {
	return wait.Reason == WorkWaitReeve && wait.Thread == agent.ExecutionID
}

// unanswered says an agent asked the Reeve, which has not answered in time or
// cannot: the question is the operator's. Not of one that works again, has
// finished, or asks the operator itself.
func (f *WorkFacts) unanswered(agent *WorkAgentFact) bool {
	stopped := agent.Activity == "" || agent.Activity == "waiting"
	return agent.running() && stopped && agent.Glance == GlanceNeedsYou && !f.askedBy(agent) &&
		slices.ContainsFunc(f.Waits, func(wait WorkWaitFact) bool { return wait.onReeve(agent) && wait.Detail == ReeveWaitUnanswered })
}

// asks says something is asked of the operator, not only said.
func (ask *WorkAskFact) asks() bool {
	return ask.Kind == WorkAskApproval || slices.Contains([]string{"question", "action"}, ask.Source)
}

// offerAgents are the agents that wait at their own prompt, and those whose
// question the Reeve did not answer.
func (f *WorkFacts) offerAgents(time.Time) []workOffer {
	var out []workOffer
	for i := range f.Agents {
		agent := &f.Agents[i]
		reason := agent.name() + " waits for your answer"
		if f.unanswered(agent) {
			reason = agent.name() + " asked the Reeve a question it has not answered"
		}
		out = append(out, offer(WorkRuleAgentAsks, WorkDecision{ID: WorkDecideQuestion + ":" + agent.ExecutionID, Kind: WorkDecideQuestion, Verb: "Answer",
			Target: onAgent(agent.TaskID), Reason: reason, Since: agent.ActivityAt, ClearedWhen: workClearedAnswered,
			On: WorkActOn{TaskID: agent.TaskID, Slot: agent.Slot}}))
	}
	return out
}

// offerPlans are the plans that wait for a verdict.
func (f *WorkFacts) offerPlans(time.Time) []workOffer {
	var out []workOffer
	for _, plan := range f.Plans {
		if plan.Gated {
			// A waiting gate is its decision (LEG-780).
			continue
		}
		target, verb, reason := "/plans/"+plan.ID, "Open plan", fmt.Sprintf("The plan %q waits for your verdict", plan.Title)
		switch {
		case plan.Swarm:
			target = onBoard(f.TaskID)
		case plan.Design:
			target, verb, reason = "/designs/"+strings.TrimPrefix(plan.ID, WorkDesignPrefix), "Open design", fmt.Sprintf("The design %q waits for your verdict", plan.Title)
		}
		out = append(out, offer(WorkRulePlan, WorkDecision{ID: WorkDecidePlan + ":" + plan.thread(), Kind: WorkDecidePlan, Verb: verb, Target: target,
			Reason: reason, Since: plan.UpdatedAt, ClearedWhen: workClearedVerdict}))
	}
	return out
}

// WorkDesignPrefix starts the ID of a design among a card's plans.
const WorkDesignPrefix = "design:"

// thread names a plan at its revision: a verdict is on that one.
func (plan *WorkPlanFact) thread() string {
	if plan.Revision == 0 {
		return plan.ID
	}
	return fmt.Sprintf("%s@%d", plan.ID, plan.Revision)
}

func planHasVerdict(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	return !slices.ContainsFunc(f.Plans, func(plan WorkPlanFact) bool { return plan.thread() == d.thread() && plan.Status == "proposed" })
}

// offerSteps are the gates, and the manual steps, of live runs.
func (f *WorkFacts) offerSteps(time.Time) []workOffer {
	var out []workOffer
	for i := range f.Runs {
		run := &f.Runs[i]
		for j := range run.Steps {
			step := &run.Steps[j]
			d := WorkDecision{Kind: WorkDecideManualStep, Verb: step.name(), Target: onRun(run.ID), Since: step.StartedAt, ClearedWhen: workClearedSettled,
				On: WorkActOn{RunID: run.ID, Step: step.Path}, Reason: run.name() + " waits for you to start " + step.name()}
			rule := WorkRuleManualStep
			if step.Type == "gate" {
				d.Kind, rule = WorkDecideGate, WorkRuleGate
				d.Reason = run.name() + " asks you to choose: " + step.name()
			}
			d.ID, d.Run = d.Kind+":"+run.ID+":"+step.Path, &WorkDecisionRun{ID: run.ID, Step: step.Path}
			out = append(out, offer(rule, d))
		}
	}
	return out
}

// stepSettled says a step does not wait for the operator: it is settled, or
// moot, or waits for its agent.
func stepSettled(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	for i := range f.Runs {
		run := &f.Runs[i]
		for j := range run.Steps {
			if step := &run.Steps[j]; run.Live && d.thread() == run.ID+":"+step.Path {
				return !step.waitsForOperator(d.Kind)
			}
		}
	}
	return true
}

func (step *WorkStepFact) waitsForOperator(kind string) bool {
	if step.Moot {
		return false
	}
	if kind == WorkDecideGate {
		return step.Type == "gate" && step.Status == "waiting"
	}
	return step.Status == "waiting_manual" && !step.WaitsForAgent
}

// offerBriefs are the review briefs with things the operator has not worked
// through, whether or not their loop's gate waits for that.
func (f *WorkFacts) offerBriefs(time.Time) []workOffer {
	var out []workOffer
	for i := range f.Briefs {
		brief := &f.Briefs[i]
		reason := "The review brief has " + counted(brief.Pending, "thing") + " for you"
		if brief.HoldsGate {
			reason = "The review waits for you to work through its brief: " + counted(brief.Pending, "thing")
		}
		out = append(out, offer(WorkRuleBrief, WorkDecision{ID: WorkDecideBrief + ":" + brief.ID, Kind: WorkDecideBrief, Verb: "Work through brief",
			Target: "/review/brief/" + brief.LoopID, Reason: reason, Since: brief.EndedAt, ClearedWhen: workClearedBrief}))
	}
	return out
}

// briefDone says a brief is stale, or every item of it has an outcome and no
// gate waits for it. One taken out of the review queue waits only where the
// gate does.
func briefDone(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	return !slices.ContainsFunc(f.Briefs, func(brief WorkBriefFact) bool {
		openItems := brief.Pending > 0 && !brief.Dismissed
		return brief.ID == d.thread() && brief.State == BriefReady && (brief.HoldsGate || openItems)
	})
}

// asked says something is asked of the operator, whether or not anything of
// the item still runs: a question or an approval, a plan's verdict, or a brief
// whose gate waits.
func (f *WorkFacts) asked(now time.Time) bool {
	for _, o := range slices.Concat(f.offerAsks(now), f.offerPlans(now), f.offerBriefs(now)) {
		if f.admit(o.decision, now) != nil && (o.decision.Kind != WorkDecideBrief || f.gateWaitsOn(o.decision.thread())) {
			return true
		}
	}
	return false
}

// gateWaitsOn says a loop's gate waits for a brief.
func (f *WorkFacts) gateWaitsOn(briefID string) bool {
	return slices.ContainsFunc(f.Briefs, func(brief WorkBriefFact) bool { return brief.ID == briefID && brief.HoldsGate })
}

// offerReviews are the item's own review loops that stopped until the
// operator chooses.
func (f *WorkFacts) offerReviews(time.Time) []workOffer {
	var out []workOffer
	for i := range f.Loops {
		loop := &f.Loops[i]
		target := onBoard(f.TaskID)
		if loop.RunID != "" {
			target = onRun(loop.RunID)
		}
		o := offer(WorkRuleStuckLoop, WorkDecision{ID: WorkDecideStuck + ":" + loop.ID, Kind: WorkDecideStuck, Verb: "Decide", Target: target,
			Reason: "The review stopped: " + nameOr(loop.Reason, "choose how it goes on"), Since: loop.stoppedAt(), ClearedWhen: workClearedUnstuck, Choices: loop.choices(), On: f.loopOn(loop), Run: f.runOfLoop(loop.ID)})
		o.state.Pass = loop.passAt()
		out = append(out, o)
	}
	return out
}

// loopOn is what a loop's acts are taken on: the step of its run that waits
// for it, none while no step does.
func (f *WorkFacts) loopOn(loop *WorkLoopFact) WorkActOn {
	on := WorkActOn{LoopID: loop.ID}
	for i := range f.Runs {
		for j := range f.Runs[i].Steps {
			step := &f.Runs[i].Steps[j]
			if loop.RunID != "" && f.Runs[i].ID == loop.RunID && step.Status == "waiting" && reviewWaitingSteps[step.Type] {
				on.RunID, on.Step = loop.RunID, step.Path
			}
		}
	}
	return on
}

// stoppedAt is when a loop's last pass ended.
func (loop *WorkLoopFact) stoppedAt() time.Time {
	var at time.Time
	for _, pass := range loop.Passes {
		if pass.EndedAt.After(at) {
			at = pass.EndedAt
		}
	}
	return at
}

// workLoopActs are a loop's acts in words.
var workLoopActs = map[string]string{
	ReviewLoopActionAnotherPass: "Run another pass", ReviewLoopActionMessage: "Message the author", ReviewLoopActionEnd: "End the review",
	ReviewLoopActionStopWatching: "Stop watching", ReviewLoopActionWatchAgain: "Watch again",
}

// choices are the acts a loop takes now, with their words.
func (loop *WorkLoopFact) choices() []WorkAction {
	var out []WorkAction
	for _, id := range loop.takes() {
		out = append(out, WorkAction{ID: id, Label: workLoopActs[id]})
	}
	return out
}

// takes are the operator's actions a loop takes now, on its run's page
// (loopActions) and here: a stuck loop's Another pass (a steward stuck at its
// watch: Watch again), Message the author and End (a handoff's ends with its
// handoff); a steward's Stop watching or Watch again, and End; a loop waiting
// for its author, Another pass and Message the author.
func (loop *WorkLoopFact) takes() []string {
	switch {
	case loop.Phase == ReviewPhaseStuck && loop.Stewarding && loop.ApprovalStands:
		return loop.takesOf(ReviewLoopActionWatchAgain, ReviewLoopActionEnd)
	case loop.Phase == ReviewPhaseStuck:
		return loop.takesOf(ReviewLoopActionAnotherPass, ReviewLoopActionEnd)
	case loop.Stewarding && loop.Held:
		return []string{ReviewLoopActionWatchAgain, ReviewLoopActionEnd}
	case loop.Stewarding && loop.Approved:
		return []string{ReviewLoopActionStopWatching, ReviewLoopActionEnd}
	case loop.Stewarding:
		// In a re-entry's review: End ends the steward wherever it is.
		return []string{ReviewLoopActionEnd}
	case loop.Phase == ReviewPhaseWaitingForAuthor:
		return loop.takesOf(ReviewLoopActionAnotherPass)
	}
	return nil
}

// takesOf are a loop's first action, Message the author when that is an agent,
// and the rest, but End when its handoff ends it.
func (loop *WorkLoopFact) takesOf(first string, rest ...string) []string {
	out := []string{first}
	if loop.AuthorTask != "" {
		out = append(out, ReviewLoopActionMessage)
	}
	if loop.HandoffID != "" {
		return out
	}
	return append(out, rest...)
}

// reviewUnstuck says a loop is not stuck, or is not the item's. One stuck on
// an author that runs again stays until the reconciler has it go on (LEG-732):
// an agent that runs may still not be one that can be told.
func reviewUnstuck(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	return !slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool {
		return loop.ID == d.thread() && loop.Open && loop.Owner == f.TaskID && loop.Phase == ReviewPhaseStuck
	})
}

// offerCycle is an item in a loop of conditions, which nothing meets. Its
// choices are the declared ones, which the operator may clear.
func (f *WorkFacts) offerCycle(time.Time) []workOffer {
	d := WorkDecision{ID: WorkDecideCycle + ":" + f.TaskID, Kind: WorkDecideCycle, Verb: "Break the loop", Target: onBoard(f.TaskID),
		Reason: "Break the loop: " + f.Cycle, ClearedWhen: workClearedCycle}
	for _, c := range f.Conditions {
		if c.ID != 0 {
			d.Choices = append(d.Choices, WorkAction{ID: fmt.Sprintf("clear_condition:%d", c.ID), Label: "Stop waiting for " + c.Label})
		}
	}
	return []workOffer{offer(WorkRuleCycle, d)}
}

func cycleBroken(f *WorkFacts, _ *WorkDecision, _ time.Time) bool { return f.Cycle == "" }

// offerMerges are the merges of an item whose every open pull request that
// can land is ready, or would be but for checks that fail and that nobody
// else can do anything about: each names those it is despite.
func (f *WorkFacts) offerMerges(now time.Time) []workOffer {
	state := workReadyToMerge(f, now)
	if state == nil {
		state = f.mergeableDespite()
	}
	if state == nil {
		return nil
	}
	var out []workOffer
	for _, pr := range f.landable() {
		d := WorkDecision{ID: WorkDecideMerge + ":" + pr.id(), Kind: WorkDecideMerge, Verb: "Merge " + pr.name(), Target: pr.address(),
			Reason: pr.name() + " is ready to merge", Since: pr.ChangedAt, ClearedWhen: workClearedMerge}
		if failing := pr.failing(); failing != "" {
			d.Verb, d.Reason = "Merge "+pr.name()+" despite "+pr.failingNames()+" failing", pr.name()+" is mergeable, but "+failing
		}
		out = append(out, workOffer{decision: d, state: state})
	}
	return out
}

func (pr *WorkPRFact) failingNames() string {
	return listed(append(slices.Clone(pr.Failing), pr.FailingOnBase...))
}

// mergeableDespite is an item whose every open pull request that can land is
// one GitHub would merge, and of which a check fails that nobody but the
// operator can say is no matter: one its base fails too, while nothing of the
// item moves, or one of its own, with no agent nor steward to fix it.
func (f *WorkFacts) mergeableDespite() *WorkState {
	own, reasons := false, []string{}
	for _, pr := range f.landable() {
		if pr.mergesItself() != "" {
			continue
		}
		if !f.mergesBut(pr) {
			return nil
		}
		if failing := pr.failingMergeable(); failing != "" {
			own, reasons = own || len(pr.Failing) > 0, append(reasons, pr.name()+" is mergeable, but "+failing)
		}
	}
	if len(reasons) == 0 || f.moves() || (own && f.someoneToFix()) {
		return nil
	}
	return inWorkState(WorkNeedsDecision, WorkRuleMergeDespite, "%s", strings.Join(reasons, " · "))
}

// mergesBut says GitHub would merge a pull request, at the head its loop
// approves and on no other that waits, whether or not checks of it fail.
func (f *WorkFacts) mergesBut(pr *WorkPRFact) bool {
	return (pr.Verdict.State == PRReady || pr.failingMergeable() != "") && f.loopAllows(pr) && !f.waitsFor(pr, true)
}

// someoneToFix says an agent of the item runs or can be resumed, or a loop
// that concerns it is open.
func (f *WorkFacts) someoneToFix() bool {
	return len(f.Agents) > 0 || slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.Open && f.concerns(&loop) })
}

// mergeGone says a pull request merged, closed, is no longer ready, or is
// merged by GitHub or another person.
func mergeGone(f *WorkFacts, d *WorkDecision, now time.Time) bool {
	pr := f.prNamed(d.thread())
	if pr == nil || !pr.open() || pr.mergesItself() != "" || f.mergerOf(pr) != "" {
		return true
	}
	ready := workReadyToMerge(f, now) != nil || f.mergeableDespite() != nil
	return !ready || !slices.Contains(f.landable(), pr) || f.onOwnBase(pr)
}

// onOwnBase says a pull request is stacked on another open one of the item,
// which merges first.
func (f *WorkFacts) onOwnBase(pr *WorkPRFact) bool {
	return slices.ContainsFunc(f.openPRs(), pr.stackedOn)
}

// mergesItself says what has GitHub merge a pull request, "" for nothing.
func (pr *WorkPRFact) mergesItself() string {
	switch {
	case pr.InMergeQueue:
		return "it is in the merge queue"
	case pr.AutoMerge:
		return "auto-merge is on"
	}
	return ""
}

// mergerOf is the person who merges a pull request that is not the
// operator's to merge: who opened it, unless that is the operator, an App, or
// not known.
func (f *WorkFacts) mergerOf(pr *WorkPRFact) string {
	if pr.Author == "" || f.Operator == "" || strings.EqualFold(pr.Author, f.Operator) || pr.ByApp || strings.HasSuffix(strings.ToLower(pr.Author), "[bot]") {
		return ""
	}
	return pr.Author
}

// prNamed is the item's pull request of an ID, nil for none.
func (f *WorkFacts) prNamed(id string) *WorkPRFact {
	for i := range f.PRs {
		if f.PRs[i].id() == id {
			return &f.PRs[i]
		}
	}
	return nil
}

// offerReviewing are the required reviews that an item waits for and the
// operator can give.
func (f *WorkFacts) offerReviewing(now time.Time) []workOffer {
	state := workNeedsReview(f, now)
	if state == nil {
		return nil
	}
	var out []workOffer
	for _, pr := range f.landable() {
		d := WorkDecision{ID: WorkDecideReview + ":" + pr.id(), Kind: WorkDecideReview, Verb: "Review " + pr.name(), Target: pr.address(),
			Reason: pr.name() + " waits only for a required review", Since: pr.ChangedAt, ClearedWhen: workClearedReview}
		if failing := pr.failing(); failing != "" {
			d.Reason = pr.name() + " waits for a required review · " + failing
		}
		out = append(out, workOffer{decision: d, state: state})
	}
	return out
}

// reviewGone says the operator reviewed a pull request at this head, cannot,
// or its merge waits for no review of theirs.
func reviewGone(f *WorkFacts, d *WorkDecision, now time.Time) bool {
	pr := f.prNamed(d.thread())
	if pr == nil || !pr.open() || !pr.onlyReviewLeft() || f.operatorsWord(pr) || workNeedsReview(f, now) == nil {
		return true
	}
	return !slices.Contains(f.landable(), pr)
}

// operatorsWord says the operator approved a pull request at its head, or
// opened it.
func (f *WorkFacts) operatorsWord(pr *WorkPRFact) bool {
	return f.Operator != "" && slices.ContainsFunc(append([]string{pr.Author}, pr.ApprovedBy...), func(login string) bool { return strings.EqualFold(login, f.Operator) })
}

// offerStalls is the first stall that is the operator's: two nudges did not
// move it, or nothing but the operator can. Not one that waits for something,
// or is ready.
func (f *WorkFacts) offerStalls(now time.Time) []workOffer {
	state, s := decideStall(f, now)
	if state == nil {
		return nil
	}
	d := WorkDecision{ID: WorkDecideStall + ":" + state.Stall.Key, Kind: WorkDecideStall, Verb: "Decide", Target: f.stallTarget(s), Reason: state.Reason,
		Since: s.since.Add(s.after), ClearedWhen: workClearedProgress, Choices: s.actions, GitHub: s.github, On: f.stallOn(s), Run: f.runOfStall(s)}
	return []workOffer{{decision: d, state: state}}
}

// stallOn is what the acts of a stall's thread are taken on.
func (f *WorkFacts) stallOn(s *workStalling) WorkActOn {
	for i := range f.Loops {
		if f.Loops[i].ID == s.on.LoopID && s.on.LoopID != "" {
			return f.loopOn(&f.Loops[i])
		}
	}
	return s.on
}

// runOfStall is the run a stall is of, nil for none.
func (f *WorkFacts) runOfStall(s *workStalling) *WorkDecisionRun {
	for i := range f.Runs {
		for j := range f.Runs[i].Steps {
			step := &f.Runs[i].Steps[j]
			if s.thread == f.Runs[i].ID+":"+step.Path || (step.Agent != nil && step.Agent.ExecutionID == s.thread) {
				return &WorkDecisionRun{ID: f.Runs[i].ID, Step: step.Path}
			}
		}
	}
	return f.runOfLoop(s.thread)
}

// stallTarget is where the thread of a stall opens.
func (f *WorkFacts) stallTarget(s *workStalling) string {
	if pr := slices.IndexFunc(f.PRs, func(pr WorkPRFact) bool { return s.rule == WorkRuleChecksSlow && pr.open() && pr.name() == s.thread }); pr >= 0 {
		return f.PRs[pr].address()
	}
	if run := slices.IndexFunc(f.Runs, func(run WorkRunFact) bool { return strings.HasPrefix(s.thread, run.ID) }); run >= 0 {
		return onRun(f.Runs[run].ID)
	}
	if loop := slices.IndexFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.ID == s.thread && loop.RunID != "" }); loop >= 0 {
		return onRun(f.Loops[loop].RunID)
	}
	if s.on.RunID != "" {
		return onRun(s.on.RunID)
	}
	if s.on.TaskID != "" {
		return onAgent(s.on.TaskID)
	}
	return onBoard(f.TaskID)
}

// stallMoved says a stall is no longer the operator's.
func stallMoved(f *WorkFacts, d *WorkDecision, now time.Time) bool {
	state, _ := decideStall(f, now)
	return state == nil || state.Stall.Key != d.thread()
}

// offerAway are the decisions of a card away on a worker: to bring it home
// once the worker is done with it, has failed it, or lost it; and what the
// worker's own state asks, else that it asks.
func (f *WorkFacts) offerAway(state *WorkState, now time.Time) []workOffer {
	var out []workOffer
	home := WorkDecision{ID: WorkDecideBringHome + ":" + f.Away.HandoffID, Kind: WorkDecideBringHome, Verb: "Bring home", Target: onBoard(f.TaskID),
		Reason: f.Away.endedAs(), ClearedWhen: workClearedHome}
	if f.Away.Ended == AwayViewLost {
		home.Verb = "Take back"
	}
	if d := f.admit(home, now); d != nil {
		out = append(out, workOffer{decision: *d, state: inWorkState(WorkNeedsDecision, WorkRuleBringHome, "%s", d.Reason)})
	}
	if state.Lane != WorkLaneNeedsYou {
		return out
	}
	asked := []WorkDecision{}
	if state.Decision != nil {
		asked = append(append(asked, *state.Decision), state.Also...)
	}
	for _, d := range asked {
		if made, err := newWorkDecision(d); err == nil {
			out = append(out, workOffer{decision: *made, state: state})
		}
	}
	if len(out) > 0 {
		return out
	}
	if d := f.admit(WorkDecision{ID: WorkDecideAway + ":" + f.Away.HandoffID, Kind: WorkDecideAway, Verb: "Open on " + nameOr(f.Away.Worker, "its worker"),
		Target: onBoard(f.TaskID), Reason: state.Reason, Since: state.LastProgressAt, ClearedWhen: workClearedAway}, now); d != nil {
		out = append(out, workOffer{decision: *d, state: state})
	}
	return out
}

// isHome says a card's handoff is closed, or its worker is not done with it.
// A worker that is not reached is done with what it was last known to be.
func isHome(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	return f.Away == nil || f.Away.HandoffID != d.thread() || f.Away.Ended == ""
}

// workerMovedOn says a card's worker asks for the operator no longer.
func workerMovedOn(f *WorkFacts, d *WorkDecision, _ time.Time) bool {
	return f.Away == nil || f.Away.HandoffID != d.thread() || workLanes[f.Away.state()] != WorkLaneNeedsYou
}

// workParkedByOperator is an item the operator parked (WorkEngine.Park), while nothing of
// it is live, and nothing began since.
func workParkedByOperator(f *WorkFacts, _ time.Time) *WorkState {
	if f.Park == nil || f.threadLive() || f.begunSincePark() {
		return nil
	}
	return inWorkState(WorkParked, WorkRuleParked, "Parked: %s", f.Park.Reason)
}

// atHead names a pull request at its head.
func (pr *WorkPRFact) atHead() string { return pr.id() + "@" + pr.Head }

// begunSincePark says a thread of the item began after it was parked, or a
// pull request of it was opened or pushed to: work on it goes on.
func (f *WorkFacts) begunSincePark() bool {
	return f.Park != nil && (f.Away != nil || f.threadSince(f.Park.At) || f.askedSince(f.Park.At) ||
		slices.ContainsFunc(f.openPRs(), func(pr *WorkPRFact) bool { return !pr.Stale && !slices.Contains(f.Park.PRs, pr.atHead()) }))
}

// threadSince says a run, loop, handoff or agent of the item began after a
// time.
func (f *WorkFacts) threadSince(at time.Time) bool {
	return (f.Handoff != nil && f.Handoff.CreatedAt.After(at)) ||
		slices.ContainsFunc(f.Runs, func(run WorkRunFact) bool { return run.CreatedAt.After(at) }) ||
		slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.Owner == f.TaskID && loop.CreatedAt.After(at) }) ||
		slices.ContainsFunc(f.Agents, func(agent WorkAgentFact) bool { return agent.StartedAt.After(at) })
}

// askedSince says something was asked, or planned, after a time.
func (f *WorkFacts) askedSince(at time.Time) bool {
	return slices.ContainsFunc(f.Asks, func(ask WorkAskFact) bool { return ask.asks() && ask.CreatedAt.After(at) }) ||
		slices.ContainsFunc(f.Plans, func(plan WorkPlanFact) bool { return plan.Status == "proposed" && plan.UpdatedAt.After(at) })
}
