package service

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// The progress clock (LEG-741): which thread of a work item made no progress
// past its threshold. Pure, as Derive is (work_state.go): a clock is a time
// among the facts, so a restart resets none. Each stall has a key of its
// rule, its thread and what would be progress; what was done about it is kept
// by that key, so progress starts the count of tries and nudges again.

// The thresholds, each multiplied by work.stall_multiplier; the review pass's
// is its timeout (WorkLimits).
const (
	workStallQuietAgent   = 20 * time.Minute
	workStallLongCall     = 45 * time.Minute
	workStallIdleStep     = 2 * time.Minute
	workStallAuthor       = 10 * time.Minute
	workStallPass         = 45 * time.Minute
	workStallFreeSlot     = 5 * time.Minute
	workStallChecks       = 20 * time.Minute
	workStallChecksFailed = 30 * time.Minute
	// workStallApproval is how long a clean pass may stand on GitHub without
	// its approval at an unchanged head, nothing running there (LEG-1115).
	workStallApproval = 5 * time.Minute
	// workStallAgain is the least time before a nudge is offered again, for
	// what stalls at once.
	workStallAgain = 5 * time.Minute
	// workHealFor is how long healing takes, in workHealTries of Legato's own
	// tries, spaced evenly, or in the reconciler's, one in
	// workReconcileEvery.
	workHealFor        = 10 * time.Minute
	workReconcileEvery = time.Minute
)

// Counts, which nothing multiplies: Legato's own tries, and the nudges
// without progress that make a stall the operator's decision.
const (
	workHealTries = 3
	workNudges    = 2
)

// The rules of a stall.
const (
	WorkRuleAgentQuiet    = "agent_quiet"
	WorkRuleAgentStopped  = "agent_stopped"
	WorkRuleAuthorQuiet   = "author_quiet"
	WorkRuleAuthorAway    = "author_away"
	WorkRulePassSlow      = "pass_slow"
	WorkRulePassUnstarted = "pass_unstarted"
	WorkRuleChecksSlow    = "checks_slow"
	WorkRuleChecksFailing = "checks_failing"
	WorkRuleStepPaused    = "step_paused"
	// WorkRuleApprovalMissing is a clean pass that is not an approval on
	// GitHub at the head it reviewed (LEG-1115).
	WorkRuleApprovalMissing = "approval_missing"
	// WorkRuleStalled is the decision a stall makes that two nudges did not
	// move, or that none can.
	WorkRuleStalled = "stalled"
)

// The kinds of act kept of a stall: store.WorkStallTry and WorkStallNudge,
// which this file, pure, cannot name.
const (
	workActTry   = "try"
	workActNudge = "nudge"
)

// What is done about a stall.
const (
	// WorkActMessage tells an agent, tagged [legato nudge]; WorkActAuthor a
	// review loop's author, resumed first when it can be.
	WorkActMessage = "message_agent"
	WorkActAuthor  = "message_author"
	// WorkActPrompt is a step's Prompt to continue.
	WorkActPrompt = "prompt_step"
	// WorkActResume resumes an interrupted agent.
	WorkActResume = "resume_agent"
	// WorkActStartPass starts a review pass that is due.
	WorkActStartPass = "start_pass"
	// WorkActRetry runs a paused step again.
	WorkActRetry = "retry_step"
	// WorkActReconcile is the review loop reconciler's own try (LEG-732).
	WorkActReconcile = "reconcile"
)

// WorkStall is what stalled, since when its clock runs. Healing is what
// Legato tries itself, Nudge what the operator or the Reeve may; at most one
// of them.
type WorkStall struct {
	Key   string    `json:"key"`
	Rule  string    `json:"rule"`
	Since time.Time `json:"since"`
	// MovedAt is when its thread last moved, kept with what is done about it.
	MovedAt time.Time    `json:"moved_at,omitzero"`
	Healing *WorkHealing `json:"healing,omitempty"`
	Nudge   *WorkNudge   `json:"nudge,omitempty"`
}

// WorkHealing is the next try of what heals a stall: try Try of Of, once Made
// were.
type WorkHealing struct {
	Act    string    `json:"act"`
	Made   int       `json:"made"`
	Try    int       `json:"try"`
	Of     int       `json:"of"`
	NextAt time.Time `json:"next_at"`
	On     WorkActOn `json:"on"`
}

