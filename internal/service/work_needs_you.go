package service

import (
	"cmp"
	"fmt"
	"slices"
)

// Needs you as it is served (LEG-742): the decisions, ranked by what they
// free, those that rest on a source past its budget apart from the rest.

// WorkNeedsYouRows are the items in Needs you, by task ID.
type WorkNeedsYouRows struct {
	// Min is how many need the operator for sure, Max with those last known.
	// Certain says nothing else may: every source is within its budget. With
	// Max 0 and Certain alone, nothing needs the operator.
	Min     int  `json:"min"`
	Max     int  `json:"max"`
	Certain bool `json:"certain"`
	// Items are ranked; MayNeedYou, last known, are not (in order of keys).
	Items      []string `json:"items"`
	MayNeedYou []string `json:"may_need_you"`
	// Next is what likely needs the operator next, nil for nothing that can
	// be told.
	Next *WorkNext `json:"next,omitempty"`
}

// WorkNext is an item that likely needs the operator next, and how: "merge
// LEG-7, after review pass 2".
type WorkNext struct {
	TaskID string `json:"task_id"`
	Key    string `json:"key"`
	Text   string `json:"text"`
}

// nextLikely is what likely needs the operator next: an item that lands,
// unless GitHub merges it, then one in review, the furthest first, then what
// has waited longest.
func nextLikely(items []WorkItem) *WorkNext {
	var next *WorkItem
	for i := range items {
		if item := &items[i]; item.mayComeNext() && (next == nil || compareNext(item, next) < 0) {
			next = item
		}
	}
	if next == nil {
		return nil
	}
	return &WorkNext{TaskID: next.TaskID, Key: next.Key, Text: "merge " + next.Key + ", " + next.comesAfter()}
}

func (item *WorkItem) mayComeNext() bool {
	return item.State == WorkInReview || (item.State == WorkLanding && item.Rule != WorkRuleMergesItself)
}

func (item *WorkItem) comesAfter() string {
	switch {
	case item.State != WorkInReview:
		return "once it is ready"
	case item.Pass > 0:
		return fmt.Sprintf("after review pass %d", item.Pass)
	}
	return "after its review"
}

func compareNext(a, b *WorkItem) int {
	lands := func(item *WorkItem) int {
		if item.State == WorkLanding {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(lands(a), lands(b)), cmp.Compare(b.Pass, a.Pass), a.LastProgressAt.Compare(b.LastProgressAt), cmp.Compare(a.Key, b.Key))
}

// workDecisionRests are the sources a kind of decision rests on, besides the
// agents and runs, which every one does.
var workDecisionRests = map[string][]string{
	WorkDecideMerge: {WorkSourceGitHub}, WorkDecideReview: {WorkSourceGitHub},
	WorkDecideBringHome: {WorkSourceWorker}, WorkDecideAway: {WorkSourceWorker},
}

// lastKnown says the item's decision rests on a source past its budget.
func (item *WorkItem) lastKnown() bool {
	return item.Decision != nil && item.restsOnBehind(item.Decision)
}

func (item *WorkItem) restsOnBehind(d *WorkDecision) bool {
	rests := append([]string{WorkSourceAgents, WorkSourceRuns}, workDecisionRests[d.Kind]...)
	if d.GitHub {
		rests = append(rests, WorkSourceGitHub)
	}
	if item.Worker != nil {
		rests = append(rests, WorkSourceWorker)
	}
	return slices.ContainsFunc(rests, func(name string) bool { return slices.Contains(item.Behind, name) })
}

// decided gives an item's decisions what is known only as it is served, acts
// being what was pressed of them. The item's own are left as they are kept.
func (item *WorkItem) decided(acts workActs) {
	if item.Decision == nil {
		return
	}
	lead := *item.Decision
	lead.Unblocks, lead.LastKnown = &item.Unblocks, item.restsOnBehind(&lead)
	lead.Waiting = acts.waiting(item, &lead)
	item.Decision, item.Also = &lead, slices.Clone(item.Also)
	for i := range item.Also {
		item.Also[i].LastKnown = item.restsOnBehind(&item.Also[i])
		item.Also[i].Waiting = acts.waiting(item, &item.Also[i])
	}
}

// needsYou are the rows of Needs you.
func needsYou(items []WorkItem) WorkNeedsYouRows {
	rows := WorkNeedsYouRows{Items: []string{}, MayNeedYou: []string{}}
	var sure, may []*WorkItem
	for i := range items {
		switch item := &items[i]; {
		case item.Decision == nil || item.Lane != WorkLaneNeedsYou:
		case item.lastKnown():
			may = append(may, item)
		default:
			sure = append(sure, item)
		}
	}
	slices.SortFunc(sure, func(a, b *WorkItem) int {
		return cmp.Or(cmp.Compare(b.Unblocks.Count, a.Unblocks.Count), a.Decision.Since.Compare(b.Decision.Since), cmp.Compare(a.Key, b.Key), cmp.Compare(a.TaskID, b.TaskID))
	})
	slices.SortFunc(may, func(a, b *WorkItem) int { return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.TaskID, b.TaskID)) })
	for _, item := range sure {
		rows.Items = append(rows.Items, item.TaskID)
	}
	for _, item := range may {
		rows.MayNeedYou = append(rows.MayNeedYou, item.TaskID)
	}
	rows.Min, rows.Max, rows.Next = len(sure), len(sure)+len(may), nextLikely(items)
	return rows
}
