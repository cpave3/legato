package service

import (
	"context"
	"net/url"
	"strings"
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
	ids := make([]string, len(plans))
	for i, plan := range plans {
		ids[i] = plan.ID
	}
	gates, err := p.waitingGates(ctx, ids)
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
func (p *PlanService) waitingGates(ctx context.Context, planIDs []string) (map[string]*PlanGate, error) {
	return waitingGatesBy(ctx, p.store, func(details GateDetails) []string { return gatePlans(details, planIDs) })
}

// waitingGatesBy are the gates that wait, by each subject names gives
// them; of two on one subject, the older. The Plans and Designs pages
// share it.
func waitingGatesBy(ctx context.Context, s *store.Store, names func(GateDetails) []string) (map[string]*PlanGate, error) {
	attempts, err := s.ListWaitingWorkflowAttemptsByExecutor(ctx, workflowengine.GateStepType)
	if err != nil {
		return nil, err
	}
	gates := map[string]*PlanGate{}
	runs := map[string]*store.WorkflowRunView{}
	for _, attempt := range attempts {
		view, read := runs[attempt.RunID]
		if !read {
			if view, err = s.GetWorkflowRun(ctx, attempt.RunID); err != nil {
				return nil, err
			}
			runs[attempt.RunID] = view
		}
		details, ok := gateDetailsAt(view, attempt.Path)
		if !ok {
			continue
		}
		gate := &PlanGate{RunID: attempt.RunID, RunTitle: view.Run.WorkflowTitle, Step: attempt.Path, Title: details.Title, Options: details.Options}
		for _, id := range names(details) {
			if gates[id] == nil {
				gates[id] = gate
			}
		}
	}
	return gates, nil
}

// gatePlans are the plans a gate names: its plan field, else the plans its
// details link to as /plans/<id>.
func gatePlans(details GateDetails, planIDs []string) []string {
	if details.Plan != "" {
		return []string{details.Plan}
	}
	return linkedPlans(details.Body, planIDs)
}

// linkedPlans are the plans of planIDs that text links to as /plans/<id>,
// the ID written as is (as plan.publish's url output writes it) or
// path-escaped. A plan ID may hold any character, parentheses included,
// so each link is matched against the IDs themselves, the longest that the
// link holds in full, never cut at a character a pattern guesses ends it.
func linkedPlans(text string, planIDs []string) []string {
	var found []string
	for rest := text; ; {
		at := strings.Index(rest, planLinkPrefix)
		if at < 0 {
			return found
		}
		rest = rest[at+len(planLinkPrefix):]
		best, length := "", 0
		for _, id := range planIDs {
			for _, written := range []string{id, url.PathEscape(id)} {
				if len(written) > length && strings.HasPrefix(rest, written) && linkEndsAt(rest, len(written)) {
					best, length = id, len(written)
				}
			}
		}
		if best != "" {
			found = append(found, best)
		}
	}
}

const planLinkPrefix = "/plans/"

// linkEndsAt says whether a link's destination can end at i: the end of
// the text, or a character that ends a link or starts its query, fragment
// or a further path segment.
func linkEndsAt(text string, i int) bool {
	return i == len(text) || strings.ContainsRune(" \t\r\n)>\"'`]?#/,.;", rune(text[i]))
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
