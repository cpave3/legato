package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// ReeveWatcher tells the Reeve what the agents it watches do: when one's
// work item enters or leaves Needs you or Stalled, and when one waits for
// the operator, errors, exits or adds a note (docs/ai/reeve.md § Watching
// agents). Watches and the events not told yet
// are kept in the database, so a restart of Legato or of the Reeve loses
// nothing. Check runs in the process that serves the broker.
type ReeveWatcher struct {
	checkMu sync.Mutex
	opts    ReeveWatcherOptions
	// waitsAt is the last check's time, from which a wait on the Reeve
	// going unanswered is told once.
	waitsMu sync.Mutex
	waitsAt time.Time
}

// ReeveWatchSettings are the reeve.watch.* settings, read at each check.
type ReeveWatchSettings struct {
	// Settle is how long an agent must stay idle before the Reeve is told
	// (30 s when zero).
	Settle time.Duration
	// Wake starts or resumes the Reeve to tell it, when no session is
	// running; off, events wait for the next session.
	Wake bool
	// Started watches every agent the Reeve's change sets start or
	// message.
	Started bool
}

// ReeveWatcherOptions wire a watcher.
type ReeveWatcherOptions struct {
	Store *store.Store
	// Deliver sends the Reeve a message: into the running session,
	// resuming a suspended one, or starting one (ReeveService.Message).
	// The watcher calls it only when the Reeve is between turns, or when
	// none runs and Wake is on.
	Deliver func(ctx context.Context, text string) error
	// Conversation is the end of an agent's conversation, for its last
	// message, what it asks and what still runs; nil, or an error (an agent
	// with no native endpoint), leaves them out.
	Conversation func(ctx context.Context, taskID string) (*ConversationTail, error)
	Settings     func(ctx context.Context) ReeveWatchSettings
	Now          func() time.Time
	// OnMission says the operator is on Mission Control now; nil is never.
	OnMission func() bool
	// WaitsDue is called when an agent's wait on the Reeve goes unanswered
	// between two checks (NotifyReeveWaitChanged when nil).
	WaitsDue func()
}

// NewReeveWatcher makes a watcher.
func NewReeveWatcher(opts ReeveWatcherOptions) *ReeveWatcher {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Settings == nil {
		opts.Settings = func(context.Context) ReeveWatchSettings { return ReeveWatchSettings{Started: true} }
	}
	if opts.OnMission == nil {
		opts.OnMission = func() bool { return false }
	}
	if opts.WaitsDue == nil {
		opts.WaitsDue = func() { NotifyReeveWaitChanged("") }
	}
	return &ReeveWatcher{opts: opts}
}

// The events a watch can ask for.
const (
	// WatchWork is a change of its work item's place (reeve_watch_work.go).
	WatchWork    = "work"
	WatchWaiting = "waiting"
	WatchError   = "error"
	WatchExited  = "exited"
	WatchNote    = "note"
	// WatchIdle is an agent that ended its turn, asked for by a Reeve whose
	// next step waits for that.
	WatchIdle = "idle"
	// WatchStage is a change in the agent's stage (docs/ai/agent-states.md
	// § Stages). Finished is told to every watch, whatever it asked for.
	WatchStage = "stage"
)

// WatchAgentMessage is an event no watch asks for: an agent's own message
// to the Reeve (MessageReeve), queued whether or not the agent is watched.
const WatchAgentMessage = "message"

// WatchOperatorItem is a watched agent's new operator item (for_operator).
// Every watch hears of it, whatever events it asked for: the agent waits
// on the operator, whom the Reeve can tell.
const WatchOperatorItem = "operator_item"

// ReeveWatchEvents are every event a watch can ask for, and
// ReeveWatchDefaults those of one that asks for none: not progress.
var (
	ReeveWatchEvents   = []string{WatchWork, WatchWaiting, WatchError, WatchExited, WatchNote, WatchIdle, WatchStage}
	ReeveWatchDefaults = ReeveWatchEvents[:5:5]
)

// retiredWatchEvents are events of watches made before LEG-748, and what a
// watch that names one is told instead: a pull request by its work item, and
// nothing of background work, which is work.
var retiredWatchEvents = map[string]string{formerWatchPR: WatchWork, "background": ""}

// formerWatchPR is the kind of a pull request's event queued before LEG-748,
// its Detail what happened.
const formerWatchPR = "pr"

// formerWatchDefaults is the events of a watch kept from before LEG-748 that
// asked for none.
const formerWatchDefaults = "waiting,idle,background,error,exited,note,pr,stage"

// The states a watched agent is seen in. "running" is the activity
// "working"; "starting" an agent not seen running yet.
const (
	watchStarting = "starting"
	watchRunning  = "running"
)

const (
	// ReeveWatchCheckEvery is how often the process that serves the
	// broker checks the watched agents.
	ReeveWatchCheckEvery = 5 * time.Second
	// ReeveWatchSettleDefault is how long an agent must stay idle before the
	// Reeve is told, when reeve.watch.settle is empty.
	ReeveWatchSettleDefault = 30 * time.Second
	// reeveWatchBatch is how long the first event waits for others, so
	// events close together go as one message.
	reeveWatchBatch = 10 * time.Second
	// reeveWatchPerMessage is the most events in one message; the rest go
	// in the next.
	reeveWatchPerMessage = 40
	// reeveWatchStartWait is how long a watch waits for an agent being
	// prepared (a clone being made) to start, before it is dropped
	// unreported.
	reeveWatchStartWait = 15 * time.Minute
	// reeveWatchLastMessage is the most characters of an agent's last
	// message the Reeve is given.
	reeveWatchLastMessage = 400
)

