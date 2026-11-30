package service

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// The state engine's judgement (LEG-739): Derive says what state a work
// item is in, from its facts and the time alone. It reads no store and no
// clock, so the same facts always give the same state, and a fixture of
// facts is a test of it. It is the one place that says needs you, blocked,
// stalled or ready. See docs/ai/work-items.md.

// The states of a work item.
const (
	WorkDone          = "done"
	WorkParked        = "parked"
	WorkNeedsDecision = "needs_decision"
	WorkReadyToMerge  = "ready_to_merge"
	WorkNeedsReview   = "needs_review"
	WorkInReview      = "in_review"
	WorkLanding       = "landing"
	WorkBuilding      = "building"
	WorkBlocked       = "blocked"
	// The progress clock's (work_stall.go).
	WorkStalledNudge   = "stalled_nudge"
	WorkStalledHealing = "stalled_healing"
)

// The lanes. A parked item and one done before today are in none.
const (
	WorkLaneNeedsYou = "needs_you"
	WorkLaneStalled  = "stalled"
	WorkLaneBlocked  = "blocked"
	WorkLaneMoving   = "moving"
	WorkLaneDone     = "done"
)

// workLanes is each state's lane; parked has none.
var workLanes = map[string]string{
	WorkNeedsDecision: WorkLaneNeedsYou, WorkReadyToMerge: WorkLaneNeedsYou, WorkNeedsReview: WorkLaneNeedsYou,
	WorkStalledNudge: WorkLaneStalled, WorkStalledHealing: WorkLaneStalled, WorkBlocked: WorkLaneBlocked,
	WorkInReview: WorkLaneMoving, WorkLanding: WorkLaneMoving, WorkBuilding: WorkLaneMoving, WorkDone: WorkLaneDone,
}

// The rows of the table, by the rule that matched (WorkState.Rule).
const (
	WorkRulePRsEnded    = "prs_ended"
	WorkRuleDoneColumn  = "done_column"
	WorkRuleNothingLive = "nothing_live"
	WorkRuleQuestion    = "question"
	WorkRuleApproval    = "approval"
	WorkRuleAgentAsks   = "agent_asks"
	WorkRulePlan        = "plan"
	WorkRuleGate        = "gate"
	WorkRuleManualStep  = "manual_step"
	WorkRuleBrief       = "brief"
	WorkRuleStuckLoop   = "stuck_loop"
	// WorkRuleCycle is an item in a loop of conditions, each of which needs
	// the next.
	WorkRuleCycle          = "cycle"
	WorkRuleCondition      = "condition"
	WorkRuleLayersReady    = "layers_ready"
	WorkRuleOnlyReviewLeft = "only_review_left"
	WorkRuleHeadMoved      = "head_moved"
	WorkRuleLoopOpen       = "loop_open"
	WorkRuleApproved       = "approved"
	WorkRuleAgentRunning   = "agent_running"
	WorkRuleStepRunning    = "step_running"
	// WorkRuleOpenThread is an item in flight that no other row matches: an
	// open pull request nothing works on, a handoff not started.
	WorkRuleOpenThread = "open_thread"
	// WorkRuleAway is a card away on a worker that sends no state of its
	// own; WorkRuleOfWorker opens the rule of one that does.
	WorkRuleAway     = "away"
	WorkRuleOfWorker = "worker:"
)

// WorkState is what Derive says of a work item. Reason is a sentence for
// the operator; Rule the row of the table that matched.
type WorkState struct {
	State  string `json:"state"`
	Lane   string `json:"lane,omitempty"`
	Reason string `json:"reason,omitempty"`
	Rule   string `json:"rule"`
	// Pass is the review pass the item is at, 0 outside review.
	Pass int `json:"pass,omitempty"`
	// LastProgressAt is when something of the item last moved (a push, a
	// step, a pass, a stage), zero when nothing has.
	LastProgressAt time.Time `json:"last_progress_at,omitzero"`
	// Conditions are what it waits for, none for one that is done.
	Conditions []WorkCondition `json:"conditions"`
	// Stall is what stalled, of a stalled item and one a stall's decision is
	// of.
	Stall *WorkStall `json:"stall,omitempty"`
	// Decision is the one thing the operator decides (LEG-742).
	Decision *WorkDecision `json:"decision,omitempty"`
}

