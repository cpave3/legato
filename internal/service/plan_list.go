package service

import (
	"context"
	"net/url"
	"regexp"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The groups of the Plans page (LEG-776).
const (
	// PlanGroupWaiting is a plan waiting for the operator: proposed, or
	// named by a workflow gate that waits.
	PlanGroupWaiting = "waiting"
	// PlanGroupRecent is any other plan changed in the last PlanRecentWindow.
	PlanGroupRecent = "recent"
	// PlanGroupOlder is the rest.
	PlanGroupOlder = "older"
)

// PlanRecentWindow is how long a changed plan stays in the recent group.
const PlanRecentWindow = 7 * 24 * time.Hour

// PlanListItem is a plan on the Plans page: in brief, its group, and the
// gate that waits on it, if any.
type PlanListItem struct {
	PlanQueueItem
	Group string    `json:"group"`
	Gate  *PlanGate `json:"gate,omitempty"`
}

// PlanGate is a workflow gate that waits for the operator's choice on a
// plan: the run, the step, what it asks and its options.
type PlanGate struct {
	RunID    string   `json:"run_id"`
	RunTitle string   `json:"run_title"`
	Step     string   `json:"step"`
	Title    string   `json:"title"`
	Options  []string `json:"options"`
}

// List is every plan, published ones included, for the Plans page: those
// waiting for the operator first, then those changed in the last 7 days,
// then the rest, each group newest first.
//
// A plan waits when it is proposed, or when a workflow gate that waits
// names it in its plan field. A gate that names none and links
// /plans/<id> in its details names that plan, for workflows written
// before the plan field. The plan queue (Queue, QueueCount) and Attention
// keep their meaning: a published plan is never a plan decision there,
// since the gate is a decision of its own.
func (p *PlanService) List(ctx context.Context) ([]PlanListItem, error) {
	plans, err := p.store.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	gates, err := p.waitingGates(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	groups := map[string][]PlanListItem{}
	for _, plan := range plans {
		brief, err := p.queueItem(ctx, plan)
		if err != nil {
			return nil, err
		}
		item := PlanListItem{PlanQueueItem: brief, Gate: gates[plan.ID]}
		switch {
		case plan.Status == "proposed" || item.Gate != nil:
			item.Group = PlanGroupWaiting
		case planChangedSince(plan.UpdatedAt, now.Add(-PlanRecentWindow)):
			item.Group = PlanGroupRecent
		default:
			item.Group = PlanGroupOlder
		}
		groups[item.Group] = append(groups[item.Group], item)
	}
	out := []PlanListItem{}
	for _, group := range []string{PlanGroupWaiting, PlanGroupRecent, PlanGroupOlder} {
		out = append(out, groups[group]...)
	}
	return out, nil
}

// waitingGates are the gates that wait, by the plan each names; of two on
// one plan, the older.
func (p *PlanService) waitingGates(ctx context.Context) (map[string]*PlanGate, error) {
	attempts, err := p.store.ListWaitingWorkflowAttemptsByExecutor(ctx, workflowengine.GateStepType)
	if err != nil {
		return nil, err
	}
	gates := map[string]*PlanGate{}
	runs := map[string]*store.WorkflowRunView{}
	for _, attempt := range attempts {
		view, read := runs[attempt.RunID]
		if !read {
			if view, err = p.store.GetWorkflowRun(ctx, attempt.RunID); err != nil {
				return nil, err
			}
			runs[attempt.RunID] = view
		}
		details, ok := gateDetailsAt(view, attempt.Path)
		if !ok {
			continue
		}
		gate := &PlanGate{RunID: attempt.RunID, RunTitle: view.Run.WorkflowTitle, Step: attempt.Path, Title: details.Title, Options: details.Options}
		for _, planID := range gatePlans(details) {
			if gates[planID] == nil {
				gates[planID] = gate
			}
		}
	}
	return gates, nil
}

// planLink is a link to a plan's page in Markdown: /plans/<id>.
var planLink = regexp.MustCompile(`/plans/([^/\s?#()<>"'\[\]]+)`)

// gatePlans are the plans a gate names: its plan field, else the plans its
// details link to.
func gatePlans(details GateDetails) []string {
	if details.Plan != "" {
		return []string{details.Plan}
	}
	var ids []string
	for _, match := range planLink.FindAllStringSubmatch(details.Body, -1) {
		if id, err := url.PathUnescape(match[1]); err == nil && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// planChangedSince says whether a plan's updated_at (SQLite's UTC
// datetime) is at or after since. A time it cannot read counts as recent,
// so a plan is never hidden for it.
func planChangedSince(updatedAt string, since time.Time) bool {
	for _, layout := range []string{time.DateTime, time.RFC3339Nano} {
		if at, err := time.Parse(layout, updatedAt); err == nil {
			return !at.Before(since)
		}
	}
	return true
}
