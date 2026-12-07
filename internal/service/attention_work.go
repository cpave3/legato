package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The work in Attention (LEG-747): the decision that leads each work item in
// Needs you, one item each with the decision's ID as its source key, as the
// state engine keeps it. It judges nothing. A question or an approval with a
// record of its own (an approval, an open operator item) is that record's
// item, and has none here.

// WorkAttentionProducer is the producer of the work's decisions and of the
// threads tied to no work.
const WorkAttentionProducer = "work"

// WorkAttentionEvents are the events the producer reconciles on: the engine's
// writes and sweeps, and what may tie a thread to work or untie it.
var WorkAttentionEvents = []events.EventType{events.EventWorkItemsChanged, events.EventWorkflowChanged, events.EventPlanChanged, events.EventDesignChanged}

// The signals of the decisions, one for each kind (workDecisionSignal), and of
// a thread tied to no work that waits for someone.
const (
	workSignalPrefix = "work_"

	AttentionSignalWorkQuestion = workSignalPrefix + WorkDecideQuestion
	AttentionSignalWorkApproval = workSignalPrefix + WorkDecideApproval
	AttentionSignalWorkPlan     = workSignalPrefix + WorkDecidePlan
	// AttentionSignalWorkDesign is a plan-kind decision on a design
	// (LEG-768), told apart so it is drawn as a design.
	AttentionSignalWorkDesign    = workSignalPrefix + "design"
	AttentionSignalWorkBrief     = workSignalPrefix + WorkDecideBrief
	AttentionSignalWorkGate      = workSignalPrefix + WorkDecideGate
	AttentionSignalWorkManual    = workSignalPrefix + WorkDecideManualStep
	AttentionSignalWorkStuck     = workSignalPrefix + WorkDecideStuck
	AttentionSignalWorkMerge     = workSignalPrefix + WorkDecideMerge
	AttentionSignalWorkReview    = workSignalPrefix + WorkDecideReview
	AttentionSignalWorkBringHome = workSignalPrefix + WorkDecideBringHome
	AttentionSignalWorkStall     = workSignalPrefix + WorkDecideStall
	AttentionSignalWorkCycle     = workSignalPrefix + WorkDecideCycle
	AttentionSignalWorkAway      = workSignalPrefix + WorkDecideAway

	AttentionSignalWorkUntied = "work_untied"
)

// workSignalGroups are the rail groups of the work's signals: the group the
// kinds they replace were switched with.
var workSignalGroups = map[string]string{
	AttentionSignalWorkQuestion: "agents", AttentionSignalWorkApproval: "approvals", AttentionSignalWorkAway: "agents",
	AttentionSignalWorkPlan: "plans", AttentionSignalWorkDesign: "plans",
	AttentionSignalWorkBrief: "workflows", AttentionSignalWorkGate: "workflows", AttentionSignalWorkManual: "workflows", AttentionSignalWorkStuck: "workflows",
	AttentionSignalWorkStall: "workflows", AttentionSignalWorkCycle: "workflows", AttentionSignalWorkUntied: "workflows",
	AttentionSignalWorkMerge: "merge", AttentionSignalWorkReview: "merge",
	AttentionSignalWorkBringHome: "review",
}

// workDecisionSignal is the signal of a kind of decision. A kind this Legato
// does not know, which a newer worker sent, is one to take there.
func workDecisionSignal(kind string) string {
	if signal := workSignalPrefix + kind; signal != AttentionSignalWorkUntied && workSignalGroups[signal] != "" {
		return signal
	}
	return AttentionSignalWorkAway
}

// workAttentionSignal is a decision's signal: its kind's, but a design's
// verdict is drawn as a design's.
func workAttentionSignal(d *WorkDecision) string {
	if d.Kind == WorkDecidePlan && strings.HasPrefix(d.ID, WorkDecidePlan+":"+WorkDesignPrefix) {
		return AttentionSignalWorkDesign
	}
	return workDecisionSignal(d.Kind)
}