// WorkCondition is something an item waits for: a predicate over a target,
// such as merged acme/widget#12.
type WorkCondition struct {
	// ID is a declared one's, 0 for one worked out from facts.
	ID        int64  `json:"id,omitempty"`
	Predicate string `json:"predicate"`
	Target    string `json:"target"`
	// Label says it after "waits for": "#12 to merge".
	Label string `json:"label,omitempty"`
	// Source is who says so (WorkFrom...), DeclaredBy who declared it.
	Source     string `json:"source,omitempty"`
	DeclaredBy string `json:"declared_by,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// On is the one pull request of the item that waits, "" for the item.
	On string `json:"on,omitempty"`
	// Answer is unmet or unknown; LastKnown says unmet is what was last
	// known, its target's source being behind.
	Answer    string `json:"answer,omitempty"`
	LastKnown bool   `json:"last_known,omitempty"`
	// Of is the work item its target is of, nil for none.
	Of *WorkConditionOf `json:"of,omitempty"`
}

// WorkConditionOf is the work item a condition waits for something of.
type WorkConditionOf struct {
	TaskID string `json:"task_id"`
	Key    string `json:"key"`
}

// WorkDecision is the act only the operator can take. LEG-742 makes them.
type WorkDecision struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Verb   string `json:"verb"`
	Target string `json:"target"`
	// Actions are the thread's own, of a stall that two nudges did not move.
	Actions []WorkAction `json:"actions,omitempty"`
}

// workTable is the table, first match wins.
var workTable = []func(*WorkFacts, time.Time) *WorkState{
	workAway, workDone, workParked, workNeedsDecision, workBlocked, workReadyToMerge, workNeedsReview,
	workStalledNudge, workStalledHealing, workInReview, workLanding, workBuilding,
}

// Derive is the state of a work item at now, whose location says when its
// day ends.
func Derive(facts WorkFacts, now time.Time) WorkState {
	state := WorkState{}
	for _, row := range workTable {
		if found := row(&facts, now); found != nil {
			state = *found
			break
		}
	}
	if state.LastProgressAt.IsZero() {
		state.LastProgressAt = workProgress(&facts)
	}
	if facts.Away == nil && state.State != WorkDone {
		state.Conditions = facts.conditions()
	}
	if state.Conditions == nil {
		state.Conditions = []WorkCondition{}
	}
	return state
}

func inWorkState(state, rule, format string, args ...any) *WorkState {
	return &WorkState{State: state, Lane: workLanes[state], Rule: rule, Reason: fmt.Sprintf(format, args...)}
}

// workAwayViews are the states of what the board says of a card away on a
// worker that sends no state; any other word is building.
var workAwayViews = map[string]string{
	AwayViewNeedsYou: WorkNeedsDecision, AwayViewInReview: WorkInReview, AwayViewDone: WorkDone,
}

// workAway is a card away on a worker: the state its worker derived, never
// derived again here, in that state's lane; from a worker that sends none
// this Legato knows, its summary. Either way done leaves its lane when the
// day here of its last progress is over.
func workAway(f *WorkFacts, now time.Time) *WorkState {
	if f.Away == nil {
		return nil
	}
	state := f.Away.said()
	if work := f.Away.Work; work != nil && knownWorkState(work.State) {
		of := work.WorkState
		of.Lane, of.Rule = workLanes[of.State], WorkRuleOfWorker+of.Rule
		state = &of
	} else {
		state.LastProgressAt = workProgress(f)
	}
	at := state.LastProgressAt
	if state.State == WorkDone && (at.Before(workDay(now)) || at.After(now.Add(workClockAhead))) {
		state.Lane = ""
	}
	return state
}

// workClockAhead is how far a worker's clock may be ahead of this one.
const workClockAhead = 5 * time.Minute

// said is the state a worker's summary is.
func (a *WorkAwayFact) said() *WorkState {
	word := nameOr(a.View, a.State)
	return inWorkState(nameOr(workAwayViews[word], WorkBuilding), WorkRuleAway, "Away on %s: %s", nameOr(a.Worker, "a worker"), words(word))
}

// knownWorkState says a state is one of the table's.
func knownWorkState(state string) bool {
	return state == WorkParked || workLanes[state] != ""
}

// workDay is when now's day began, where now is.
func workDay(now time.Time) time.Time {
	year, month, day := now.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, now.Location())
}

// workDone is an item with every pull request merged or closed, or with
// none and its card in Done, and nothing live. Its lane is Done until the
// day it ended is over.
func workDone(f *WorkFacts, now time.Time) *WorkState {
	if f.threadLive() || len(f.openPRs()) > 0 || (len(f.PRs) == 0 && !f.Card.Done) {
		return nil
	}
	state := inWorkState(WorkDone, WorkRuleDoneColumn, "The card is in %s", nameOr(f.Card.Column, "Done"))
	var ended []string
	for i := range f.PRs {
		ended = append(ended, f.PRs[i].name()+" "+f.PRs[i].State)
	}
	if len(ended) > 0 {
		state = inWorkState(WorkDone, WorkRulePRsEnded, "%s", strings.Join(ended, ", "))
	}
	if f.endedAt().Before(workDay(now)) {
		state.Lane = ""
	}
	return state
}

// workParked is an item that is not done, with no live thread.
func workParked(f *WorkFacts, _ time.Time) *WorkState {
	if f.threadLive() || len(f.openPRs()) > 0 {
		return nil
	}
	return inWorkState(WorkParked, WorkRuleNothingLive, "Nothing of it is running")
}

// workNeedsDecision is an item with something only the operator can decide,
// raw: every open one counts (LEG-742 admits fewer).
func workNeedsDecision(f *WorkFacts, now time.Time) *WorkState {
	for _, row := range []func(*WorkFacts) *WorkState{decideAsk, decideAgent, decidePlan, decideStep, decideBrief, decideLoop, decideCycle} {
		if state := row(f); state != nil {
			return state
		}
	}
	return decideStall(f, now)
}

func decideAsk(f *WorkFacts) *WorkState {
	for _, ask := range f.Asks {
		switch {
		case ask.Kind == WorkAskOperatorItem && ask.Source == "question":
			return inWorkState(WorkNeedsDecision, WorkRuleQuestion, "Asks you: %s", ask.Title)
		case ask.Kind == WorkAskApproval && ask.Source == ApprovalSourceAgentQuestion:
			return inWorkState(WorkNeedsDecision, WorkRuleQuestion, "The agent asks: %s", ask.Title)
		case ask.Kind == WorkAskApproval:
			return inWorkState(WorkNeedsDecision, WorkRuleApproval, "Waits for your approval: %s", ask.Title)
		}
	}
	return nil
}

func decideAgent(f *WorkFacts) *WorkState {
	for i := range f.Agents {
		if agent := &f.Agents[i]; agent.running() && agent.Activity == "waiting" {
			return inWorkState(WorkNeedsDecision, WorkRuleAgentAsks, "%s waits for your answer", agent.name())
		}
	}
	return nil
}

func decidePlan(f *WorkFacts) *WorkState {
	for _, plan := range f.Plans {
		if plan.Status == "proposed" {
			return inWorkState(WorkNeedsDecision, WorkRulePlan, "The plan %q waits for your verdict", plan.Title)
		}
	}
	return nil
}

// decideStep is a gate, or a manual step that does not wait for its agent.
func decideStep(f *WorkFacts) *WorkState {
	for _, run := range f.Runs {
		for _, step := range run.Steps {
			switch {
			case !run.Live || step.Moot:
			case step.Type == "gate" && step.Status == "waiting":
				return inWorkState(WorkNeedsDecision, WorkRuleGate, "%s asks you to choose: %s", run.name(), step.name())
			case step.Status == "waiting_manual" && !step.WaitsForAgent:
				return inWorkState(WorkNeedsDecision, WorkRuleManualStep, "%s waits for you to start %s", run.name(), step.name())
			}
		}
	}
	return nil
}

// decideBrief is a brief with things the operator has not worked through,
// whether or not its loop's gate waits for that. One taken out of the review
// queue waits only where the gate does.
func decideBrief(f *WorkFacts) *WorkState {
	for _, brief := range f.Briefs {
		things := counted(brief.Pending, "thing")
		switch {
		case brief.HoldsGate:
			return inWorkState(WorkNeedsDecision, WorkRuleBrief, "The review waits for you to work through its brief: %s", things)
		case brief.State == BriefReady && brief.Pending > 0 && !brief.Dismissed:
			return inWorkState(WorkNeedsDecision, WorkRuleBrief, "The review brief has %s for you", things)
		}
	}
	return nil
}

// decideLoop is the item's own review loop, stopped until the operator
// chooses.
func decideLoop(f *WorkFacts) *WorkState {
	for i := range f.Loops {
		loop := &f.Loops[i]
		if loop.Open && loop.Owner == f.TaskID && loop.Phase == ReviewPhaseStuck {
			state := inWorkState(WorkNeedsDecision, WorkRuleStuckLoop, "The review stopped: %s", nameOr(loop.Reason, "choose how it goes on"))
			state.Pass = loop.passAt()
			return state
		}
	}
	return nil
}

// decideCycle is an item in a loop of conditions, which nothing meets.
func decideCycle(f *WorkFacts) *WorkState {
	if f.Cycle == "" {
		return nil
	}
	return inWorkState(WorkNeedsDecision, WorkRuleCycle, "Break the loop: %s", f.Cycle)
}

// workBlocked is an item that waits for something, with no thread that can
// move without it.
func workBlocked(f *WorkFacts, _ time.Time) *WorkState {
	if !f.allHeld() || f.moves() {
		return nil
	}
	waits := f.waits()
	reason := "Waits for " + waits[0].Label
	if waits[0].Reason != "" {
		reason += " (" + waits[0].Reason + ")"
	}
	if more := len(waits) - 1; more > 0 {
		reason += fmt.Sprintf(", and %d more", more)
	}
	return inWorkState(WorkBlocked, WorkRuleCondition, "%s", reason)
}

// workReadyToMerge is an item whose every open pull request that can land is
// ready, at the head its review loop approves when it has one, with no check
// that fails, be it on its base too: which of those to merge past is the
// operator's to say (LEG-742).
func workReadyToMerge(f *WorkFacts, _ time.Time) *WorkState {
	open := f.landable()
	for _, pr := range open {
		if pr.Verdict.State != PRReady || pr.failing() != "" || !f.loopAllows(pr) {
			return nil
		}
	}
	if len(open) == 0 {
		return nil
	}
	return inWorkState(WorkReadyToMerge, WorkRuleLayersReady, "%s ready to merge", prsDo(open, "is", "are"))
}

// workNeedsReview is an item whose open pull requests that can land wait for
// a required review and nothing else, at the head its review loop approves when it has
// one. Raw: whether the operator gave that review, or can, is not known
// (LEG-742).
func workNeedsReview(f *WorkFacts, _ time.Time) *WorkState {
	open := f.landable()
	var waits []*WorkPRFact
	for _, pr := range open {
		switch {
		case !f.loopAllows(pr):
			return nil
		case pr.onlyReviewLeft():
			waits = append(waits, pr)
		case pr.Verdict.State != PRReady:
			return nil
		}
	}
	if len(waits) == 0 {
		return nil
	}
	if failing := failingOf(open); len(failing) > 0 {
		return inWorkState(WorkNeedsReview, WorkRuleOnlyReviewLeft, "%s for a required review · %s", prsDo(waits, "waits", "wait"), strings.Join(failing, " · "))
	}
	return inWorkState(WorkNeedsReview, WorkRuleOnlyReviewLeft, "%s only for a required review", prsDo(waits, "waits", "wait"))
}

// failingOf says of each pull request with a check that fails which do.
func failingOf(prs []*WorkPRFact) []string {
	var out []string
	for _, pr := range prs {
		if failing := pr.failing(); failing != "" {
			out = append(out, pr.name()+": "+failing)
		}
	}
	return out
}

// failing are the checks of a pull request that fail, in words; "" for none.
func (pr *WorkPRFact) failing() string {
	var out []string
	if len(pr.Failing) > 0 {
		out = append(out, listed(pr.Failing)+" failing")
	}
	if len(pr.FailingOnBase) > 0 {
		out = append(out, listed(pr.FailingOnBase)+" failing (also failing on "+nameOr(pr.BaseBranch, "its base")+")")
	}
	return strings.Join(out, ", ")
}

// listed are names, the first few of many.
func listed(names []string) string {
	if len(names) > 3 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), len(names)-3)
	}
	return strings.Join(names, ", ")
}

// failingMergeable are the failing checks of a pull request that GitHub would
// merge all the same.
func (pr *WorkPRFact) failingMergeable() string {
	mergeable := pr.Verdict.State == PRReady
	if pr.Verdict.State == PRFailing {
		mergeable = slices.Contains([]string{"CLEAN", "UNSTABLE", "HAS_HOOKS"}, pr.MergeState) &&
			!slices.ContainsFunc(pr.Verdict.Reasons, func(reason PRReason) bool { return reason.Kind != PRFailing })
	}
	if !mergeable {
		return ""
	}
	return pr.failing()
}

// mergeableBut says of each open pull request that GitHub would merge all the
// same what fails of it.
func (f *WorkFacts) mergeableBut() []string {
	var out []string
	for _, pr := range f.openPRs() {
		if failing := pr.failingMergeable(); failing != "" {
			out = append(out, pr.name()+" is mergeable, but "+failing)
		}
	}
	return out
}

// workInReview is an item with an open review loop that has not approved
// it, its own or the one that holds its pull requests, or one that approved
// a head it has moved past.
func workInReview(f *WorkFacts, _ time.Time) *WorkState {
	var found *WorkState
	for i := range f.Loops {
		loop := &f.Loops[i]
		if !loop.Open || !f.concerns(loop) {
			continue
		}
		state := f.reviewState(loop)
		if state != nil && (found == nil || loop.Owner == f.TaskID) {
			state.Pass, found = loop.passAt(), state
		}
	}
	return found
}

func (f *WorkFacts) reviewState(loop *WorkLoopFact) *WorkState {
	if loop.Approved {
		if pr := f.movedLayer(loop); pr != nil {
			return inWorkState(WorkInReview, WorkRuleHeadMoved, "%s was pushed to since the review approved it", pr.name())
		}
		return nil
	}
	if loop.Phase == ReviewPhaseAuthor && loop.HandoffID != "" && loop.Pass == 0 {
		return nil // its author has not finished
	}
	return inWorkState(WorkInReview, WorkRuleLoopOpen, "%s", loop.words())
}

// workLanding is an item whose review approved it and that is on its way to
// its merge: the steward watches, checks run, or it is being marked ready.
// One whose steward is held, or that waits for something, is not.
func workLanding(f *WorkFacts, _ time.Time) *WorkState {
	if f.allHeld() || !f.approved() || !f.landing() {
		return nil
	}
	reason := []string{"Approved"}
	if step := f.stepIn("paused"); step != nil {
		reason = append(reason, step.name()+" is paused")
	}
	for _, pr := range f.openPRs() {
		if pr.Verdict.State != PRReady && pr.Verdict.Label != "" && pr.failingMergeable() == "" {
			reason = append(reason, pr.name()+": "+pr.Verdict.Label)
		}
	}
	reason = append(reason, f.mergeableBut()...)
	return inWorkState(WorkLanding, WorkRuleApproved, "%s", strings.Join(reason, " · "))
}

// approved says the item's own open loop approved it, or every open pull
// request of it is at the head its loop approved.
func (f *WorkFacts) approved() bool {
	if slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.Open && loop.Approved && loop.Owner == f.TaskID }) {
		return true
	}
	open := f.openPRs()
	return len(open) > 0 && !slices.ContainsFunc(open, func(pr *WorkPRFact) bool { return f.loopOf(pr) == nil || !f.loopAllows(pr) })
}

// landing says something takes an approved item on.
func (f *WorkFacts) landing() bool {
	watched := false
	for i := range f.Loops {
		loop := &f.Loops[i]
		switch {
		case !loop.Open || !f.concerns(loop):
		case loop.Held:
			return false
		default:
			watched = watched || loop.Stewarding
		}
	}
	return watched || f.markingReady() ||
		slices.ContainsFunc(f.openPRs(), func(pr *WorkPRFact) bool { return pr.Verdict.State == PRRunning })
}

// markingReady says a step of a live run that marks pull requests ready is
// under way, or paused.
func (f *WorkFacts) markingReady() bool {
	return slices.ContainsFunc(f.Runs, func(run WorkRunFact) bool {
		return run.Live && slices.ContainsFunc(run.Steps, func(step WorkStepFact) bool { return step.Type == "github.pr.ready" && !step.Moot })
	})
}

// workBuilding is anything else in flight. A pull request that GitHub would
// merge though a check of it fails says so.
func workBuilding(f *WorkFacts, _ time.Time) *WorkState {
	failing := f.mergeableBut()
	if state := f.working(); state != nil {
		state.Reason = strings.Join(append([]string{state.Reason}, failing...), " · ")
		return state
	}
	if len(failing) > 0 {
		return inWorkState(WorkBuilding, WorkRuleOpenThread, "%s", strings.Join(failing, " · "))
	}
	for _, pr := range f.openPRs() {
		return inWorkState(WorkBuilding, WorkRuleOpenThread, "%s is open: %s", pr.name(), nameOr(pr.Verdict.Label, "not read yet"))
	}
	if f.Handoff != nil {
		return inWorkState(WorkBuilding, WorkRuleOpenThread, "Handed off by %s: %s", nameOr(f.Handoff.Main, "a main"), words(f.Handoff.State))
	}
	return inWorkState(WorkBuilding, WorkRuleOpenThread, "A run or a review loop of it is open")
}

// working is an item with an agent, or a step of a live run.
func (f *WorkFacts) working() *WorkState {
	for i := range f.Agents {
		if agent := &f.Agents[i]; agent.running() {
			return inWorkState(WorkBuilding, WorkRuleAgentRunning, "%s is %s", agent.name(), words(nameOr(agent.Activity, "idle")))
		}
	}
	for _, status := range []string{"running", "waiting_agent", "waiting", "waiting_manual", "paused", "suspended"} {
		if step := f.stepIn(status); step != nil {
			return inWorkState(WorkBuilding, WorkRuleStepRunning, "%s is %s", step.name(), words(status))
		}
	}
	return nil
}

// workProgress is when something of the item last moved.
func workProgress(f *WorkFacts) time.Time {
	times := []time.Time{f.Card.EnteredAt}
	for _, pr := range f.PRs {
		times = append(times, pr.ChangedAt)
	}
	for _, loop := range f.Loops {
		times = append(times, loop.CreatedAt, loop.ConfirmedAt, loop.LastWakeAt, loop.ClosedAt)
		for _, pass := range loop.Passes {
			times = append(times, pass.StartedAt, pass.EndedAt)
		}
	}
	for _, run := range f.Runs {
		times = append(times, run.CreatedAt, run.ProgressAt, run.CompletedAt)
	}
	for _, agent := range f.Agents {
		times = append(times, agent.StartedAt, agent.StageSince, agent.LastToolAt, agent.ToolSince)
	}
	return slices.MaxFunc(times, time.Time.Compare)
}

// threadLive says a thread other than a pull request is: an open run of the
// item, an open loop, a handoff, a running agent.
func (f *WorkFacts) threadLive() bool {
	return f.Away != nil || f.Handoff != nil ||
		slices.ContainsFunc(f.Runs, func(run WorkRunFact) bool { return run.Live }) ||
		slices.ContainsFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.Open && loop.Owner == f.TaskID }) ||
		slices.ContainsFunc(f.Agents, func(agent WorkAgentFact) bool { return agent.running() })
}

// endedAt is when the item's threads ended, the card's move into its column
// when none says.
func (f *WorkFacts) endedAt() time.Time {
	var times []time.Time
	for _, pr := range f.PRs {
		times = append(times, pr.ChangedAt)
	}
	for _, run := range f.Runs {
		times = append(times, run.CompletedAt)
	}
	for _, loop := range f.Loops {
		if loop.Owner == f.TaskID {
			times = append(times, loop.ClosedAt)
		}
	}
	if len(f.PRs) == 0 {
		times = append(times, f.Card.EnteredAt)
	}
	if at := slices.MaxFunc(append(times, time.Time{}), time.Time.Compare); !at.IsZero() {
		return at
	}
	return f.Card.EnteredAt
}

func (pr *WorkPRFact) open() bool { return pr.State == "open" }

func (f *WorkFacts) openPRs() []*WorkPRFact {
	var open []*WorkPRFact
	for i := range f.PRs {
		if f.PRs[i].open() {
			open = append(open, &f.PRs[i])
		}
	}
	return open
}

// onlyReviewLeft says a pull request's merge waits for a required review
// and nothing else, as its verdict has it: branch protection may ask for
// approvals and block for another reason.
func (pr *WorkPRFact) onlyReviewLeft() bool {
	return pr.Verdict.State == PRNeedsReview &&
		!slices.ContainsFunc(pr.Verdict.Reasons, func(reason PRReason) bool { return reason.Kind != PRNeedsReview })
}

// layer is a loop's record of a pull request, nil when it has none.
func (loop *WorkLoopFact) layer(pr *WorkPRFact) *WorkLayerFact {
	if !strings.EqualFold(loop.Repo, pr.Repo) {
		return nil
	}
	for i := range loop.Layers {
		if loop.Layers[i].Number == pr.Number {
			return &loop.Layers[i]
		}
	}
	return nil
}

// loopOf is the loop a pull request answers to: the open one that holds it,
// else the newest that closed approved; nil for none.
func (f *WorkFacts) loopOf(pr *WorkPRFact) *WorkLoopFact {
	var last *WorkLoopFact
	for i := range f.Loops {
		loop := &f.Loops[i]
		switch {
		case loop.layer(pr) == nil:
		case loop.Open:
			return loop
		case loop.Outcome == ReviewOutcomeApproved && (last == nil || loop.ClosedAt.After(last.ClosedAt)):
			last = loop
		}
	}
	return last
}

// loopAllows says a pull request's loop approves the head it is at; so does
// one with no loop.
func (f *WorkFacts) loopAllows(pr *WorkPRFact) bool {
	loop := f.loopOf(pr)
	if loop == nil {
		return true
	}
	return loop.Approved && !pr.Stale && pr.Head != "" && loop.layer(pr).CleanHead == pr.Head
}

// concerns says a loop is the item's own, or holds an open pull request of
// it.
func (f *WorkFacts) concerns(loop *WorkLoopFact) bool {
	return loop.Owner == f.TaskID || slices.ContainsFunc(f.openPRs(), func(pr *WorkPRFact) bool { return loop.layer(pr) != nil })
}

// movedLayer is an open pull request of the item that is past the head the
// loop approved, nil for none.
func (f *WorkFacts) movedLayer(loop *WorkLoopFact) *WorkPRFact {
	for _, pr := range f.openPRs() {
		if layer := loop.layer(pr); layer != nil && layer.CleanHead != "" && (pr.Stale || (pr.Head != "" && pr.Head != layer.CleanHead)) {
			return pr
		}
	}
	return nil
}

// passAt is the pass a loop is at: the one to come while it waits for it.
func (loop *WorkLoopFact) passAt() int {
	if loop.Phase == ReviewPhaseReady || loop.Phase == ReviewPhaseWaitingForReviewer {
		return loop.Pass + 1
	}
	return loop.Pass
}

func (loop *WorkLoopFact) words() string {
	pass := loop.passAt()
	switch loop.Phase {
	case ReviewPhaseReviewing:
		return fmt.Sprintf("Review pass %d is under way", pass)
	case ReviewPhaseWaitingForReviewer:
		return fmt.Sprintf("Review pass %d waits for a reviewer", pass)
	case ReviewPhaseWaitingForAuthor:
		if loop.AuthorAway != "" {
			return fmt.Sprintf("Review pass %d is done: waits for the author to come back", pass)
		}
		return fmt.Sprintf("Review pass %d is done: the author has its findings", pass)
	case ReviewPhaseClean:
		return fmt.Sprintf("Review pass %d is clean: GitHub has yet to confirm its heads", pass)
	case ReviewPhaseStuck:
		return "Its review stopped: " + nameOr(loop.Reason, "it needs a choice")
	}
	return fmt.Sprintf("Review pass %d is due", max(pass, 1))
}

func (agent *WorkAgentFact) running() bool { return agent.Status == "running" }

func (agent *WorkAgentFact) name() string {
	if agent.Slot == "" || agent.Slot == "main" {
		return "The agent"
	}
	return "The " + words(agent.Slot)
}

func (run *WorkRunFact) name() string { return nameOr(run.Title, run.Workflow) }

func (step *WorkStepFact) name() string { return nameOr(step.Title, step.Path) }

// stepIn is the first step of a live run in a status, nil for none.
func (f *WorkFacts) stepIn(status string) *WorkStepFact {
	for i := range f.Runs {
		for j := range f.Runs[i].Steps {
			if step := &f.Runs[i].Steps[j]; f.Runs[i].Live && !step.Moot && step.Status == status {
				return step
			}
		}
	}
	return nil
}

func (pr *WorkPRFact) name() string { return fmt.Sprintf("#%d", pr.Number) }

// prsDo are the names of pull requests and what they do, one or many.
func prsDo(prs []*WorkPRFact, one, many string) string {
	if len(prs) == 1 {
		return prs[0].name() + " " + one
	}
	names := make([]string, 0, len(prs))
	for _, pr := range prs {
		names = append(names, pr.name())
	}
	return strings.Join(names, ", ") + " " + many
}

// words is a status as a person reads it.
func words(status string) string { return strings.ReplaceAll(status, "_", " ") }

func nameOr(name, other string) string {
	if strings.TrimSpace(name) == "" {
		return other
	}
	return name
}

func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