// WorkNudge is the one thing a nudge does. Nudges were made without
// progress; it is offered again at AgainAt.
type WorkNudge struct {
	Act     string    `json:"act"`
	Label   string    `json:"label"`
	Nudges  int       `json:"nudges"`
	Offered bool      `json:"offered"`
	AgainAt time.Time `json:"again_at,omitzero"`
	On      WorkActOn `json:"on"`
}

// WorkActOn is what an act is on: an agent (its task and slot), a step of a
// run, a review loop.
type WorkActOn struct {
	TaskID string `json:"task_id,omitempty"`
	Slot   string `json:"slot,omitempty"`
	RunID  string `json:"run_id,omitempty"`
	Step   string `json:"step,omitempty"`
	LoopID string `json:"loop_id,omitempty"`
	// ID is of an approval, an operator item or a plan, or the execution of an
	// agent to stop.
	ID string `json:"id,omitempty"`
}

// WorkAction is an action a decision offers.
type WorkAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// workStalling is a thread that makes no progress: since when, and after how
// long that is a stall. mark changes with what would be progress.
type workStalling struct {
	rule, thread, mark string
	since              time.Time
	after              time.Duration
	// moved is when the thread last moved, where that is no part of mark: one
	// that went on for longer than healing takes after what was done about it
	// made progress.
	moved time.Time
	// github says it rests on what GitHub was read to say.
	github bool
	why    string
	// heal is what Legato tries, "" for nothing; nudge what a nudge does, ""
	// for nothing; on is what they are on.
	heal, nudge, label string
	on                 WorkActOn
	actions            []WorkAction
}

func (s *workStalling) key() string { return s.rule + "|" + s.thread + "|" + s.mark }

// workFormatMark is a time in a mark.
const workFormatMark = "20060102T150405"

// scaled is a threshold as configured.
func (l WorkLimits) scaled(d time.Duration) time.Duration {
	if l.Multiplier <= 0 {
		return d
	}
	return time.Duration(float64(d) * l.Multiplier)
}

func (l WorkLimits) passTimeout() time.Duration {
	if l.PassTimeout > 0 {
		return l.PassTimeout
	}
	return workStallPass
}

// workStalledNudge is an item with a stall that nothing heals; workStalledHealing
// one whose every stall heals.
func workStalledNudge(f *WorkFacts, now time.Time) *WorkState {
	return f.stalledAs(now, WorkStalledNudge)
}

func workStalledHealing(f *WorkFacts, now time.Time) *WorkState {
	return f.stalledAs(now, WorkStalledHealing)
}

func (f *WorkFacts) stalledAs(now time.Time, state string) *WorkState {
	for _, s := range f.stalls(now) {
		stall, decides := f.stall(&s, now)
		if decides || (stall.Healing != nil) != (state == WorkStalledHealing) {
			continue
		}
		return inStall(inWorkState(state, s.rule, "%s", s.why), stall)
	}
	return nil
}

func inStall(state *WorkState, stall *WorkStall) *WorkState {
	state.Stall = stall
	return state
}

// decideStall is the state of an item with a stall that is the operator's to
// decide, and that stall, nil for none: two nudges did not move it, or
// nothing but the operator can. Not one that waits for something, or is ready.
func decideStall(f *WorkFacts, now time.Time) (*WorkState, *workStalling) {
	for _, s := range f.stalls(now) {
		stall, decides := f.stall(&s, now)
		if !decides {
			continue
		}
		for _, row := range []func(*WorkFacts, time.Time) *WorkState{workBlocked, workReadyToMerge, workNeedsReview} {
			if row(f, now) != nil {
				return nil, nil
			}
		}
		reason := s.why
		if s.nudge != "" {
			reason += fmt.Sprintf(" · %d nudges moved nothing", len(f.acts(&s, workActNudge)))
		}
		return inStall(inWorkState(WorkNeedsDecision, WorkRuleStalled, "%s", reason), stall), &s
	}
	return nil, nil
}

// actsSince are what was done about a stall since its thread, which last
// moved at moved, made progress.
func (f *WorkFacts) actsSince(key string, moved time.Time) []WorkStallActFact {
	var out []WorkStallActFact
	for _, act := range f.StallActs {
		if act.Key != key {
			continue
		}
		if workProgressed(out, act.MovedAt) {
			out = nil
		}
		out = append(out, act)
	}
	if workProgressed(out, moved) {
		return nil
	}
	return out
}

