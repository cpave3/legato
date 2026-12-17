package service

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Why a work item is in its state (LEG-744), in words: the rule of the table
// that matched, the facts it was read from, and what its decision rests on.
// It judges nothing.

// WorkLine is a fact in words; At when it was so, or was read.
type WorkLine struct {
	Text string    `json:"text"`
	At   time.Time `json:"at,omitzero"`
}

// WorkWhy is the rule that matched, what it says, and the facts.
type WorkWhy struct {
	Rule  string     `json:"rule"`
	Text  string     `json:"text"`
	Facts []WorkLine `json:"facts"`
}

// ruleTexts say each rule of the table.
var ruleTexts = map[string]string{
	WorkRulePRsEnded:        "Every pull request of it merged or closed, and nothing else of it is live or asked",
	WorkRuleDoneColumn:      "The card is in Done, with no pull request and nothing live or asked",
	WorkRuleNothingLive:     "It is not done, and nothing of it is running, open or asked",
	WorkRuleParked:          "The operator parked it, and nothing of it began since",
	WorkRuleQuestion:        "Something of it asked the operator a question",
	WorkRuleApproval:        "Something of it asked the operator for an approval",
	WorkRuleAgentAsks:       "Its agent waits for the operator at its own prompt",
	WorkRulePlan:            "A plan or design of it is proposed and has no verdict",
	WorkRuleGate:            "A step of its run lets the operator choose how it goes on",
	WorkRuleManualStep:      "A step of its run is the operator's to do",
	WorkRuleBrief:           "The things of its review brief wait for the operator",
	WorkRuleStuckLoop:       "Its review stopped and goes on only as the operator chooses",
	WorkRuleCycle:           "Each thing in a loop of conditions waits for the next",
	WorkRuleMergeDespite:    "GitHub would merge it, but a check fails that nobody else can do anything about",
	WorkRuleBringHome:       "Its worker is done with it, failed it or lost it",
	WorkRuleLayersReady:     "Every pull request that can land is ready, at the head its review approved, with no check failing, and the merge is the operator's",
	WorkRuleOnlyReviewLeft:  "A required review that the operator can give is all that is left of its merge",
	WorkRuleCondition:       "It waits for something that is not so yet, and nothing of it can go on without that",
	WorkRuleHeadMoved:       "It was pushed to since its review approved it",
	WorkRuleLoopOpen:        "A review of it is open and has not approved it",
	WorkRuleMergesItself:    "It is ready, and GitHub merges it by itself",
	WorkRuleApproved:        "Its review approved it, and something takes it on to its merge",
	WorkRuleApprovedFailing: "Its review approved it, but a check fails that holds its merge",
	WorkRuleAgentRunning:    "An agent of it runs",
	WorkRuleStepRunning:     "A step of its run is under way",
	WorkRuleOpenThread:      "Something of it is open, and nothing works on it",
	WorkRuleAway:            "It is away on a worker, which says how it stands",
	WorkRuleStalled:         "It made no progress, and neither Legato nor a nudge moved it",
	WorkRuleAgentQuiet:      "A working agent has called no tool for too long",
	WorkRuleAgentStopped:    "The agent a step waits for stopped",
	WorkRuleAuthorQuiet:     "The review's author stopped with answers open",
	WorkRuleAuthorAway:      "The review's author cannot be told anything",
	WorkRulePassSlow:        "A review pass takes longer than it may",
	WorkRulePassUnstarted:   "A review pass that nothing holds back has not started",
	WorkRuleChecksSlow:      "A check runs for much longer than it usually does",
	WorkRuleChecksFailing:   "Its author was told of failing checks and is not at work on them",
	WorkRuleApprovalMissing: "A clean review pass is not an approval on GitHub at the head it reviewed",
	WorkRuleStepPaused:      "A step of its run is paused",
}