// isWorkDecision says a signal is a decision's.
func isWorkDecision(signal string) bool {
	return workSignalGroups[signal] != "" && signal != AttentionSignalWorkUntied
}

// AttentionWork is the work as Attention reads it: what is kept, in any
// process (WorkEngine).
type AttentionWork interface {
	List(ctx context.Context) (WorkItems, error)
}

// WorkAttentionAdapter is the producer. It has no handler: a decision is
// acted on where Mission Control acts on it.
type WorkAttentionAdapter struct {
	work AttentionWork
	db   *store.Store
	// Now is the clock: of how long a failed run is listed, and of how long
	// the Reeve has to answer. ReeveWakes says a message starts the Reeve
	// (reeve.watch.wake).
	Now        func() time.Time
	ReeveWakes bool
}

func NewWorkAttentionAdapter(work AttentionWork, db *store.Store) *WorkAttentionAdapter {
	return &WorkAttentionAdapter{work: work, db: db, Now: time.Now}
}

func (a *WorkAttentionAdapter) Producer() string { return WorkAttentionProducer }

// Snapshot is the same in every process: what is known only as an item is
// served (what it unblocks, whether it is last known) is joined as the list is
// (AttentionService.List). Work that cannot be read is no empty snapshot.
func (a *WorkAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	if a.work == nil {
		return nil, errors.New("no state engine to read the work from")
	}
	items, err := a.work.List(ctx)
	if err != nil {
		return nil, err
	}
	// An eval task is no work item, and its threads are tied to no card
	// and listed as untied by none (IsEval).
	marks, err := ReadEvalMarks(ctx, a.db)
	if err != nil {
		return nil, err
	}
	var out []AttentionInput
	seen := map[string]bool{}
	for i := range items.Items {
		item := &items.Items[i]
		if marks.IsEval(item.TaskID) {
			continue
		}
		d := item.led()
		if d == nil || item.recorded(d) {
			continue
		}
		if in := workAttentionInput(item, d); !seen[in.SourceKey] {
			seen[in.SourceKey] = true
			out = append(out, in)
		}
	}
	untied, err := a.untied(ctx, marks)
	return append(out, untied...), err
}

// led is the decision of an item in Needs you, nil for another.
func (item *WorkItem) led() *WorkDecision {
	if item.Lane != WorkLaneNeedsYou {
		return nil
	}
	return item.Decision
}

// recorded says a decision of the item is answered at a record here: an
// approval, or an operator item. One of a worker's is on that worker.
func (item *WorkItem) recorded(d *WorkDecision) bool {
	return item.Worker == nil && d.asked() == 0 && d.On.ID != ""
}

// entryKey is the source key of a decision's entry: its ID, with its card's
// before it when the ID is a worker's own, which may be one here too.
func (item *WorkItem) entryKey(d *WorkDecision) string {
	return workEntryKey(item.TaskID, item.Worker != nil, d)
}

func workEntryKey(taskID string, away bool, d *WorkDecision) string {
	if !away || d.Kind == WorkDecideBringHome || d.Kind == WorkDecideAway {
		return d.ID
	}
	return "away:" + taskID + ":" + d.ID
}

func workAttentionInput(item *WorkItem, d *WorkDecision) AttentionInput {
	return AttentionInput{
		SignalKind: workAttentionSignal(d), SourceKey: item.entryKey(d), SourceRevision: workAttentionRevision(d),
		TaskID: item.TaskID, Title: cmp.Or(item.Title, item.Key), Reason: item.why(d), Category: "work", Urgency: "normal",
		Navigation: AttentionNavigation{Kind: "work_item", Target: item.TaskID},
		Actions: []AttentionAction{
			{ID: "decide", Label: d.Verb, Kind: "navigate", Intent: "primary", Href: item.opens(d)},
			{ID: "open", Label: "Open " + item.Key, Kind: "navigate", Href: workItemPath(item.TaskID)},
		},
	}
}