// workProgressed says a thread that moved at moved went on for longer than
// healing takes after the last of some acts.
func workProgressed(acts []WorkStallActFact, moved time.Time) bool {
	return len(acts) > 0 && moved.Sub(acts[len(acts)-1].At) > workHealFor
}

// acts are when something of a kind was done about a stall, since its thread
// last made progress.
func (f *WorkFacts) acts(s *workStalling, kind string) []time.Time {
	var out []time.Time
	for _, act := range f.actsSince(s.key(), s.moved) {
		if act.Kind == kind {
			out = append(out, act.At)
		}
	}
	return out
}

// stall is where a stall stands: healing, a nudge's, or the operator's to
// decide.
func (f *WorkFacts) stall(s *workStalling, now time.Time) (stall *WorkStall, decides bool) {
	stall = &WorkStall{Key: s.key(), Rule: s.rule, Since: s.since, MovedAt: s.moved}
	if stall.Healing = f.healing(s, now); stall.Healing != nil {
		return stall, false
	}
	if s.nudge == "" {
		return stall, true
	}
	nudges := f.acts(s, workActNudge)
	stall.Nudge = &WorkNudge{Act: s.nudge, Label: s.label, Nudges: len(nudges), Offered: true, On: s.on}
	if len(nudges) == 0 {
		return stall, false
	}
	again := nudges[len(nudges)-1].Add(max(s.after, f.Limits.scaled(workStallAgain)))
	if stall.Nudge.Offered = !now.Before(again); !stall.Nudge.Offered {
		stall.Nudge.AgainAt = again
		return stall, false
	}
	return stall, len(nudges) >= workNudges
}

// healing is the next try of what heals a stall, nil once none is left.
func (f *WorkFacts) healing(s *workStalling, now time.Time) *WorkHealing {
	began, total := s.since.Add(s.after), f.Limits.scaled(workHealFor)
	heal := &WorkHealing{Act: s.heal, Try: 1, Of: workHealTries, NextAt: began, On: s.on}
	if s.heal == WorkActReconcile {
		// Its tries are its ticks: LEG-732 makes them, whatever is counted.
		if heal.Of = int(total / workReconcileEvery); !now.Before(began.Add(total)) || heal.Of < 1 {
			return nil
		}
		done := int(now.Sub(began) / workReconcileEvery)
		heal.Try = min(done+1, heal.Of)
		heal.NextAt = began.Add(time.Duration(done+1) * workReconcileEvery)
		return heal
	}
	if s.heal == "" {
		return nil
	}
	if tries := f.acts(s, workActTry); len(tries) > 0 {
		heal.NextAt = tries[len(tries)-1].Add(total / workHealTries)
		if len(tries) >= workHealTries && !now.Before(heal.NextAt) {
			return nil
		}
		heal.Made, heal.Try = len(tries), min(len(tries)+1, workHealTries)
	}
	return heal
}

// stalls are the threads of the item past their thresholds at now. One that
// rests on a source past its budget is none, unless it was before.
func (f *WorkFacts) stalls(now time.Time) []workStalling {
	if f.Away != nil {
		return nil
	}
	var found []workStalling
	for _, of := range []func(time.Time) []workStalling{f.stalledAgents, f.stalledSteps, f.stalledLoops, f.stalledChecks} {
		for _, s := range of(now) {
			behind := s.github && slices.Contains(f.Behind, WorkSourceGitHub) && f.StalledBy != s.key()
			if !behind && !s.since.IsZero() && !now.Before(s.since.Add(s.after)) {
				found = append(found, s)
			}
		}
	}
	return found
}

// slow is the first of the item's clocks to be half way, nil with none that
// runs. One that rests on a source past its budget is none.
func (f *WorkFacts) slow(now time.Time) *WorkSlow {
	var first *WorkSlow
	for _, of := range []func(time.Time) []workStalling{f.stalledAgents, f.stalledSteps, f.stalledLoops, f.stalledChecks} {
		for _, s := range of(now) {
			half := s.since.Add(s.after / 2)
			if f.runs(&s) && (first == nil || half.Before(first.At)) {
				first = &WorkSlow{Since: s.since, At: half}
			}
		}
	}
	return first
}

