package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the Reeve is told of the work items of the agents it watches
// (LEG-748): that one entered Needs you, or Stalled waiting for a nudge, or
// left them. Every other lane is told of by nobody: Mission Control and the
// work_items tool have it. The item is as the engine keeps it; nothing is
// worked out here.

// watchWork is a watched agent's work item as last seen. Place is where it
// was told to be: needs_you, stalled_nudge, or "" for anywhere else.
type watchWork struct {
	PromptID string `json:"prompt_id,omitempty"`
	Card     string `json:"card"`
	Place    string `json:"place,omitempty"`
}

// watchedItem is a card's work item now, nil for none.
func (w *ReeveWatcher) watchedItem(ctx context.Context, card string) (*WorkItem, error) {
	if card == "" {
		return nil, nil
	}
	rows, err := w.opts.Store.ListWorkItems(ctx, []string{card})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	item := workOfRow(rows[0])
	return &item, nil
}

// watchedCard is the work item a task's agent works on: what the owner rules
// say of its latest execution, else known, else the task when it is a card.
func (w *ReeveWatcher) watchedCard(ctx context.Context, taskID, known string) string {
	owners := newWorkOwners(w.opts.Store)
	if a, err := w.opts.Store.LatestAgentSessionForTask(ctx, taskID); err == nil && a != nil {
		if owner := owners.agentByID(ctx, a.ExecutionID); owner.Task != "" {
			return owner.Task
		}
	}
	if known != "" {
		return known
	}
	if task, err := w.opts.Store.GetWorkTask(ctx, taskID); err == nil && isWorkItem(task) {
		return taskID
	}
	return ""
}

// workPlace is where an item is, of the two places the Reeve is told of.
func workPlace(item *WorkItem) string {
	switch {
	case item == nil:
		return ""
	case item.Lane == WorkLaneNeedsYou:
		return WorkLaneNeedsYou
	case item.State == WorkStalledNudge:
		return WorkStalledNudge
	}
	return ""
}

// lookWork looks at the agent's work item; what was seen stands when it
// cannot be read.
func (w *ReeveWatcher) lookWork(ctx context.Context, taskID string, before *watchWork, seen *watchSeen) {
	known := ""
	if before != nil {
		known = before.Card
	}
	card := w.watchedCard(ctx, taskID, known)
	item, err := w.watchedItem(ctx, card)
	if err != nil {
		log.Printf("reeve: reading the work item of %s: %v", taskID, err)
		seen.Work, seen.unread = before, true
		return
	}
	seen.Work, seen.item = &watchWork{Card: card, Place: workPlace(item)}, item
	if item != nil && item.Decision != nil {
		if id, ok := strings.CutPrefix(item.Decision.Target, "/agents?approval="); ok {
			seen.Work.PromptID = id
		}
	}
}

// workNews is the event of an item that entered or left a place the Reeve is
// told of; what it was before the watch first looked is no news.
func workNews(before, now *watchWork, item *WorkItem, at time.Time) *WatchEvent {
	if before == nil || now == nil {
		return nil
	}
	from := before.Place
	if before.Card != now.Card {
		from = ""
	}
	if from == now.Place || before.PromptID != "" && now.Place == "" {
		return nil
	}
	e := &WatchEvent{TaskID: now.Card, Kind: WatchWork, At: at, From: from, To: now.Place, PromptID: now.PromptID}
	if item != nil {
		e.Key, e.Title, e.State, e.Detail, e.Act = item.Key, item.Title, item.State, clipRunes(item.Reason, reeveWatchLastMessage), item.act()
	}
	return e
}

// act is what is to be done about an item: its decision's verb, or the
// nudge's label; "" for nothing.
func (item *WorkItem) act() string {
	switch {
	case item.Decision != nil:
		return item.Decision.Verb
	case item.Stall != nil && item.Stall.Nudge != nil:
		return item.Stall.Nudge.Label
	}
	return ""
}

// workOver says a watch whose agent exited has nothing more to tell: its
// item is gone, done or parked, or it was not asked for.
func workOver(asked map[string]bool, item *WorkItem, unread bool) bool {
	if unread {
		return !asked[WatchWork]
	}
	return !asked[WatchWork] || item == nil || item.Lane == "" || item.Lane == WorkLaneDone
}