// why is what a row of Needs you says of a decision.
func (item *WorkItem) why(d *WorkDecision) string { return cmp.Or(d.Reason, item.Reason, d.Verb) }

// opens is where a decision is taken from here, as Mission Control opens it:
// its target, or the card's row in the Away lane for a page of its worker's,
// with what can be done of it here.
func (item *WorkItem) opens(d *WorkDecision) string {
	if item.Worker != nil && strings.HasPrefix(d.Target, "/") && d.Kind != WorkDecideBringHome && d.Kind != WorkDecideAway {
		return onBoard(item.TaskID)
	}
	return d.Target
}

// workItemPath is a work item's own page.
func workItemPath(taskID string) string { return "/mission/" + taskID }

// workAttentionRevision moves with what is asked.
func workAttentionRevision(d *WorkDecision) string {
	parts := []string{d.Verb, d.Target, d.Reason}
	for _, choice := range d.Choices {
		parts = append(parts, choice.ID, choice.Label)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return d.Since.UTC().Format(time.RFC3339) + ":" + hex.EncodeToString(sum[:6])
}

// hasRecords says a producer's items are records that may be decisions.
func hasRecords(producer string) bool {
	return producer == "approvals" || producer == OperatorItemsAttentionProducer
}

// untiedFailedFor is how long a failed run tied to no work is listed.
const untiedFailedFor = 7 * 24 * time.Hour

// untied are the threads tied to no work that wait for someone, from what is
// recorded of each alone: Mission Control's untied lane has no state for them.
func (a *WorkAttentionAdapter) untied(ctx context.Context, marks EvalMarks) ([]AttentionInput, error) {
	asks, err := a.db.ListUntiedAsks(ctx, a.Now().Add(-untiedFailedFor))
	if err != nil {
		return nil, err
	}
	asks = slices.DeleteFunc(asks, func(ask store.UntiedAsk) bool { return marks.IsEvalUntied(ask.Kind, ask.ThreadID, ask.Page) })
	agents, err := a.askingAgents(ctx, asks)
	if err != nil {
		return nil, err
	}
	out := make([]AttentionInput, 0, len(asks))
	for _, ask := range asks {
		if ask.Kind == store.WorkLinkAgent {
			if ask.Detail = agents[ask.ThreadID]; ask.Detail == "" {
				continue
			}
		}
		out = append(out, untiedInput(ask))
	}
	return out, nil
}

// askingAgents are the untied agents that wait for the operator, by execution,
// and what they wait for: an answer at their prompt, or one the Reeve did not
// give. One the Reeve still has is the Reeve's.
func (a *WorkAttentionAdapter) askingAgents(ctx context.Context, asks []store.UntiedAsk) (map[string]string, error) {
	if !slices.ContainsFunc(asks, func(ask store.UntiedAsk) bool { return ask.Kind == store.WorkLinkAgent }) {
		return nil, nil
	}
	sessions, err := a.db.ListAgentSessions(ctx)
	if err != nil {
		return nil, err
	}
	reachable := sync.OnceValue(func() bool { return reeveReachableIn(ctx, a.db, a.ReeveWakes) })
	out := map[string]string{}
	for _, s := range sessions {
		_, wait := sessionReeveWait(s, reachable, a.Now())
		stopped := s.Activity == "" || s.Activity == store.ActivityWaiting
		switch glance := Glance(GlanceInput{Status: s.Status, Activity: s.Activity, Stage: s.WorkStage, ReeveWait: wait}); {
		case glance != GlanceNeedsYou || !stopped || wait == ReeveWaitOpen:
		case wait == ReeveWaitUnanswered:
			out[s.ExecutionID] = "The agent asked the Reeve a question it has not answered"
		default:
			out[s.ExecutionID] = "The agent waits for your answer"
		}
	}
	return out, nil
}

// IsEvalUntied says an untied thread is an eval's: a run of one, a loop of
// one's run (page), or an agent on an eval task (page). Its item would name
// no task for the registry to check.
func (marks EvalMarks) IsEvalUntied(kind, thread, page string) bool {
	switch kind {
	case store.WorkLinkRun:
		return marks.IsEvalRun(thread)
	case store.WorkLinkLoop:
		return marks.IsEvalRun(page)
	case store.WorkLinkAgent:
		return marks.IsEval(page)
	}
	return false
}

// untiedKey opens the source keys of untied threads, untiedAgentKey an agent's.
const (
	untiedKey      = "untied:"
	untiedAgentKey = untiedKey + store.WorkLinkAgent + ":"
)

func untiedInput(ask store.UntiedAsk) AttentionInput {
	page, label := untiedPage(ask)
	in := AttentionInput{
		SignalKind: AttentionSignalWorkUntied, SourceKey: untiedKey + ask.Kind + ":" + ask.ThreadID, SourceRevision: ask.Mark,
		Title: cmp.Or(ask.Title, ask.ThreadID), Reason: untiedReason(ask) + untiedWhy(ask), Detail: ask.Detail, Category: "work", Urgency: "normal",
		Navigation: page.navigation, Actions: []AttentionAction{{ID: "open", Label: label, Kind: "navigate", Intent: "primary", Href: page.href}},
	}
	if ask.At == store.UntiedRunFailed {
		in.SignalKind = AttentionSignalWorkflowFailed
	}
	if ask.At != store.UntiedRunFailed && ask.At != store.UntiedLoopStuck {
		in.Detail = ""
	}
	return in
}

func untiedWhy(ask store.UntiedAsk) string {
	if ask.Archived {
		return "; its card is archived"
	}
	return "; it is tied to no card"
}

type untiedWhere struct {
	navigation AttentionNavigation
	href       string
}

// untiedPage is the page of an untied thread, and its button's words.
func untiedPage(ask store.UntiedAsk) (untiedWhere, string) {
	run := func(id string) untiedWhere {
		return untiedWhere{AttentionNavigation{Kind: "workflow_run", Target: id}, onRun(id)}
	}
	switch ask.Kind {
	case store.WorkLinkRun:
		return run(ask.ThreadID), "Open run"
	case store.WorkLinkLoop:
		if ask.Page != "" {
			return run(ask.Page), "Open run"
		}
		return untiedWhere{AttentionNavigation{Kind: "work", Target: "untied"}, "/shipping"}, "Open Shipping"
	case store.WorkLinkAgent:
		return untiedWhere{AttentionNavigation{Kind: "agent", Target: ask.Page}, onAgent(ask.Page)}, "Open agent"
	case store.WorkLinkPlan:
		return untiedWhere{AttentionNavigation{Kind: "plan", Target: ask.ThreadID}, "/plans/" + ask.ThreadID}, "Open plan"
	case store.WorkLinkBrief:
		return untiedWhere{AttentionNavigation{Kind: "work", Target: "untied"}, "/review/brief/" + ask.Page}, "Open brief"
	}
	return untiedWhere{AttentionNavigation{Kind: "task", Target: ask.Page}, onBoard(ask.Page)}, "Open task"
}

func untiedReason(ask store.UntiedAsk) string {
	switch ask.At {
	case store.UntiedAtStep:
		return map[string]string{
			store.WorkflowWaitsAtGate: "The run asks you to choose", store.WorkflowWaitsAtManualStep: "The run waits at a manual step",
			store.WorkflowWaitsPaused: "The run is paused at a step that failed",
		}[ask.Detail]
	case store.UntiedRunFailed:
		return "The run failed"
	case store.UntiedLoopStuck:
		return "The review stopped"
	case store.UntiedAgentAsks:
		return ask.Detail
	case store.UntiedPlan:
		return "The plan waits for your verdict"
	case store.UntiedBrief:
		return "The review brief has things for you"
	}
	return fmt.Sprintf("The handoff is %s on its worker", ask.Detail)
}