// runs says a clock runs: it began, and what it rests on is read on time.
func (f *WorkFacts) runs(s *workStalling) bool {
	return !s.since.IsZero() && (!s.github || !slices.Contains(f.Behind, WorkSourceGitHub))
}

// quiet is since when an agent that works since activityAt makes no progress,
// and how long it may: a tool call that runs counts from its start, for
// longer, and where none is known to, one may. It is stalled once both are
// over.
func (t *WorkToolFact) quiet(l WorkLimits, activityAt time.Time) (since time.Time, after time.Duration) {
	since, after = activityAt, l.scaled(workStallQuietAgent)
	long := l.scaled(workStallLongCall)
	if t.NoStarts {
		after = long
	}
	if t.LastToolAt.After(since) {
		since = t.LastToolAt
	}
	if !t.ToolSince.IsZero() && t.ToolSince.Add(long).After(since.Add(after)) {
		since, after = t.ToolSince, long
	}
	return since, after
}

// progresses says an agent that works since activityAt makes progress.
func (t *WorkToolFact) progresses(l WorkLimits, activityAt, now time.Time) bool {
	since, after := t.quiet(l, activityAt)
	return t.Gate != "" || now.Before(since.Add(after))
}

// waitsOnPeople says an execution waits for the Reeve or the operator.
func (f *WorkFacts) waitsOnPeople(executionID string) bool {
	if executionID == "" {
		return false
	}
	return slices.ContainsFunc(f.Waits, func(w WorkWaitFact) bool { return w.Reason == WorkWaitReeve && w.Thread == executionID }) ||
		slices.ContainsFunc(f.Asks, func(a WorkAskFact) bool { return a.ExecutionID == executionID && a.Source != "done" })
}

// IsReviewerSlot says whether slot is a review pass's reviewer's: the
// reviewer slot, or a review part's reviewer-<n> (n from 1, written without
// a leading zero, as reviewPartSlot writes it). It is here, with only
// strings, so the progress clock stays pure.
func IsReviewerSlot(slot string) bool {
	if slot == SlotReviewer {
		return true
	}
	n, ok := strings.CutPrefix(slot, SlotReviewer+"-")
	return ok && n != "" && n[0] != '0' && strings.Trim(n, "0123456789") == ""
}

// reviews says an agent reviews: its pass has a threshold of its own.
func (agent *WorkAgentFact) reviews() bool {
	return IsReviewerSlot(agent.Slot) || agent.Slot == SlotBriefer
}

// works says an agent is in its turn.
func (agent *WorkAgentFact) works() bool { return agent.running() && agent.Activity == "working" }

// atWork says an agent that works makes progress.
func (agent *WorkAgentFact) atWork(l WorkLimits, now time.Time) bool {
	return agent.works() && agent.progresses(l, agent.ActivityAt, now)
}

// stalledAgents are the working agents that call no tool, of work that waits
// for nothing.
func (f *WorkFacts) stalledAgents(now time.Time) []workStalling {
	if f.allHeld() {
		return nil
	}
	var out []workStalling
	for i := range f.Agents {
		if agent := &f.Agents[i]; agent.works() && !agent.reviews() && agent.Gate == "" && !f.waitsOnPeople(agent.ExecutionID) {
			out = append(out, agent.quietSince(f.Limits, now))
		}
	}
	return out
}

func (agent *WorkAgentFact) quietSince(l WorkLimits, now time.Time) workStalling {
	began := agent.ActivityAt
	if agent.StartedAt.After(began) {
		began = agent.StartedAt
	}
	since, after := agent.quiet(l, began)
	why := fmt.Sprintf("%s has called no tool for %s", agent.name(), workFor(now.Sub(since)))
	if since.Equal(agent.ToolSince) {
		why = fmt.Sprintf("%s has waited %s for one tool call", agent.name(), workFor(now.Sub(since)))
	}
	return workStalling{rule: WorkRuleAgentQuiet, thread: agent.ExecutionID, mark: since.UTC().Format(workFormatMark), since: since, after: after,
		why: why, nudge: WorkActMessage, label: "Nudge the agent", on: WorkActOn{TaskID: agent.TaskID, Slot: agent.Slot}, actions: workAgentActions}
}