// workPlaceNames are the places as the Reeve is told of them.
var workPlaceNames = map[string]string{WorkLaneNeedsYou: "Needs you", WorkStalledNudge: "Stalled"}

// workLine tells of an item on one line: what it is, why, and where to open
// it. A title or a reason holds what others wrote, kept to the line.
func workLine(e WatchEvent) string {
	name := e.TaskID
	if e.Key != "" && e.Key != e.TaskID {
		name += " " + oneLine(e.Key)
	}
	if e.Title != "" {
		name += " (" + oneLine(e.Title) + ")"
	}
	said := workMoved(e)
	if e.passed {
		said, e.Act = said+", and has left since", ""
	}
	if e.Act != "" {
		said += ": " + oneLine(e.Act)
	}
	if e.Detail != "" {
		said += fmt.Sprintf(" (%q)", oneLine(e.Detail))
	}
	return fmt.Sprintf("- %s %s. [Open it](/mission/%s)\n", name, said, e.TaskID)
}

// workMoved says where an item went.
func workMoved(e WatchEvent) string {
	switch {
	case e.To == WorkLaneNeedsYou:
		return "entered Needs you"
	case e.To == WorkStalledNudge:
		return "stalled, and waits for a nudge"
	case e.State != "":
		return "left " + workPlaceNames[e.From] + ", now " + words(e.State)
	}
	return "left " + workPlaceNames[e.From]
}

// entered says its item went to place, and is there still.
func (e WatchEvent) entered(place string) bool {
	return e.Kind == WatchWork && e.To == place && !e.passed
}

// markPassed marks the events of items that have left again the place they
// entered, so nothing is asked about them. One that cannot be read stands.
func (w *ReeveWatcher) markPassed(ctx context.Context, events []WatchEvent) {
	for i := range events {
		e := &events[i]
		if e.Kind != WatchWork || e.To == "" {
			continue
		}
		item, err := w.watchedItem(ctx, e.TaskID)
		e.passed = err == nil && workPlace(item) != e.To
	}
}

// workBefore is the item as a watch last saw it. One whose agent came to
// another card has seen that where the other watches told it is.
func (w *ReeveWatcher) workBefore(ctx context.Context, taskID string, before, now *watchWork) *watchWork {
	if before == nil || now == nil || before.Card == now.Card {
		return before
	}
	watches, err := w.opts.Store.ListReeveWatches(ctx)
	if err != nil {
		return before
	}
	for _, watch := range watches {
		var seen watchSeen
		if watch.TaskID != taskID && slices.Contains(splitEvents(watch.Events), WatchWork) &&
			json.Unmarshal([]byte(watch.Seen), &seen) == nil && seen.Work != nil && seen.Work.Card == now.Card {
			return seen.Work
		}
	}
	return before
}

// queue queues what happened and keeps what was seen, both or neither, so a
// restart between them neither repeats nor loses news.
func (w *ReeveWatcher) queue(ctx context.Context, taskID string, events []WatchEvent, seen watchSeen) error {
	raw, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	news := store.ReeveWatchNews{TaskID: taskID, Seen: string(raw)}
	for _, e := range events {
		body, err := json.Marshal(e)
		if err != nil {
			return err
		}
		news.Bodies = append(news.Bodies, string(body))
		if e.Kind == WatchWork {
			news.Card, news.Place = e.TaskID, e.To
		}
	}
	return w.opts.Store.QueueReeveWatchNews(ctx, news)
}

// glanceCause is what of a running agent's glance says it needs somebody:
// its own state, a plan, its wait on the Reeve, or an item it posted.
func glanceCause(a store.AgentSession, reeveWait string) string {
	without := GlanceInput{Status: a.Status, Activity: a.Activity, Stage: a.WorkStage}
	switch {
	case Glance(without) == GlanceNeedsYou:
		return glanceAsks
	case a.PlanPending:
		return glancePlan
	case a.OpenItems > a.OpenDoneItems:
		return glanceItem
	case reeveWait == ReeveWaitUnanswered:
		return glanceReeve
	}
	return ""
}

const (
	glanceAsks  = "asks"
	glancePlan  = "plan"
	glanceItem  = "item"
	glanceReeve = "reeve"
)
