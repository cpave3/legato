package service

import (
	"cmp"
	"slices"
)

// Downstream (LEG-740): what waits for an item, by the unmet conditions of
// the others, worked out as the items are served. A decision's (LEG-742) is
// its item's.

// WorkUnblocks are the distinct items in flight that wait for something,
// those that wait for it directly first, then those through them.
type WorkUnblocks struct {
	Count int             `json:"count"`
	Items []WorkUnblocked `json:"items"`
}

// WorkUnblocked is an item that waits, directly or through others.
type WorkUnblocked struct {
	TaskID string `json:"task_id"`
	Key    string `json:"key"`
	Title  string `json:"title,omitempty"`
	State  string `json:"state"`
	Lane   string `json:"lane"`
	Direct bool   `json:"direct"`
}

// WorkBlockGroup is a condition that items of the Blocked lane wait for, with
// every item that does: the item it is of, nil for none, and the state that
// one is in.
type WorkBlockGroup struct {
	Predicate string           `json:"predicate"`
	Target    string           `json:"target"`
	Label     string           `json:"label"`
	Of        *WorkBlockedItem `json:"of,omitempty"`
	Unblocks  WorkUnblocks     `json:"unblocks"`
}

// WorkBlockedItem is the item a group waits for something of; its state and
// lane are "" for one that is not served.
type WorkBlockedItem struct {
	WorkConditionOf
	Title string `json:"title,omitempty"`
	State string `json:"state,omitempty"`
	Lane  string `json:"lane,omitempty"`
}

// workTarget is what a condition names.
type workTarget struct{ predicate, target string }

// workWaiting is which items wait for what.
type workWaiting struct {
	items map[string]*WorkItem
	// ofItem are the items that wait for something of an item, onTarget
	// those that wait for one target, each in order of their keys; labels
	// is a condition of each target.
	ofItem   map[string][]*WorkItem
	onTarget map[workTarget][]*WorkItem
	labels   map[workTarget]WorkCondition
}

func newWorkWaiting(items []WorkItem) *workWaiting {
	w := &workWaiting{items: map[string]*WorkItem{}, ofItem: map[string][]*WorkItem{}, onTarget: map[workTarget][]*WorkItem{}, labels: map[workTarget]WorkCondition{}}
	byKey := make([]*WorkItem, 0, len(items))
	for i := range items {
		byKey = append(byKey, &items[i])
		w.items[items[i].TaskID] = &items[i]
	}
	slices.SortFunc(byKey, func(a, b *WorkItem) int { return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.TaskID, b.TaskID)) })
	for _, item := range byKey {
		w.add(item)
	}
	return w
}

func (w *workWaiting) add(item *WorkItem) {
	for _, c := range unmetOf(item.Conditions) {
		on := workTarget{c.Predicate, c.Target}
		w.labels[on] = c
		w.onTarget[on] = addWaiting(w.onTarget[on], item)
		if c.Of != nil {
			w.ofItem[c.Of.TaskID] = addWaiting(w.ofItem[c.Of.TaskID], item)
		}
	}
}

func addWaiting(waiting []*WorkItem, item *WorkItem) []*WorkItem {
	if slices.Contains(waiting, item) {
		return waiting
	}
	return append(waiting, item)
}

// of is what waits for something of an item.
func (w *workWaiting) of(taskID string) WorkUnblocks {
	return w.through(w.ofItem[taskID], taskID)
}

// on is what waits for one target, but for the item that is of.
func (w *workWaiting) on(target workTarget) WorkUnblocks {
	but := ""
	if of := w.labels[target].Of; of != nil {
		but = of.TaskID
	}
	return w.through(w.onTarget[target], but)
}

// through are items that wait, and those that wait for them in turn, but for
// one. An item in no lane counts for nothing itself.
func (w *workWaiting) through(direct []*WorkItem, but string) WorkUnblocks {
	out := WorkUnblocks{Items: []WorkUnblocked{}}
	seen := map[string]bool{but: true}
	next := slices.Clone(direct)
	for n := 0; n < len(next); n++ {
		item := next[n]
		if seen[item.TaskID] {
			continue
		}
		seen[item.TaskID] = true
		if item.Lane != "" {
			out.Items = append(out.Items, WorkUnblocked{TaskID: item.TaskID, Key: item.Key, Title: item.Title, State: item.State, Lane: item.Lane, Direct: n < len(direct)})
		}
		next = append(next, w.ofItem[item.TaskID]...)
	}
	out.Count = len(out.Items)
	return out
}

// groups are the Blocked lane's items by what clears them, what frees most
// first.
func (w *workWaiting) groups() []WorkBlockGroup {
	out := []WorkBlockGroup{}
	for on, items := range w.onTarget {
		if !slices.ContainsFunc(items, func(item *WorkItem) bool { return item.Lane == WorkLaneBlocked }) {
			continue
		}
		c := w.labels[on]
		group := WorkBlockGroup{Predicate: on.predicate, Target: on.target, Label: cmp.Or(c.Label, c.Target), Unblocks: w.on(on)}
		if c.Of != nil {
			group.Of = &WorkBlockedItem{WorkConditionOf: *c.Of}
			if of := w.items[c.Of.TaskID]; of != nil {
				group.Of.Title, group.Of.State, group.Of.Lane = of.Title, of.State, of.Lane
			}
		}
		out = append(out, group)
	}
	slices.SortFunc(out, func(a, b WorkBlockGroup) int {
		return cmp.Or(cmp.Compare(b.Unblocks.Count, a.Unblocks.Count), cmp.Compare(a.Predicate, b.Predicate), cmp.Compare(a.Target, b.Target))
	})
	return out
}

// addUnblocks gives each item what it unblocks.
func addUnblocks(items []WorkItem) {
	w := newWorkWaiting(items)
	for id, item := range w.items {
		item.Unblocks = w.of(id)
	}
}