// What a decision offers of each thread.
var (
	workAgentActions = []WorkAction{{ID: "open_agent", Label: "Open agent"}, {ID: "stop_agent", Label: "Stop agent"}}
	workStepActions  = []WorkAction{{ID: "open_run", Label: "Open run"}, {ID: "prompt", Label: "Prompt to continue"}}
	workPauseActions = []WorkAction{{ID: "open_run", Label: "Open run"}, {ID: "retry", Label: "Retry"}, {ID: "skip", Label: "Skip"}, {ID: "stop", Label: "Stop"}}
	workLoopActions  = []WorkAction{{ID: "open_run", Label: "Open run"}}
	workPRActions    = []WorkAction{{ID: "open_pr", Label: "Open pull request"}}
)

// stalledSteps are the steps of live runs that wait for an agent that
// stopped, or are paused.
func (f *WorkFacts) stalledSteps(time.Time) []workStalling {
	var out []workStalling
	for i := range f.Runs {
		run := &f.Runs[i]
		if !run.Live {
			continue
		}
		for j := range run.Steps {
			step := &run.Steps[j]
			if s := f.stalledStep(run, step); s != nil {
				s.thread, s.on.RunID, s.on.Step = run.ID+":"+step.Path, run.ID, step.Path
				out = append(out, *s)
			}
		}
	}
	return out
}

func (f *WorkFacts) stalledStep(run *WorkRunFact, step *WorkStepFact) *workStalling {
	switch {
	case step.Moot:
		return nil
	case step.Status == "paused":
		return f.pausedStep(step)
	case f.waitsForItsAgent(run, step):
		return step.stopped(f.Limits)
	}
	return nil
}

// pausedStep is a step paused on a failure: a stall at once.
func (f *WorkFacts) pausedStep(step *WorkStepFact) *workStalling {
	since := step.StartedAt
	if step.EndedAt.After(since) {
		since = step.EndedAt
	}
	s := &workStalling{rule: WorkRuleStepPaused, since: since, moved: since, why: step.name() + " is paused: " + nameOr(step.Error, "it failed"),
		nudge: WorkActRetry, label: "Retry " + step.name(), actions: workPauseActions}
	if step.Type == ReviewReadyStepType {
		return f.pausedReady(s, step)
	}
	return s
}

// pausedReady is a paused ready step: none while the item's loop reviews,
// which goes on by itself; the operator's where its gate is; and healing, by
// what can.
func (f *WorkFacts) pausedReady(s *workStalling, step *WorkStepFact) *workStalling {
	s.github = true
	own := slices.IndexFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.Open && loop.Owner == f.TaskID })
	if own < 0 {
		return s
	}
	loop := &f.Loops[own]
	switch {
	case !loop.Approved:
		return nil
	case loop.Held || loop.HumanGate == HumanGateReady:
		s.nudge = ""
	default:
		s.heal = workReadyHeals[step.ErrorCode]
	}
	return s
}

// workReadyHeals is what heals a ready step, by the code it was refused with.
var workReadyHeals = map[string]string{
	ReviewRefusalNotApprovedAtHeads: WorkActReconcile, ReviewRefusalReadyFailed: WorkActRetry, "": WorkActRetry,
}

// waitsForItsAgent says a step waits for its agent to go on, and for nothing
// else: no one's answer, no hook, no condition, and not the agent's end.
func (f *WorkFacts) waitsForItsAgent(run *WorkRunFact, step *WorkStepFact) bool {
	waits := step.Agent != nil && (step.Status == "waiting_agent" || step.Status == "suspended")
	if !waits || step.Type == "agent.interview" || step.EndsOnEnd || f.allHeld() {
		return false
	}
	held := func(w WorkWaitFact) bool { return w.Reason == WorkWaitHookGate && w.Thread == run.ID+":"+step.Path }
	return !slices.ContainsFunc(f.Waits, held) && !f.waitsOnPeople(step.Agent.ExecutionID)
}