// ruleText is a rule in words; a worker's is its worker's to have worked out.
func ruleText(rule string) string {
	if of, ok := strings.CutPrefix(rule, WorkRuleOfWorker); ok {
		return "Its worker worked it out: " + ruleText(of)
	}
	return nameOr(ruleTexts[rule], words(rule))
}

// workWhy is why an item is in its state.
func workWhy(f *WorkFacts, state *WorkState) WorkWhy {
	return WorkWhy{Rule: state.Rule, Text: ruleText(state.Rule), Facts: slices.Concat(f.cardLines(), f.prLines(), f.loopLines(), f.stepLines(), f.agentLines(), f.documentLines(), f.waitLines())}
}

func (f *WorkFacts) cardLines() []WorkLine {
	out := []WorkLine{{Text: "The card is in " + nameOr(f.Card.Column, "no column"), At: f.Card.EnteredAt}}
	if f.Away != nil {
		out = append(out, WorkLine{Text: f.Away.saidAs(nameOr(f.Away.View, f.Away.State)), At: f.Away.ReadAt})
	}
	if f.Handoff != nil {
		out = append(out, WorkLine{Text: fmt.Sprintf("Handed off by %s: %s", nameOr(f.Handoff.Main, "a main"), words(f.Handoff.State)), At: f.Handoff.CreatedAt})
	}
	if f.Park != nil {
		out = append(out, WorkLine{Text: "Parked: " + f.Park.Reason, At: f.Park.At})
	}
	return out
}

func (f *WorkFacts) prLines() []WorkLine {
	var out []WorkLine
	for i := range f.PRs {
		pr := &f.PRs[i]
		text := pr.name() + ": " + nameOr(pr.Verdict.Label, "not read yet")
		if failing := pr.failing(); failing != "" {
			text += " (" + failing + ")"
		}
		out = append(out, WorkLine{Text: text, At: pr.ReadAt})
	}
	return out
}

func (f *WorkFacts) loopLines() []WorkLine {
	var out []WorkLine
	for _, loop := range f.reviewLoops() {
		text := "Review loop of " + loop.numbers() + ": "
		switch {
		case !loop.Open:
			out = append(out, WorkLine{Text: text + words(nameOr(loop.Outcome, "ended")), At: loop.ClosedAt})
		case loop.Approved:
			out = append(out, WorkLine{Text: text + "approved", At: loop.ConfirmedAt})
		default:
			out = append(out, WorkLine{Text: text + loop.words()})
		}
	}
	return out
}

// numbers are a loop's pull requests.
func (loop *WorkLoopFact) numbers() string {
	var numbers []int
	for _, layer := range loop.Layers {
		numbers = append(numbers, layer.Number)
	}
	return prRange(numbers)
}

func (f *WorkFacts) stepLines() []WorkLine {
	var out []WorkLine
	for _, run := range f.Runs {
		for _, step := range run.Steps {
			out = append(out, WorkLine{Text: fmt.Sprintf("%s is %s, in %s", step.name(), words(step.Status), run.name()), At: step.StartedAt})
		}
	}
	return out
}

func (f *WorkFacts) agentLines() []WorkLine {
	var out []WorkLine
	for i := range f.Agents {
		agent := &f.Agents[i]
		does := nameOr(agent.Activity, "idle")
		if !agent.running() {
			does = agent.Status
		}
		out = append(out, WorkLine{Text: agent.name() + " is " + words(does), At: agent.ActivityAt})
	}
	return out
}

func (f *WorkFacts) documentLines() []WorkLine {
	var out []WorkLine
	for _, plan := range f.Plans {
		kind := "Plan"
		if plan.Design {
			kind = "Design"
		}
		out = append(out, WorkLine{Text: fmt.Sprintf("%s %q is %s", kind, plan.Title, words(plan.Status)), At: plan.UpdatedAt})
	}
	for _, brief := range f.Briefs {
		text := fmt.Sprintf("Review brief %d is %s", brief.Revision, words(brief.State))
		if brief.Pending > 0 {
			text += fmt.Sprintf(", %d of it waiting", brief.Pending)
		}
		out = append(out, WorkLine{Text: text, At: brief.EndedAt})
	}
	for _, ask := range f.Asks {
		out = append(out, WorkLine{Text: "Asked: " + ask.Title, At: ask.CreatedAt})
	}
	return out
}

