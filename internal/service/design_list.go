package service

import (
	"context"
	"errors"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The groups of the Designs page (LEG-792), as the Plans page's.
const (
	// DesignGroupWaiting is a design waiting for the operator: proposed, or
	// named by a workflow gate that waits (LEG-780).
	DesignGroupWaiting = PlanGroupWaiting
	// DesignGroupRecent is any other design changed in the last
	// PlanRecentWindow.
	DesignGroupRecent = PlanGroupRecent
	// DesignGroupOlder is the rest.
	DesignGroupOlder = PlanGroupOlder
)

// DesignPageItem is a design on the Designs page: in brief, its task's key
// and title, its group, and the gate that waits on it, if any.
type DesignPageItem struct {
	DesignListItem
	TaskKey      string    `json:"task_key"`
	TaskTitle    string    `json:"task_title"`
	TaskArchived bool      `json:"task_archived,omitempty"`
	Group        string    `json:"group"`
	Gate         *PlanGate `json:"gate,omitempty"`
}

// List is every design, for the Designs page: those waiting for the
// operator first, then those changed in the last 7 days, then the rest,
// each group newest first. Designs on Done and archived tasks are listed
// too: the page is how a decided design is found again.
//
// A design waits when it is proposed, or when a workflow gate that waits
// names it in its design field. Proposed (GET /api/designs) keeps its
// meaning.
func (d *DesignService) List(ctx context.Context) ([]DesignPageItem, error) {
	designs, gates, err := d.listed(ctx)
	if err != nil {
		return nil, err
	}
	briefs, err := d.listItems(ctx, designs)
	if err != nil {
		return nil, err
	}
	since := time.Now().UTC().Add(-PlanRecentWindow)
	tasks := map[string]*store.Task{}
	groups := map[string][]DesignPageItem{}
	for i, design := range designs {
		item := DesignPageItem{DesignListItem: briefs[i], TaskKey: design.TaskID, Gate: gates[design.ID]}
		task, read := tasks[design.TaskID]
		if !read {
			task, err = d.store.GetTask(ctx, design.TaskID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			tasks[design.TaskID] = task
		}
		if task != nil {
			item.TaskKey, item.TaskTitle, item.TaskArchived = cardKey(task), task.Title, task.ArchivedAt != nil
		}
		item.Group = designGroup(design, item.Gate != nil, since)
		groups[item.Group] = append(groups[item.Group], item)
	}
	out := []DesignPageItem{}
	for _, group := range []string{DesignGroupWaiting, DesignGroupRecent, DesignGroupOlder} {
		out = append(out, groups[group]...)
	}
	return out, nil
}

// WaitingCount is how many designs wait for the operator, the rail's count:
// the Designs page's Waiting for you group.
func (d *DesignService) WaitingCount(ctx context.Context) (int, error) {
	designs, gates, err := d.listed(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, design := range designs {
		if designGroup(design, gates[design.ID] != nil, time.Time{}) == DesignGroupWaiting {
			n++
		}
	}
	return n, nil
}

// listed is every design, newest first, and the gates that wait on them.
func (d *DesignService) listed(ctx context.Context) ([]store.Design, map[string]*PlanGate, error) {
	designs, err := d.store.ListDesigns(ctx)
	if err != nil {
		return nil, nil, err
	}
	gates, err := waitingGatesBy(ctx, d.store, func(details GateDetails) []string {
		if details.Design == "" {
			return nil
		}
		return []string{details.Design}
	})
	return designs, gates, err
}

func designGroup(design store.Design, gated bool, recentSince time.Time) string {
	switch {
	case design.Status == DesignProposed || gated:
		return DesignGroupWaiting
	case planChangedSince(design.UpdatedAt, recentSince):
		return DesignGroupRecent
	default:
		return DesignGroupOlder
	}
}