// stopped is a step whose agent stopped before it was done: idle, in error,
// interrupted or gone; nil while it has not.
func (step *WorkStepFact) stopped(l WorkLimits) *workStalling {
	agent := step.Agent
	s := &workStalling{rule: WorkRuleAgentStopped, mark: step.Attempt, since: agent.Since, moved: agent.LastToolAt, after: l.scaled(workStallIdleStep),
		on: WorkActOn{TaskID: agent.TaskID, Slot: agent.Slot}, actions: workStepActions}
	switch agent.State {
	case WorkAgentInterrupted:
		s.why, s.heal, s.nudge, s.label = step.name()+"'s agent was interrupted", WorkActResume, WorkActResume, "Resume the agent"
		return s
	case WorkAgentGone:
		s.why = step.name() + "'s agent ended before the step was done"
		return s
	}
	s.nudge, s.label = WorkActPrompt, "Prompt to continue"
	switch {
	case step.Status != "waiting_agent" || !agent.idle():
		return nil // at work, or resumed and not yet recorded
	case agent.Unreported:
		// It may not have started, or be of a tool that reports nothing.
		s.why, s.after = step.name()+"'s agent has reported nothing yet", l.scaled(workStallQuietAgent)
	default:
		s.why, s.heal = fmt.Sprintf("%s's agent is %s, and the step is open", step.name(), nameOr(agent.Activity, "idle")), WorkActPrompt
	}
	return s
}

// idle says nothing of the agent goes on.
func (agent *WorkStepAgentFact) idle() bool {
	return slices.Contains([]string{"", "idle", "error"}, agent.Activity)
}

// stalledLoops are the item's own open loops: an author that is not at work
// on what it was told, a pass that takes too long, or does not start.
func (f *WorkFacts) stalledLoops(now time.Time) []workStalling {
	var out []workStalling
	for i := range f.Loops {
		loop := &f.Loops[i]
		if !loop.Open || loop.Owner != f.TaskID || loop.Held {
			continue
		}
		for _, s := range []*workStalling{f.untoldAuthor(loop), f.quietAuthor(loop, now), f.failingChecks(loop, now), loop.slowPass(f.Limits, now), loop.unstartedPass(f.Limits),
			f.missingApproval(loop)} {
			if s != nil {
				s.thread, s.on.LoopID, s.actions = loop.ID, loop.ID, append(slices.Clone(workLoopActions), loop.choices()...)
				out = append(out, *s)
			}
		}
	}
	return out
}

// atWork says a loop's author works on it: it makes progress, or what it
// started in the background wakes it, or it waits for an answer.
func (a *WorkAuthorFact) atWork(l WorkLimits, now time.Time) bool {
	if a.State != WorkAgentRunning {
		return false
	}
	switch a.Activity {
	case "background", "waiting":
		return true
	case "working":
		return a.progresses(l, a.ActivityAt, now)
	}
	return false
}

// free says a loop's author is an agent that nothing but itself holds.
func (f *WorkFacts) free(loop *WorkLoopFact) bool {
	return loop.Author != nil && !loop.Author.Waits && !f.allHeld()
}

// nudgeAuthor is what a nudge does of a loop's author.
func (s *workStalling) nudgeAuthor(a *WorkAuthorFact) {
	s.nudge, s.label, s.on.TaskID = WorkActAuthor, "Nudge the author", a.TaskID
	if a.State == WorkAgentInterrupted {
		s.nudge, s.label = WorkActResume, "Resume the author"
	}
}

// untoldAuthor is a loop's author that cannot be told.
func (f *WorkFacts) untoldAuthor(loop *WorkLoopFact) *workStalling {
	if !f.free(loop) || loop.Phase == ReviewPhaseStuck || loop.AwaySince.IsZero() {
		return nil
	}
	s := &workStalling{rule: WorkRuleAuthorAway, mark: loop.AwaySince.UTC().Format(workFormatMark), since: loop.AwaySince, heal: WorkActReconcile,
		why: "The author can't be told: " + nameOr(loop.AuthorAway, "it is away")}
	s.nudgeAuthor(loop.Author)
	return s
}

// owesAnswers says a loop's author was told of its pass and has not answered
// all of it.
func (loop *WorkLoopFact) owesAnswers() bool {
	return loop.Phase == ReviewPhaseWaitingForAuthor && loop.AwaySince.IsZero() && loop.DeliveredPass >= loop.Pass && loop.OpenAnswers > 0
}