func (f *WorkFacts) waitLines() []WorkLine {
	var out []WorkLine
	for _, c := range f.waits() {
		text := "Waits for " + c.Label
		if c.Reason != "" {
			text += ": " + c.Reason
		}
		out = append(out, WorkLine{Text: text})
	}
	return out
}

// workBecause are the facts a leading decision rests on, besides what it
// says itself; none for one that says all of it.
func workBecause(f *WorkFacts, state *WorkState) []WorkLine {
	d := state.Decision
	if d == nil || f.Away != nil {
		return nil
	}
	switch d.Kind {
	case WorkDecideStuck:
		return f.stuckLines(d.thread())
	case WorkDecideMerge, WorkDecideReview:
		return f.prDecisionLines(f.prNamed(d.thread()))
	case WorkDecideBrief:
		return f.briefLines(d.thread())
	}
	return nil
}

// briefLines say that a review waits for its brief.
func (f *WorkFacts) briefLines(id string) []WorkLine {
	if !f.gateWaitsOn(id) {
		return nil
	}
	return []WorkLine{{Text: "Its review waits for it before it goes on."}}
}

// prDecisionLines are where a pull request stands on GitHub, what its review
// loop says of its head, and who approved it.
func (f *WorkFacts) prDecisionLines(pr *WorkPRFact) []WorkLine {
	if pr == nil {
		return nil
	}
	out := []WorkLine{{Text: "GitHub: " + nameOr(pr.Verdict.Label, "not read yet"), At: pr.ReadAt}}
	if loop := f.loopOf(pr); loop != nil && f.loopAllows(pr) {
		out = append(out, WorkLine{Text: "Its review approved this head.", At: loop.stoppedAt()})
	}
	if len(pr.ApprovedBy) > 0 {
		out = append(out, WorkLine{Text: "Approved by " + strings.Join(pr.ApprovedBy, ", ") + "."})
	}
	for _, note := range pr.Verdict.Notes {
		out = append(out, WorkLine{Text: note})
	}
	return out
}

// stuckLines are what a stopped review last found, what it has not seen, and
// what it approved that stands (Show marks it: markCurrent).
func (f *WorkFacts) stuckLines(loopID string) []WorkLine {
	i := slices.IndexFunc(f.Loops, func(loop WorkLoopFact) bool { return loop.ID == loopID })
	if i < 0 {
		return nil
	}
	loop := &f.Loops[i]
	var out []WorkLine
	if n := len(loop.Passes); n > 0 && loop.Passes[n-1].Line != "" {
		last := loop.Passes[n-1]
		out = append(out, WorkLine{Text: fmt.Sprintf("Pass %d: %s", last.Pass, last.Line), At: last.EndedAt})
	}
	pushed := f.pushedSince(loop)
	for _, number := range pushed {
		out = append(out, WorkLine{Text: fmt.Sprintf("#%d was pushed to since; nothing has reviewed that.", number)})
	}
	var stand []int
	for _, layer := range loop.Layers {
		if layer.Approved {
			stand = append(stand, layer.Number)
		}
	}
	if len(stand) > 0 {
		out = append(out, WorkLine{Text: "Approvals on " + prRange(stand) + " stand."})
	}
	return out
}

// pushedSince are the open pull requests of the item that were pushed to
// since a loop's last pass read them.
func (f *WorkFacts) pushedSince(loop *WorkLoopFact) []int {
	var out []int
	for _, pr := range f.openPRs() {
		layer := loop.layer(pr)
		if layer != nil && layer.PinnedHead != "" && pr.Head != "" && pr.Head != layer.PinnedHead {
			out = append(out, pr.Number)
		}
	}
	return out
}