// watchSeen is what the watcher last saw of a task, kept as the watch's
// JSON, so a restart neither repeats nor loses news.
type watchSeen struct {
	Prompts []string `json:"prompts,omitempty"`
	// Notes are the IDs of the notes seen: notes made in the same second
	// do not come in the order they were made.
	Notes []string `json:"notes"`
	// Items are the IDs of the agent's open operator items seen.
	Items     []string  `json:"items,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
	// Work is its work item, nil before the first look.
	Work *watchWork `json:"work,omitempty"`
	// State is the agent's state (watchStarting, watchRunning, or a
	// watch event) since StateSince; Prev the one before it, which lasted
	// PrevFor. Told is true once the Reeve was told of State (or it
	// needed no telling).
	State      string        `json:"state"`
	StateSince time.Time     `json:"state_since"`
	Prev       string        `json:"prev,omitempty"`
	PrevFor    time.Duration `json:"prev_for,omitempty"`
	Told       bool          `json:"told"`
	// LastMessage is the agent's last message as last read, kept for when
	// its conversation can no longer be read (it exited).
	LastMessage string `json:"last_message,omitempty"`
	// Since is when the watch began, for an agent still being prepared.
	Since time.Time `json:"since"`
	// Stage is the agent's stage as last seen, since StageSince; "" before
	// the first look.
	Stage      string    `json:"stage,omitempty"`
	StageSince time.Time `json:"stage_since,omitempty"`
	// StageExecution is the execution of a workflow agent whose place the
	// stage was read at, "" for the task's main slot. It is kept because
	// a finished step's session is gone by the next look.
	StageExecution string `json:"stage_execution,omitempty"`

	// Cause is why the agent waits (glanceCause).
	Cause string `json:"cause,omitempty"`

	// item is the work item as it is now; unread, it could not be read.
	item   *WorkItem
	unread bool
}

// WatchEvent is one thing a watched agent did, queued for the Reeve.
type WatchEvent struct {
	PromptID string    `json:"prompt_id,omitempty"`
	TaskID   string    `json:"task_id"`
	Title    string    `json:"title,omitempty"`
	Kind     string    `json:"kind"`
	At       time.Time `json:"at"`
	// For a change of state: from, to, and how long the agent was in from.
	From string        `json:"from,omitempty"`
	To   string        `json:"to,omitempty"`
	For  time.Duration `json:"for,omitempty"`
	// LastMessage is the agent's last message, trimmed.
	LastMessage string `json:"last_message,omitempty"`
	// Running is what the agent started that still runs; NothingRunning
	// says Legato looked and saw nothing; both empty, it could not tell.
	Running        string `json:"running,omitempty"`
	NothingRunning bool   `json:"nothing_running,omitempty"`
	// Asks is the question or permission the agent waits on.
	Asks string `json:"asks,omitempty"`
	// Report says an agent's own message (WatchAgentMessage) is a report,
	// which expects no answer; false is a question (LEG-1026), as every
	// message an older Legato queued is read.
	Report bool `json:"report,omitempty"`
	// Detail is a note's text, or why a work item is where it is.
	Detail string `json:"detail,omitempty"`
	// Watched says the watch of an agent that exited goes on, for its work
	// item.
	Watched bool `json:"watched,omitempty"`
	// For a work item: its ticket's key, its state, and what is to be done.
	Key   string `json:"key,omitempty"`
	State string `json:"state,omitempty"`
	Act   string `json:"act,omitempty"`
	// passed says, as it is told, that the item is in To no longer.
	passed bool
	// ExecutionID is the execution of an agent's own message, whose wait
	// on the Reeve is told when the message is.
	ExecutionID string `json:"execution_id,omitempty"`
}

// ReeveWatchInfo is one watch, as listed.
type ReeveWatchInfo struct {
	TaskID      string    `json:"task_id"`
	Title       string    `json:"title"`
	Events      []string  `json:"events"`
	State       string    `json:"state"`
	StateSince  time.Time `json:"state_since"`
	ReeveTaskID string    `json:"reeve_task_id"`
	WatchedAt   string    `json:"watched_at"`
}

// parseWatchEvents checks events and gives them in their canonical order;
// none is ReeveWatchDefaults. Only retired ones that nothing replaced are no
// events.
func parseWatchEvents(events []string) ([]string, error) {
	if len(events) == 0 {
		return slices.Clone(ReeveWatchDefaults), nil
	}
	asked := map[string]bool{}
	for _, e := range events {
		e = strings.ToLower(strings.TrimSpace(e))
		instead, retired := retiredWatchEvents[e]
		if retired {
			e = instead
		}
		if !retired && !slices.Contains(ReeveWatchEvents, e) {
			return nil, fmt.Errorf("unknown event %q: watch any of %s", e, strings.Join(ReeveWatchEvents, ", "))
		}
		asked[e] = e != ""
	}
	return slices.DeleteFunc(slices.Clone(ReeveWatchEvents), func(e string) bool { return !asked[e] }), nil
}

// splitEvents are the events of a kept watch.
func splitEvents(raw string) []string {
	if raw == "" || raw == formerWatchDefaults {
		return slices.Clone(ReeveWatchDefaults)
	}
	events, err := parseWatchEvents(strings.Split(raw, ","))
	if err != nil {
		return slices.Clone(ReeveWatchDefaults)
	}
	return events
}

// Watch starts telling the Reeve what the agent of taskID does from now
// on, for the events asked (ReeveWatchDefaults when none). reeveTaskID is the
// session that asked. Watching again replaces the events and keeps what was
// seen.
func (w *ReeveWatcher) Watch(ctx context.Context, reeveTaskID, taskID string, events []string) error {
	asked, err := parseWatchEvents(events)
	if err != nil {
		return err
	}
	if len(asked) == 0 {
		return fmt.Errorf("%s is told no more: watch any of %s", strings.Join(events, ", "), strings.Join(ReeveWatchEvents, ", "))
	}
	if taskID == "" || taskID == reeveTaskID || IsReeveTask(ctx, w.opts.Store, taskID) {
		return fmt.Errorf("the Reeve watches agents, not itself")
	}
	if _, err := w.opts.Store.GetTask(ctx, taskID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no task %s: %w", taskID, store.ErrNotFound)
		}
		return err
	}
	seen := w.look(ctx, taskID, nil)
	seen.Since = seen.CheckedAt
	seen.StateSince = seen.CheckedAt
	seen.Told = true // what it is doing now is not news
	raw, _ := json.Marshal(seen)
	return w.opts.Store.WatchForReeve(ctx, store.ReeveWatch{TaskID: taskID, ReeveTaskID: reeveTaskID, Events: strings.Join(asked, ","), Seen: string(raw)})
}

// WatchStarted watches, for the default events, an agent a change set of the
// Reeve started or messaged, while reeve.watch.started is on. An agent
// already watched keeps its events.
func (w *ReeveWatcher) WatchStarted(ctx context.Context, reeveTaskID, taskID string) {
	if !w.opts.Settings(ctx).Started {
		return
	}
	watches, _ := w.opts.Store.ListReeveWatches(ctx)
	for _, watch := range watches {
		if watch.TaskID == taskID {
			return
		}
	}
	if err := w.Watch(ctx, reeveTaskID, taskID, nil); err != nil {
		log.Printf("reeve: watching %s: %v", taskID, err)
	}
}

// Unwatch stops watching a task's agent; store.ErrNotFound when it is not
// watched.
func (w *ReeveWatcher) Unwatch(ctx context.Context, taskID string) error {
	watches, err := w.opts.Store.ListReeveWatches(ctx)
	if err != nil {
		return err
	}
	for _, watch := range watches {
		if watch.TaskID == taskID {
			return w.opts.Store.DeleteReeveWatch(ctx, taskID)
		}
	}
	return fmt.Errorf("%s is not watched: %w", taskID, store.ErrNotFound)
}

// List lists the watched agents, oldest watch first.
func (w *ReeveWatcher) List(ctx context.Context) ([]ReeveWatchInfo, error) {
	watches, err := w.opts.Store.ListReeveWatches(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ReeveWatchInfo, 0, len(watches))
	for _, watch := range watches {
		var seen watchSeen
		_ = json.Unmarshal([]byte(watch.Seen), &seen)
		out = append(out, ReeveWatchInfo{TaskID: watch.TaskID, Title: w.title(ctx, watch.TaskID), Events: splitEvents(watch.Events),
			State: seen.State, StateSince: seen.StateSince, ReeveTaskID: watch.ReeveTaskID, WatchedAt: watch.CreatedAt})
	}
	return out, nil
}

func (w *ReeveWatcher) title(ctx context.Context, taskID string) string {
	if task, err := w.opts.Store.GetTask(ctx, taskID); err == nil && task != nil {
		return task.Title
	}
	return ""
}

// look is what there is to see of a task now, but its state's history.
func (w *ReeveWatcher) look(ctx context.Context, taskID string, before *watchWork) watchSeen {
	seen := watchSeen{CheckedAt: w.opts.Now(), State: watchStarting}
	if notes, err := w.opts.Store.ListTaskNotes(ctx, taskID); err == nil {
		for _, n := range notes {
			seen.Notes = append(seen.Notes, n.ID)
		}
	}
	if items, err := w.opts.Store.ListTaskOperatorItems(ctx, taskID); err == nil {
		for _, item := range items {
			seen.Items = append(seen.Items, item.ID)
		}
	}
	w.lookWork(ctx, taskID, before, &seen)
	if state, cause, ok := w.agentState(ctx, taskID); ok {
		seen.State, seen.Cause = state, cause
	}
	place := w.stagePlace(ctx, taskID)
	seen.StageExecution = place.PlaceExecutionID
	if stage, err := w.opts.Store.GetWorkStage(ctx, place); err == nil && stage != nil {
		seen.Stage = stage.Stage
		if since := parseStageTime(stage.Since); since != nil {
			seen.StageSince = *since
		}
	}
	return seen
}

// stagePlace is where the stage of a task's watched agent is kept: its
// execution's place for a workflow agent on the run's task, else the task's
// main slot.
func (w *ReeveWatcher) stagePlace(ctx context.Context, taskID string) WorkStagePlace {
	if a, err := w.opts.Store.LatestAgentSessionForTask(ctx, taskID); err == nil && a != nil && executionPlace(a.ExecutionKind, a.AttributionTaskID, a.TaskID) {
		return SessionPlace(*a)
	}
	return TaskPlace(taskID, "")
}

// agentState is the state of a task's running agent, as its glance has it,
// and why it waits; false when none runs.
func (w *ReeveWatcher) agentState(ctx context.Context, taskID string) (state, cause string, running bool) {
	a, err := w.opts.Store.LatestAgentSessionForTask(ctx, taskID)
	if err != nil || a == nil {
		return "", "", false
	}
	_, wait := sessionReeveWait(*a, func() bool { return reeveReachableIn(ctx, w.opts.Store, w.opts.Settings(ctx).Wake) }, w.opts.Now())
	glance := Glance(GlanceInput{Status: a.Status, Activity: a.Activity, NeedsItems: a.OpenItems - a.OpenDoneItems, PlanPending: a.PlanPending, Stage: a.WorkStage, ReeveWait: wait})
	switch glance {
	case GlanceEnded:
		return "", "", false
	case GlanceWorking:
		return watchRunning, "", true
	case GlanceNeedsYou:
		cause = glanceCause(*a, wait)
		if cause == glanceAsks && a.Activity == store.ActivityError {
			return WatchError, cause, true
		}
		return WatchWaiting, cause, true
	}
	return WatchIdle, "", true
}

// backgroundJobs names what a task's running agent started that still runs
// and will wake it, as its hooks reported; "" when none is known.
func (w *ReeveWatcher) backgroundJobs(ctx context.Context, taskID string) string {
	a, err := w.opts.Store.LatestAgentSessionForTask(ctx, taskID)
	if err != nil || a == nil || a.Status != "running" || len(a.BackgroundJobs) == 0 {
		return ""
	}
	names := make([]string, len(a.BackgroundJobs))
	for i, job := range a.BackgroundJobs {
		names[i] = fmt.Sprintf("%s %q", job.Kind, oneLine(clipRunes(job.Label, 120)))
	}
	return clipRunes(strings.Join(names, "; "), 300)
}

// Check looks at every watched agent, queues what the Reeve has not been
// told, and tells it when it is between turns (or, with Wake on, when no
// session runs). It returns how many messages it sent.
func (w *ReeveWatcher) Check(ctx context.Context) int {
	w.checkMu.Lock()
	defer w.checkMu.Unlock()
	w.checkRuns(ctx)
	w.checkWaits(ctx)
	settings := w.opts.Settings(ctx)
	if settings.Settle <= 0 {
		settings.Settle = ReeveWatchSettleDefault
	}
	watches, err := w.opts.Store.ListReeveWatches(ctx)
	// codeeval-ignore lost-errors/log-and-continue: what is queued is still delivered below, and the next Check lists the watches again
	if err != nil {
		log.Printf("reeve: listing watches: %v", err)
	}
	for _, watch := range watches {
		w.checkOne(ctx, watch.TaskID, settings)
	}
	return w.deliver(ctx, settings)
}

// checkWaits tells the lists when an agent's wait on the Reeve went
// unanswered since the last check: its glance moved to Needs you.
func (w *ReeveWatcher) checkWaits(ctx context.Context) {
	w.waitsMu.Lock()
	defer w.waitsMu.Unlock()
	now := w.opts.Now()
	if !w.waitsAt.IsZero() && ReeveWaitsDue(ctx, w.opts.Store, w.waitsAt, now) {
		w.opts.WaitsDue()
	}
	w.waitsAt = now
}

// checkOne looks at one watch, as it is now: another of its card may have
// told of the item a moment ago, or the Reeve stopped watching.
func (w *ReeveWatcher) checkOne(ctx context.Context, taskID string, settings ReeveWatchSettings) {
	watch, err := w.opts.Store.GetReeveWatch(ctx, taskID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Printf("reeve: reading the watch of %s: %v", taskID, err)
		}
		return
	}
	var before watchSeen
	_ = json.Unmarshal([]byte(watch.Seen), &before)
	events, ended, now := w.news(ctx, watch.TaskID, before, settings.Settle)
	asked := map[string]bool{}
	for _, e := range splitEvents(watch.Events) {
		asked[e] = true
	}
	title := w.title(ctx, watch.TaskID)
	over := ended && (now.State != WatchExited || workOver(asked, now.item, now.unread))
	tell := []WatchEvent{}
	for _, e := range events {
		if !tells(asked, e) {
			continue
		}
		// The same native request can appear as both a work decision
		// and an agent question. Prefer the linked prompt if subscribed.
		if e.Kind == WatchWork && e.PromptID != "" && asked[WatchWaiting] && slices.Contains(now.Prompts, e.PromptID) {
			continue
		}
		if e.Kind != WatchWork {
			e.Title = title
		}
		e.Watched = e.Kind == WatchExited && !over
		tell = append(tell, e)
	}
	if err := w.queue(ctx, watch.TaskID, tell, now); err != nil {
		log.Printf("reeve: queueing what %s did: %v", watch.TaskID, err)
		return // seen is not moved on, so the next check finds it again
	}
	if over {
		_ = w.opts.Store.DeleteReeveWatch(ctx, watch.TaskID)
	}
}

// tells says a watch is told of an event: one it asked for, an operator item
// and the work finishing whatever it asked.
func tells(asked map[string]bool, e WatchEvent) bool {
	return asked[e.Kind] || e.Kind == WatchOperatorItem || e.Kind == WatchStage && e.To == store.WorkStageFinished
}

// news is what happened on a task since before: the events, whether the
// watch is over, and what is seen now.
func (w *ReeveWatcher) news(ctx context.Context, taskID string, before watchSeen, settle time.Duration) ([]WatchEvent, bool, watchSeen) {
	now := w.look(ctx, taskID, before.Work)
	at := now.CheckedAt
	now.Since, now.LastMessage = before.Since, before.LastMessage
	if before.State == "" {
		before.State, before.StateSince = watchStarting, before.Since
	}
	events := append(w.newNotes(ctx, taskID, before.Notes, at), w.newItems(ctx, taskID, before.Items, at)...)
	// Native prompts are independent of tool activity. Key by approval
	// so further work cannot hide an unanswered question or re-raise it.
	prompts, err := w.opts.Store.ListApprovals(ctx, store.ApprovalFilter{TaskID: taskID, Status: store.ApprovalPending})
	// codeeval-ignore lost-errors/fallback: retain known IDs so the next successful check cannot repeat an open prompt
	if err != nil {
		now.Prompts = before.Prompts
		prompts = nil
	}
	for _, a := range prompts {
		if a.Source != ApprovalSourceAgentQuestion && a.Source != ApprovalSourceAgentPermission {
			continue
		}
		now.Prompts = append(now.Prompts, a.ID)
		if !slices.Contains(before.Prompts, a.ID) {
			events = append(events, WatchEvent{TaskID: taskID, Kind: WatchWaiting, PromptID: a.ID, At: at, To: WatchWaiting, Asks: clipRunes(oneLine(RedactReeveText(a.Title)), 180) + " /agents?approval=" + a.ID})
		}
	}
	if e := workNews(w.workBefore(ctx, taskID, before.Work, now.Work), now.Work, now.item, at); e != nil {
		events = append(events, *e)
	}

	// Its stage: told when it moved since the last look.
	// Read where it was seen last: a workflow step's place outlives its
	// session.
	seenAt := TaskPlace(taskID, "")
	seenAt.PlaceExecutionID = before.StageExecution
	if stage, err := w.opts.Store.GetWorkStage(ctx, seenAt); err == nil && stage != nil && before.Stage != "" && stage.Stage != before.Stage {
		e := WatchEvent{TaskID: taskID, Kind: WatchStage, At: at, From: before.Stage, To: stage.Stage, Detail: clipRunes(oneLine(stage.Reason), reeveWatchLastMessage)}
		if since := parseStageTime(stage.Since); since != nil && !before.StageSince.IsZero() && since.After(before.StageSince) {
			e.For = since.Sub(before.StageSince)
		}
		events = append(events, e)
	}

	// Its state: carried over unless it changed.
	now.StateSince, now.Prev, now.PrevFor, now.Told = before.StateSince, before.Prev, before.PrevFor, before.Told
	if now.State == watchStarting {
		if before.State == WatchExited {
			// Told already: only its work item is watched still.
			now.State = WatchExited
			return slices.DeleteFunc(events, func(e WatchEvent) bool { return e.Kind != WatchWork }), true, now
		}
		if before.State == watchStarting {
			// Not started yet: wait for it a while, then let it go.
			now.State = watchStarting
			return events, at.Sub(before.Since) > reeveWatchStartWait, now
		}
		now.State, now.StateSince, now.Prev, now.PrevFor, now.Told = WatchExited, at, before.State, at.Sub(before.StateSince), true
		e := WatchEvent{TaskID: taskID, Kind: WatchExited, At: at, From: before.State, To: WatchExited, For: at.Sub(before.StateSince), LastMessage: before.LastMessage}
		return append(events, e), true, now
	}
	// A waiting agent that now waits for something else is a change too.
	changed := now.State != before.State || before.Cause != "" && now.Cause != before.Cause
	if !changed && now.State != watchRunning && !before.CheckedAt.IsZero() {
		// A turn shorter than a check: it worked, and is back where it was.
		if worked, _ := w.opts.Store.TaskWorkedSince(ctx, taskID, before.CheckedAt); worked {
			before.State, before.StateSince = watchRunning, before.CheckedAt
			changed = true
		}
	}
	if changed {
		now.Prev, now.PrevFor, now.StateSince, now.Told = before.State, at.Sub(before.StateSince), at, now.State == watchRunning
	}
	if now.Told || now.State == WatchIdle && at.Sub(now.StateSince) < settle {
		return events, false, now
	}
	if now.Cause == glanceItem || now.State == WatchWaiting && now.Cause == glanceAsks && len(now.Prompts) > 0 {
		// The item it posted is told of itself.
		now.Told = true
		return events, false, now
	}
	e := WatchEvent{TaskID: taskID, Kind: now.State, At: at, From: now.Prev, To: now.State, For: now.PrevFor}
	w.describe(ctx, &e, &now)
	now.Told = true
	return append(events, e), false, now
}

// newNotes are the task's notes that are not known.
func (w *ReeveWatcher) newNotes(ctx context.Context, taskID string, known []string, at time.Time) []WatchEvent {
	notes, err := w.opts.Store.ListTaskNotes(ctx, taskID)
	if err != nil {
		return nil
	}
	var events []WatchEvent
	for _, n := range notes {
		if !slices.Contains(known, n.ID) {
			events = append(events, WatchEvent{TaskID: taskID, Kind: WatchNote, At: at, Detail: clipRunes(strings.TrimSpace(n.Body), reeveWatchLastMessage)})
		}
	}
	return events
}

// newItems are its open operator items that are not known.
func (w *ReeveWatcher) newItems(ctx context.Context, taskID string, known []string, at time.Time) []WatchEvent {
	items, err := w.opts.Store.ListTaskOperatorItems(ctx, taskID)
	if err != nil {
		return nil
	}
	var events []WatchEvent
	for _, item := range items {
		if slices.Contains(known, item.ID) {
			continue
		}
		detail := item.Kind + ": " + item.Title
		if item.Why != "" {
			detail += " (" + item.Why + ")"
		}
		events = append(events, WatchEvent{TaskID: taskID, Kind: WatchOperatorItem, At: at, Detail: clipRunes(oneLine(detail), reeveWatchLastMessage)})
	}
	return events
}

// describe adds to a change of state what the agent's conversation says:
// its last message, what still runs, and what it asks.
func (w *ReeveWatcher) describe(ctx context.Context, e *WatchEvent, seen *watchSeen) {
	// The hooks' list of background jobs is the whole of what still runs;
	// the conversation is read for it only when they listed none.
	e.Running = w.backgroundJobs(ctx, e.TaskID)
	fromHooks := e.Running != ""
	switch seen.Cause {
	case glancePlan:
		e.Asks = "the verdict on a plan it proposed"
	case glanceReeve:
		e.Asks = waitsOnReeve
	}
	if w.opts.Conversation == nil {
		e.LastMessage = seen.LastMessage
		return
	}
	tail, err := w.opts.Conversation(ctx, e.TaskID)
	if err != nil || tail == nil {
		e.LastMessage = seen.LastMessage
		return
	}
	var running []string
	for _, entry := range tail.Entries {
		switch {
		case entry.Kind == EntryAssistant && strings.TrimSpace(entry.Text) != "":
			seen.LastMessage = clipRunes(strings.TrimSpace(entry.Text), reeveWatchLastMessage)
		case entry.Kind == EntryTool && entry.State == ToolRunning:
			running = append(running, strings.TrimSpace(entry.Tool+": "+firstNonEmpty(entry.Command, entry.Text)))
		}
	}
	e.LastMessage = seen.LastMessage
	switch {
	case fromHooks:
	case len(running) > 0:
		e.Running = clipRunes(strings.Join(running, "; "), 300)
	case e.Running == "":
		e.NothingRunning = true
	}
	switch {
	case tail.Permission != nil && tail.Permission.Plan != "":
		e.Asks = "approval of a plan: " + clipRunes(tail.Permission.Plan, 300)
	case tail.Permission != nil:
		e.Asks = strings.TrimSpace(fmt.Sprintf("permission to use %s: %s", tail.Permission.Tool, firstNonEmpty(tail.Permission.Command, tail.Permission.Reason)))
		if tail.Permission.Reason != "" && tail.Permission.Command != "" {
			e.Asks += " (" + tail.Permission.Reason + ")"
		}
	case tail.Question != nil:
		e.Asks = clipRunes(tail.Question.Text, 300)
		if len(tail.Question.Options) > 0 {
			e.Asks += " Options: " + strings.Join(tail.Question.Options, " / ")
		}
	}
}

// deliver tells the Reeve the queued events, in one message, once the
// first has waited reeveWatchBatch for others and the Reeve is between
// turns; with no session running, only when Wake is on.
func (w *ReeveWatcher) deliver(ctx context.Context, settings ReeveWatchSettings) int {
	if w.opts.Deliver == nil {
		return 0
	}
	queued, err := w.opts.Store.ListReeveWatchEvents(ctx, reeveWatchPerMessage)
	if err != nil || len(queued) == 0 {
		return 0
	}
	events := make([]WatchEvent, 0, len(queued))
	for _, q := range queued {
		var e WatchEvent
		if json.Unmarshal([]byte(q.Body), &e) == nil && toldWatchKind(e.Kind) {
			if e.PromptID != "" {
				a, err := w.opts.Store.GetApproval(ctx, e.PromptID)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return 0
				}
				if a.Status != store.ApprovalPending {
					continue
				}
			}
			events = append(events, e)
		}
	}
	if len(events) > 0 && w.opts.Now().Sub(events[0].At) < reeveWatchBatch {
		return 0
	}
	// An agent's message resumes a suspended session, as the operator's
	// does: the agent asked, and may wait on the answer.
	// It is looked for in the whole queue, not only this batch: one behind
	// a full batch must still wake the Reeve, which then takes the batches
	// in order.
	urgent, _ := w.opts.Store.HasReeveWatchEventKind(ctx, WatchAgentMessage)
	if !w.reeveCanHear(ctx, settings, urgent) {
		return 0
	}
	sent := 0
	if len(events) > 0 {
		w.markPassed(ctx, events)
		if err := w.opts.Deliver(ctx, WatchMessage(events, w.opts.OnMission())); err != nil {
			log.Printf("reeve: telling it what its agents did: %v", err)
			return 0
		}
		w.markTold(ctx, events)
		sent = 1
	}
	// codeeval-ignore lost-errors/log-and-continue: the events stay queued and the next Check tells them again: the Reeve may hear of them twice, the safe side of not at all
	if err := w.opts.Store.DeleteReeveWatchEventsThrough(ctx, queued[len(queued)-1].ID); err != nil {
		log.Printf("reeve: clearing what it was told: %v", err)
	}
	return sent
}

// toldWatchKind says the Reeve is told of events of this kind; an older
// Legato may have queued others.
func toldWatchKind(kind string) bool {
	return kind == watchWorkflow || slices.Contains(ReeveWatchEvents, kind) || kind == WatchAgentMessage || kind == WatchOperatorItem || kind == formerWatchPR
}

// markTold records that the Reeve was told the questions in events: the
// time their agents wait for its answer runs from now (ReeveAnswerWait).
func (w *ReeveWatcher) markTold(ctx context.Context, events []WatchEvent) {
	var executions []string
	for _, e := range events {
		if e.Kind == WatchAgentMessage && e.ExecutionID != "" {
			executions = append(executions, e.ExecutionID)
		}
	}
	if len(executions) == 0 {
		return
	}
	if err := w.opts.Store.MarkReeveWaitsTold(ctx, executions, w.opts.Now()); err != nil {
		log.Printf("reeve: recording that it was told: %v", err)
	}
}

// reeveCanHear says whether a message to the Reeve now lands between its
// turns: a running session whose agent is not working or waiting on the
// operator; or, with Wake on, a suspended session or none, which the
// message resumes or starts. An urgent message (an agent's own) resumes a
// suspended session even with Wake off.
func (w *ReeveWatcher) reeveCanHear(ctx context.Context, settings ReeveWatchSettings, urgent bool) bool {
	current, err := w.opts.Store.CurrentReeveSession(ctx)
	if err != nil {
		return false
	}
	if current == nil {
		return settings.Wake
	}
	if current.State != store.ReeveRunning {
		return settings.Wake || urgent
	}
	agent, err := w.opts.Store.LatestAgentSessionForTask(ctx, current.TaskID)
	if err != nil || agent == nil || agent.Status != "running" {
		// Its agent is starting or stopping: wait for it.
		return false
	}
	return agent.Activity != store.ActivityWorking && agent.Activity != store.ActivityWaiting
}

// waitsOnReeve is what an agent asks that waits on the Reeve itself.
const waitsOnReeve = "your answer to what it asked with message_reeve"

// WatchMessage is the message that tells the Reeve what its watched agents
// did. onMission says the operator is on Mission Control.
func WatchMessage(events []WatchEvent, onMission bool) string {
	var b strings.Builder
	if len(events) == 1 {
		b.WriteString("[legato agent] An agent you watch:\n")
	} else {
		fmt.Fprintf(&b, "[legato agent] %d things from agents you watch:\n", len(events))
	}
	for _, e := range events {
		b.WriteString(e.text())
	}
	b.WriteString(watchAdvice(events, onMission) + "\n")
	return b.String()
}

// watchAdvice is what the Reeve does about what it was told.
func watchAdvice(events []WatchEvent, onMission bool) string {
	any := func(is func(WatchEvent) bool) bool { return slices.ContainsFunc(events, is) }
	var said []string
	if any(func(e WatchEvent) bool { return e.Kind != WatchWork }) {
		said = append(said, "Read the task's notes before you decide; then propose one step at a time.")
	}
	if any(func(e WatchEvent) bool { return e.entered(WorkStalledNudge) }) {
		said = append(said, "You may nudge a stalled item once without asking: POST /api/work-items/<task>/nudge with legato_api.")
	}
	if any(WatchEvent.concernsOperator) {
		said = append(said, presenceAdvice(events, onMission))
	}
	if any(func(e WatchEvent) bool { return e.Kind == WatchAgentMessage && !e.Report }) {
		said = append(said, "Answer an agent's question by messaging it (legato agent message <task>), in a change set like any other.")
	}
	if any(func(e WatchEvent) bool { return e.Kind == WatchAgentMessage && e.Report }) {
		said = append(said, "A report needs no answer: pass on what matters; do not message the agent only to acknowledge it.")
	}
	if any(WatchEvent.asksOperator) {
		never := "Never answer a permission prompt yourself."
		if !onMission {
			never = "Never answer a permission prompt yourself: tell the operator what it asks."
		}
		said = append(said, never)
	}
	return strings.Join(said, " ")
}

// presenceAdvice is whether to speak to the operator of what concerns them.
func presenceAdvice(events []WatchEvent, onMission bool) string {
	switch {
	case onMission:
		return "The operator is on Mission Control and sees there what needs them: say nothing of it."
	case slices.ContainsFunc(events, func(e WatchEvent) bool { return e.entered(WorkLaneNeedsYou) }):
		return "The operator is not on Mission Control: tell them in one line, with the item's link."
	}
	return "The operator is not on Mission Control: tell them in one line."
}

// concernsOperator says an event needs the operator: their decision, their
// answer, or what an agent posted for them.
func (e WatchEvent) concernsOperator() bool {
	return e.entered(WorkLaneNeedsYou) || e.asksOperator() || e.Kind == WatchOperatorItem
}

func (e WatchEvent) asksOperator() bool { return e.To == WatchWaiting && e.Asks != waitsOnReeve }

// text tells of one event. What an agent or a ticket wrote (a title, a note,
// a question) is quoted or kept to one line, so it never starts a line of its
// own and passes for Legato's words.
func (e WatchEvent) text() string {
	if e.Kind == watchWorkflow {
		return "- " + oneLine(e.Detail) + "\n"
	}
	name := e.TaskID
	if e.Title != "" {
		name += " (" + oneLine(e.Title) + ")"
	}
	switch e.Kind {
	case WatchWork:
		return workLine(e)
	case WatchAgentMessage:
		if e.Report {
			return fmt.Sprintf("- %s reports (message_reeve; no answer expected): %q\n", name, e.Detail)
		}
		return fmt.Sprintf("- %s asks you (message_reeve; it waits for your answer): %q\n", name, e.Detail)
	case WatchNote:
		return fmt.Sprintf("- %s added a note: %q\n", name, e.Detail)
	case WatchOperatorItem:
		return fmt.Sprintf("- %s has something for the operator: %s\n", name, e.Detail)
	case formerWatchPR:
		return fmt.Sprintf("- %s %s\n", name, oneLine(e.Detail))
	case WatchStage:
		return e.stageText(name)
	}
	moved := fmt.Sprintf("- %s: %s → %s", name, e.From, e.To)
	if e.For > 0 && e.From != watchStarting {
		moved += fmt.Sprintf(" after %s %s", e.For.Round(time.Second), e.From)
	}
	if e.To == WatchExited {
		return moved + "." + e.exitText()
	}
	return moved + ".\n" + e.lastMessageText() + e.runningText() + e.asksText()
}

// stageText is "reviewing → finished after 2h10m: PR #212 merged".
func (e WatchEvent) stageText(name string) string {
	said := fmt.Sprintf("- %s: stage %s → %s", name, e.From, e.To)
	if e.For > 0 {
		said += fmt.Sprintf(" after %s", e.For.Round(time.Minute))
	}
	if e.Detail != "" {
		said += fmt.Sprintf(": %q", e.Detail)
	}
	return said + "\n"
}

func (e WatchEvent) exitText() string {
	said := " Its watch has ended.\n"
	if e.Watched {
		said = " Its work item is watched still.\n"
	}
	if e.LastMessage != "" {
		// An ended agent's conversation cannot be read: this is the last
		// message read at an earlier event, perhaps turns ago.
		said += fmt.Sprintf("  The last message Legato read from it, before it exited: %q\n", e.LastMessage)
	}
	return said
}

func (e WatchEvent) lastMessageText() string {
	if e.LastMessage == "" {
		return "  Its last message: Legato cannot read its conversation.\n"
	}
	return fmt.Sprintf("  Its last message: %q\n", e.LastMessage)
}

func (e WatchEvent) runningText() string {
	switch {
	case e.Running != "":
		return fmt.Sprintf("  Still running: %s\n", e.Running)
	case e.NothingRunning:
		return "  Nothing it started still runs, as far as Legato can see: only a message will wake it.\n"
	}
	return "  Legato cannot tell whether anything it started still runs.\n"
}

// asksText is what a waiting agent waits for, and whom.
func (e WatchEvent) asksText() string {
	switch {
	case e.To != WatchWaiting:
		return ""
	case e.Asks == waitsOnReeve:
		return "  It waits on you for " + e.Asks + "\n"
	case e.Asks != "":
		return "  It waits on the operator for " + oneLine(e.Asks) + "\n"
	}
	return "  It waits on the operator: open the agent to see what it asks.\n"
}

// oneLine is s with its line breaks and tabs as spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ReeveMessageMax is the most characters an agent's message to the Reeve
// may have.
const ReeveMessageMax = 4000

// The states of an agent's message to the Reeve.
const (
	// ReeveMessageQueued: a session runs or is suspended, and is told
	// between its turns.
	ReeveMessageQueued = "queued"
	// ReeveMessageWaiting: no session runs; the message waits for the next
	// one (or starts one, with reeve.watch.wake on).
	ReeveMessageWaiting = "waiting"
)

// The kinds of an agent's message to the Reeve (LEG-1026).
const (
	// ReeveMessageQuestion asks the Reeve something the agent needs
	// answered: the agent waits on the Reeve until it or the operator
	// answers.
	ReeveMessageQuestion = "question"
	// ReeveMessageReport tells the Reeve what the agent did (a final status
	// report is one): no answer is expected, so it opens no wait.
	ReeveMessageReport = "report"
)

// ReeveMessageOutcome is what became of an agent's message to the Reeve.
type ReeveMessageOutcome struct {
	State string `json:"state"`
	// Waits says the agent now waits on the Reeve's answer: a question from
	// an agent that is not finished.
	Waits bool `json:"waits"`
	// Finished says a question opened no wait because the agent's stage is
	// Finished: a finished agent is not waiting.
	Finished bool `json:"finished,omitempty"`
}

// MessageReeve queues an agent's message to this instance's Reeve (the
// message_reeve tool of every session but the Reeve's). The watcher tells
// it between the Reeve's turns, beside what watched agents did, and resumes
// a suspended session for it. It needs only the store, so it works from
// any process: the host's broker or an agent's own `legato mcp serve`.
// kind is ReeveMessageQuestion or ReeveMessageReport; empty is a question,
// so nothing that really asks is hidden.
func MessageReeve(ctx context.Context, db *store.Store, taskID, executionID, kind, text string, at time.Time) (ReeveMessageOutcome, error) {
	text = strings.TrimSpace(text)
	if kind == "" {
		kind = ReeveMessageQuestion
	}
	switch {
	case kind != ReeveMessageQuestion && kind != ReeveMessageReport:
		return ReeveMessageOutcome{}, fmt.Errorf("a message to the Reeve is a %q (you need its answer) or a %q (you tell it what you did), not %q", ReeveMessageQuestion, ReeveMessageReport, kind)
	case text == "":
		return ReeveMessageOutcome{}, errors.New("give the text of the message")
	case len([]rune(text)) > ReeveMessageMax:
		return ReeveMessageOutcome{}, fmt.Errorf("the message is over %d characters: say it shorter, or put the detail in a task note and point to it", ReeveMessageMax)
	case IsReeveTask(ctx, db, taskID):
		return ReeveMessageOutcome{}, errors.New("this session is the Reeve's own")
	}
	e := WatchEvent{TaskID: taskID, Kind: WatchAgentMessage, At: at, Detail: text, ExecutionID: executionID, Report: kind == ReeveMessageReport}
	if task, err := db.GetTask(ctx, taskID); err == nil {
		e.Title = task.Title
	}
	raw, _ := json.Marshal(e)
	if err := db.QueueReeveWatchEvent(ctx, taskID, string(raw)); err != nil {
		return ReeveMessageOutcome{}, err
	}
	var out ReeveMessageOutcome
	// A question's agent now waits on the Reeve's answer, until the Reeve
	// or the operator turns to it (LEG-613), unless it is finished: a
	// finished agent is not waiting (LEG-1026).
	if kind == ReeveMessageQuestion && executionID != "" {
		if agentFinished(ctx, db, taskID, executionID) {
			out.Finished = true
		} else {
			if err := db.OpenReeveWait(ctx, taskID, executionID, at); err != nil {
				return ReeveMessageOutcome{}, err
			}
			out.Waits = true
			NotifyReeveWaitChanged(taskID)
		}
	}
	current, err := db.CurrentReeveSession(ctx)
	if err != nil || current == nil {
		out.State = ReeveMessageWaiting
		return out, nil
	}
	out.State = ReeveMessageQueued
	return out, nil
}

// agentFinished says the running agent of an execution has reached the
// stage Finished.
func agentFinished(ctx context.Context, db *store.Store, taskID, executionID string) bool {
	session, err := db.GetRunningAgentSession(ctx, taskID, executionID)
	if err != nil || session == nil || session.ExecutionID != executionID {
		return false
	}
	return session.WorkStage == store.WorkStageFinished
}