// quietAuthor is a loop's author that was told of the pass and is not at work
// on it.
func (f *WorkFacts) quietAuthor(loop *WorkLoopFact, now time.Time) *workStalling {
	if !f.free(loop) || !loop.owesAnswers() || loop.Author.atWork(f.Limits, now) {
		return nil
	}
	since := loop.Author.ActivityAt
	for _, pass := range loop.Passes {
		if pass.EndedAt.After(since) {
			since = pass.EndedAt
		}
	}
	s := &workStalling{rule: WorkRuleAuthorQuiet, mark: fmt.Sprintf("%d.%d", loop.Pass, loop.Answered), since: since, after: f.Limits.scaled(workStallAuthor),
		why: fmt.Sprintf("The author was told of pass %d %s ago and isn't at work: %s open", loop.Pass, workFor(now.Sub(since)), counted(loop.OpenAnswers, "answer"))}
	if loop.Author.State == WorkAgentInterrupted {
		// The reconciler resumes it.
		s.heal = WorkActReconcile
	}
	s.nudgeAuthor(loop.Author)
	return s
}

// failingChecks are checks of an approved layer that fail, that the author
// was told of, with no push since. One at work on them is not stalled by it.
func (f *WorkFacts) failingChecks(loop *WorkLoopFact, now time.Time) *workStalling {
	if !f.free(loop) || !loop.Approved || !loop.Stewarding || loop.Author.atWork(f.Limits, now) {
		return nil
	}
	for _, pr := range f.openPRs() {
		since := loop.toldOf(pr)
		if since.IsZero() || f.waitsFor(pr, false) {
			continue
		}
		s := &workStalling{rule: WorkRuleChecksFailing, mark: pr.name() + "@" + pr.Head, since: since, after: f.Limits.scaled(workStallChecksFailed), github: true,
			why: fmt.Sprintf("%s: %s failing %s with no push, and the author isn't at work", pr.name(), listed(pr.Failing), workFor(now.Sub(since)))}
		s.nudgeAuthor(loop.Author)
		return s
	}
	return nil
}

// missingApproval is a loop's clean pass that is not an approval on GitHub
// with nothing holding the approval back (approvalMissingAt). The review
// engine approves it again, as the same pass; past healing it is the
// operator's decision (LEG-1115).
func (f *WorkFacts) missingApproval(loop *WorkLoopFact) *workStalling {
	pr := f.approvalMissing(loop)
	if pr == nil {
		return nil
	}
	pass := loop.Passes[len(loop.Passes)-1]
	since := pass.EndedAt
	if pr.ChangedAt.After(since) {
		since = pr.ChangedAt // a check that settled since starts the wait again
	}
	head := pr.Head[:min(7, len(pr.Head))]
	return &workStalling{rule: WorkRuleApprovalMissing, mark: fmt.Sprintf("%d.%s@%s", pass.Pass, pr.name(), pr.Head), since: since,
		after: f.Limits.scaled(workStallApproval), github: true, heal: WorkActReconcile,
		why: fmt.Sprintf("Approved in Legato, not on GitHub: pass %d was clean at %s, but %s has no approval from legato-reviews there", pass.Pass, head, pr.name())}
}

// approvalMissing is an open pull request of the item whose loop's clean
// pass stands on GitHub as a COMMENT at its head, nothing running or failing
// there, so nothing holds the approval back; nil for none.
func (f *WorkFacts) approvalMissing(loop *WorkLoopFact) *WorkPRFact {
	if !loop.cleanUnapproved() || loop.Passes[len(loop.Passes)-1].EndedAt.IsZero() {
		return nil
	}
	for _, pr := range f.openPRs() {
		if loop.layer(pr) != nil && loop.approvalMissingAt(pr) {
			return pr
		}
	}
	return nil
}

// approvalMissingAt says a loop's newest pass posted a COMMENT at a pull
// request's head, which is still its head, with no check running or failing
// there. Call once cleanUnapproved holds.
func (loop *WorkLoopFact) approvalMissingAt(pr *WorkPRFact) bool {
	pass := loop.Passes[len(loop.Passes)-1]
	i := slices.IndexFunc(pass.Posted, func(pin WorkPinFact) bool { return pin.PR == pr.Number })
	return i >= 0 && pass.Posted[i].Event == ReviewComment && pass.Posted[i].Head == pr.Head &&
		!pr.Stale && len(pr.Running) == 0 && len(pr.Failing) == 0
}

// toldOf is since when a loop's author knows that checks of a layer fail at
// its head, zero when it does not: since it was told, or since the loop
// confirmed the head, when it was told before that push.
func (loop *WorkLoopFact) toldOf(pr *WorkPRFact) time.Time {
	if pr.Stale || len(pr.Failing) == 0 || loop.layer(pr) == nil {
		return time.Time{}
	}
	i := slices.IndexFunc(loop.Told, func(told WorkToldFact) bool { return told.PR == pr.Number && told.Head == pr.Head })
	if i < 0 {
		return time.Time{}
	}
	if since := loop.Told[i].Since; since.After(loop.ConfirmedAt) {
		return since
	}
	return loop.ConfirmedAt
}

// reviewerTask is the card whose reviewer slot the loop's reviewer runs in.
func (loop *WorkLoopFact) reviewerTask() string {
	if loop.ReviewerTask != "" {
		return loop.ReviewerTask
	}
	return loop.HostTask
}

// slowPass is a review pass that goes on past its timeout.
func (loop *WorkLoopFact) slowPass(l WorkLimits, now time.Time) *workStalling {
	if loop.Phase != ReviewPhaseReviewing || len(loop.Passes) == 0 {
		return nil
	}
	pass := loop.Passes[len(loop.Passes)-1]
	if !pass.EndedAt.IsZero() {
		return nil
	}
	return &workStalling{rule: WorkRulePassSlow, mark: fmt.Sprint(pass.Pass) + "." + pass.StartedAt.UTC().Format(workFormatMark), since: pass.StartedAt, after: l.scaled(l.passTimeout()),
		why:   fmt.Sprintf("Review pass %d has taken %s", pass.Pass, workFor(now.Sub(pass.StartedAt))),
		nudge: WorkActMessage, label: "Nudge the reviewer", on: WorkActOn{TaskID: loop.reviewerTask(), Slot: SlotReviewer}}
}

// unstartedPass is a pass that nothing holds back and that did not start.
func (loop *WorkLoopFact) unstartedPass(l WorkLimits) *workStalling {
	s := &workStalling{rule: WorkRulePassUnstarted, mark: fmt.Sprint(loop.passAt()), after: l.scaled(workStallFreeSlot),
		why: fmt.Sprintf("Review pass %d hasn't started, though nothing holds it back", loop.passAt()), nudge: WorkActStartPass, label: "Start the pass"}
	if loop.Phase == ReviewPhaseReady && loop.Reason != "" {
		// What refused its start (LEG-1040).
		s.why = fmt.Sprintf("Review pass %d hasn't started: %s", loop.passAt(), loop.Reason)
	}
	switch {
	case loop.Phase == ReviewPhaseWaitingForReviewer:
		s.since = loop.SlotFreeSince
	case loop.Phase == ReviewPhaseReady && loop.WaitingOn == ReviewWaitingOnStart:
		s.since = loop.WaitingSince
	}
	if s.since.IsZero() {
		return nil
	}
	return s
}

// stalledChecks are check runs that take far longer than usual, while no
// agent of the item is at work.
func (f *WorkFacts) stalledChecks(now time.Time) []workStalling {
	if slices.ContainsFunc(f.Agents, func(agent WorkAgentFact) bool { return agent.atWork(f.Limits, now) }) {
		return nil
	}
	var out []workStalling
	for _, pr := range f.openPRs() {
		for _, check := range pr.Running {
			if pr.Stale || check.StartedAt.IsZero() {
				continue
			}
			s := workStalling{rule: WorkRuleChecksSlow, thread: pr.name(), mark: pr.Head + "." + check.Name + "." + check.StartedAt.UTC().Format(workFormatMark), since: check.StartedAt,
				after: f.Limits.scaled(max(workStallChecks, 2*check.Usual)), github: true,
				why: fmt.Sprintf("%s: %s has run for %s", pr.name(), check.Name, workFor(now.Sub(check.StartedAt))), label: "Nudge the agent", actions: workPRActions}
			s.on, s.nudge = f.toNudge()
			out = append(out, s)
		}
	}
	return out
}

// toNudge is the agent of the item that a nudge tells, the first that runs; no
// act for none.
func (f *WorkFacts) toNudge() (on WorkActOn, act string) {
	for i := range f.Agents {
		if agent := &f.Agents[i]; agent.running() && !agent.reviews() {
			return WorkActOn{TaskID: agent.TaskID, Slot: agent.Slot}, WorkActMessage
		}
	}
	return WorkActOn{}, ""
}

// workFor is how long something has gone on, in words: 43m, 2h10m.
func workFor(d time.Duration) string {
	return strings.TrimSuffix(d.Truncate(time.Minute).String(), "0s")
}
