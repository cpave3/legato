package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/stackgraph"
	"github.com/cpave3/legato/internal/engine/store"
)

// A worker's Pull and Events: how a main instance hears of the tasks it
// handed to this worker. Pull lists a summary row for each of the main's
// unfinished handoffs; Events is a WebSocket the main opens, on which the
// worker sends the same pull when the main asks for it, then a row each time
// a handoff's state, its agent's activity, its column, title or pushed
// branches change. See docs/ai/integrations.md § Live away state.

// The worker's routes for Pull and Events.
const (
	HandoffPullPath   = "/api/integrations/handoff/pull"
	HandoffEventsPath = "/api/integrations/handoff/events"
)

// A handed-off agent's activity in a summary row.
const (
	HandoffActivityWorking = "working"
	// HandoffActivityWaiting: the agent waits on the person (a question,
	// an approval); the main shows it as needs you.
	HandoffActivityWaiting = "waiting"
	HandoffActivityIdle    = "idle"
	// HandoffActivityEnded: no agent runs on the card.
	HandoffActivityEnded = "ended"
	// HandoffActivityInterrupted: a crash on the worker took the card's
	// agent; it can be resumed there.
	HandoffActivityInterrupted = "interrupted"
)

// HandoffPull is the answer to Pull: the worker's instance ID, which the
// main checks, and a summary row for each of the main's handoffs not yet
// closed (pending, in progress, done, failed or returning), oldest first.
type HandoffPull struct {
	WorkerInstanceID string           `json:"worker_instance_id"`
	Handoffs         []HandoffSummary `json:"handoffs"`
}

// Messages on the Events connection. The main sends {"type":"pull"} once it
// has made the calls it owes the worker; the worker answers with a pull,
// then sends rows, and gone for a handoff it no longer has (its card was
// deleted, or the handoff closed). Every message from the worker carries its
// instance ID.
const (
	HandoffStreamPull = "pull"
	HandoffStreamRow  = "row"
	HandoffStreamGone = "gone"
)

// HandoffStreamMessage is one message on the Events connection.
type HandoffStreamMessage struct {
	Type             string `json:"type"`
	WorkerInstanceID string `json:"worker_instance_id,omitempty"`
	// Handoffs is a pull's rows.
	Handoffs []HandoffSummary `json:"handoffs,omitempty"`
	// Row is a row's summary.
	Row *HandoffSummary `json:"row,omitempty"`
	// HandoffID is the handoff a gone message is about.
	HandoffID string `json:"handoff_id,omitempty"`
}

const (
	// handoffActivityDebounce is the least time between two rows of one
	// handoff that differ only in their agent's activity or the state of
	// their card's work.
	handoffActivityDebounce = time.Second
	// handoffWorkEvery is the least time between two that differ only in
	// when that state was worked out: what says it still holds.
	handoffWorkEvery = time.Minute
)

// HandoffWork says what state a card is in on this worker (the state
// engine), nil while it has worked out none. One that could not be read is
// an error.
type HandoffWork interface {
	Carried(ctx context.Context, taskID string) (*WorkerWork, error)
}

// SetWork has the worker's summary rows carry its cards' states.
func (s *HandoffWorkerService) SetWork(work HandoffWork) {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	s.carried = work
}

func (s *HandoffWorkerService) carriedWork(ctx context.Context, taskID string) (*WorkerWork, error) {
	s.advertMu.Lock()
	work := s.carried
	s.advertMu.Unlock()
	if work == nil {
		return nil, nil
	}
	return work.Carried(ctx, taskID)
}

// Pull lists a summary row for each handoff of a main not yet closed. It
// fails when a card's state could not be read: the main takes a handoff a
// pull leaves out for lost.
func (s *HandoffWorkerService) Pull(ctx context.Context, mainInstanceID string) (HandoffPull, error) {
	id, err := InstanceID(ctx, s.db)
	if err != nil {
		return HandoffPull{}, err
	}
	rows, err := s.allSummaries(ctx, mainInstanceID)
	if err != nil {
		return HandoffPull{}, err
	}
	return HandoffPull{WorkerInstanceID: id, Handoffs: rows}, nil
}

// allSummaries are a main's rows, every one or an error.
func (s *HandoffWorkerService) allSummaries(ctx context.Context, mainInstanceID string) ([]HandoffSummary, error) {
	rows, unread, err := s.summaries(ctx, mainInstanceID)
	for id, cause := range unread {
		return nil, fmt.Errorf("handoff %s: %w", id, cause)
	}
	return rows, err
}

// summaries are a main's rows, and the handoffs whose card's state or review
// could not be read, by ID with why: those have no row now, and are not gone.
func (s *HandoffWorkerService) summaries(ctx context.Context, mainInstanceID string) (rows []HandoffSummary, unread map[string]error, err error) {
	open, err := s.db.ListOpenHandoffs(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, unread = []HandoffSummary{}, map[string]error{}
	for _, h := range open {
		if h.MainInstanceID != mainInstanceID {
			continue
		}
		work, err := s.carriedWork(ctx, h.TaskID)
		if err != nil {
			unread[h.HandoffID] = fmt.Errorf("reading its card's state: %w", err)
			continue
		}
		row := s.summary(ctx, h)
		if s.opts.Reviews != nil {
			// A row without its review would have the main forget what it
			// last heard of it.
			if row.Review, err = s.opts.Reviews.ReadReviewBlock(ctx, h.TaskID); err != nil {
				unread[h.HandoffID] = fmt.Errorf("reading its review: %w", err)
				continue
			}
		}
		row.Work = work
		rows = append(rows, row)
	}
	return rows, unread, nil
}

// summary is a handoff's row: its state, its card's column and title, its
// agent's activity, the branches pushed for it and the path that opens the
// card on this worker's web UI; not its card's work or review.
func (s *HandoffWorkerService) summary(ctx context.Context, h store.Handoff) HandoffSummary {
	row := HandoffSummary{HandoffID: h.HandoffID, WorkerTaskID: h.TaskID, State: h.State, Failure: h.Failure,
		URL: "/board?highlight_task=" + url.QueryEscape(h.TaskID)}
	task, err := s.db.GetTask(ctx, h.TaskID)
	if err == nil {
		row.Title, row.Column = task.Title, task.Status
	}
	if h.State != store.HandoffPending {
		row.Activity = HandoffActivityEnded
		if _, err := s.db.GetInterruptedAgentSession(ctx, h.TaskID); err == nil {
			row.Activity = HandoffActivityInterrupted
		}
		if session, err := s.db.GetAgentSessionByTaskID(ctx, h.TaskID); err == nil {
			switch session.Activity {
			case store.ActivityWorking:
				row.Activity = HandoffActivityWorking
			case store.ActivityWaiting:
				row.Activity = HandoffActivityWaiting
			default:
				row.Activity = HandoffActivityIdle
			}
		}
	}
	if task != nil {
		row.Branches = s.pushedBranches(ctx, h, task)
	}
	if stage, err := s.db.GetWorkStage(ctx, TaskPlace(h.TaskID, "")); err == nil && stage != nil {
		row.Stage, row.StageReason = stage.Stage, stage.Reason
	}
	row.AgentKind = h.AgentKind
	row.Account, row.AccountLabel = s.handoffAccountShown(h)
	return row
}

// handoffAccountShown is the Claude account a handoff's agent launches with
// and its label here: "default" for the default login, empty for none.
func (s *HandoffWorkerService) handoffAccountShown(h store.Handoff) (string, string) {
	if h.AccountIdentity == "" {
		return "", ""
	}
	var identity store.AgentAccountIdentity
	if err := json.Unmarshal([]byte(h.AccountIdentity), &identity); err != nil {
		return "", ""
	}
	if identity.Account == "" {
		return "default", ""
	}
	label := ""
	if choices, ok := s.opts.Agents.(interface{ ClaudeAccountChoices() []ClaudeAccountChoice }); ok {
		for _, c := range choices.ClaudeAccountChoices() {
			if c.Name == identity.Account && c.Label != c.Name {
				label = c.Label
			}
		}
	}
	return identity.Account, label
}

// pushedBranches are the branches of a handoff that its clone's origin has,
// in stack order: the clone's Staccato stack when it keeps one, else the
// handoff's branch. A clone is one of the task's job clones, or the folder
// its agent works in. Once no clone is left, the stacks Legato recorded
// for the task stand in, their pushed branches only. Nothing runs in a
// clone: git's files are read (stackgraph).
func (s *HandoffWorkerService) pushedBranches(ctx context.Context, h store.Handoff, task *store.Task) []string {
	var dirs []string
	if clones, err := s.db.ListLiveTaskJobClones(ctx, h.TaskID); err == nil {
		for _, c := range clones {
			if c.Repo == "" || strings.EqualFold(c.Repo, h.Repo) {
				dirs = append(dirs, c.Path)
			}
		}
	}
	if cc, err := store.ParseCodeContext(task.CodeContext); err == nil && cc != nil && cc.WorkingDir != "" && !slices.Contains(dirs, cc.WorkingDir) {
		dirs = append(dirs, cc.WorkingDir)
	}
	var out []string
	add := func(names ...string) {
		for _, n := range names {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	for _, dir := range dirs {
		names := []string{h.Branch}
		if st, err := stackgraph.Read(dir); err == nil {
			names = names[:0]
			for _, b := range st.Branches {
				names = append(names, b.Name)
			}
		} else if !errors.Is(err, stackgraph.ErrNoStack) {
			continue
		}
		pushed, err := stackgraph.OnRemote(dir, names...)
		if err != nil {
			continue
		}
		add(pushed...)
	}
	// The stack a review loop found on GitHub: every branch is on the
	// remote, and its order is GitHub's. It goes first, in its order.
	if tracked, err := s.db.ListTaskBranches(ctx, h.TaskID); err == nil {
		var stack []string
		for _, b := range tracked {
			if b.Source == BranchSourceReview && strings.EqualFold(b.Repo, h.Repo) {
				stack = append(stack, b.Branch)
			}
		}
		if len(stack) > 0 {
			rest := out
			out = nil
			add(stack...)
			add(rest...)
		}
	}
	if len(dirs) == 0 {
		if stacks, err := s.db.ListTaskStacks(ctx, h.TaskID); err == nil {
			for _, st := range stacks {
				var branches []TaskStackBranch
				if json.Unmarshal([]byte(st.Branches), &branches) != nil {
					continue
				}
				for _, b := range branches {
					if b.State == string(stackgraph.Pushed) {
						add(b.Name)
					}
				}
			}
		}
	}
	return out
}

// Stream sends a main's Events: first a pull, then a row each time one of
// its handoffs changes, until ctx ends or send fails. Rows that differ from
// the last one sent only in the agent's activity or the state of its card's
// work go at most once a second per handoff, and one that says only that the
// state still holds once a minute; other changes go at once. A handoff that
// is no longer open is sent as gone; one whose card's state could not be read
// is left out until it can be.
func (s *HandoffWorkerService) Stream(ctx context.Context, mainInstanceID string, send func(HandoffStreamMessage) error) error {
	id, err := InstanceID(ctx, s.db)
	if err != nil {
		return err
	}
	trigger, stop := s.handoffTriggers()
	defer stop()
	rescanEvery := s.opts.StreamRescan
	if rescanEvery <= 0 {
		rescanEvery = 5 * time.Second
	}
	rescan := time.NewTicker(rescanEvery)
	defer rescan.Stop()

	rows, err := s.allSummaries(ctx, mainInstanceID)
	if err != nil {
		return err
	}
	if err := send(HandoffStreamMessage{Type: HandoffStreamPull, WorkerInstanceID: id, Handoffs: rows}); err != nil {
		return err
	}
	// The pull is no row: the first change after it goes at once.
	sent := map[string]HandoffSummary{}
	sentAt := map[string]time.Time{}
	for _, r := range rows {
		sent[r.HandoffID] = r
	}
	var flush <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-trigger:
		case <-rescan.C:
		case <-flush:
		}
		rows, unread, err := s.summaries(ctx, mainInstanceID)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("handoff events: %v", err)
			continue
		}
		now := time.Now()
		var wait time.Duration
		seen := map[string]bool{}
		for _, r := range rows {
			seen[r.HandoffID] = true
			if prev, ok := sent[r.HandoffID]; ok {
				due, left := handoffRowDue(prev, r, now.Sub(sentAt[r.HandoffID]))
				if left > 0 && (wait == 0 || left < wait) {
					wait = left
				}
				if !due {
					continue
				}
			}
			row := r
			if err := send(HandoffStreamMessage{Type: HandoffStreamRow, WorkerInstanceID: id, Row: &row}); err != nil {
				return err
			}
			sent[r.HandoffID], sentAt[r.HandoffID] = r, now
		}
		for handoffID := range sent {
			if seen[handoffID] || unread[handoffID] != nil {
				continue
			}
			if err := send(HandoffStreamMessage{Type: HandoffStreamGone, WorkerInstanceID: id, HandoffID: handoffID}); err != nil {
				return err
			}
			delete(sent, handoffID)
			delete(sentAt, handoffID)
		}
		flush = nil
		if wait > 0 {
			flush = time.After(wait)
		}
	}
}

// handoffRowDue says whether a row goes, since the last one sent, and else
// how long it waits: 0 for until it differs from that one.
func handoffRowDue(last, row HandoffSummary, since time.Duration) (due bool, wait time.Duration) {
	if sameHandoffRow(last, row) {
		return !reflect.DeepEqual(last, row) && since >= handoffWorkEvery, 0
	}
	last.Activity, last.Work = row.Activity, row.Work
	if since < handoffActivityDebounce && reflect.DeepEqual(last, row) {
		return false, handoffActivityDebounce - since
	}
	return true, 0
}

// sameHandoffRow says two rows differ in nothing, or only in when their
// card's state was worked out.
func sameHandoffRow(a, b HandoffSummary) bool {
	a.Work, b.Work = undatedWork(a.Work), undatedWork(b.Work)
	return reflect.DeepEqual(a, b)
}

func undatedWork(work *WorkerWork) *WorkerWork {
	if work == nil {
		return nil
	}
	undated := *work
	undated.AsOf = time.Time{}
	return &undated
}

// handoffTriggers is a channel that receives when something a summary row
// shows may have changed in this process: a handoff, a card, an agent.
func (s *HandoffWorkerService) handoffTriggers() (<-chan struct{}, func()) {
	out := make(chan struct{}, 1)
	if s.opts.Bus == nil {
		return out, func() {}
	}
	types := []events.EventType{events.EventHandoffChanged, events.EventAgentActivityChanged, events.EventAgentStarted,
		events.EventAgentDied, events.EventAgentCompleted, events.EventCardMoved, events.EventCardUpdated, events.EventCardsRefreshed,
		// A stage change is sent at once: only an activity change, or the
		// state of the work, waits.
		events.EventAgentStageChanged, events.EventWorkItemsChanged}
	subs := make([]<-chan events.Event, 0, len(types))
	done := make(chan struct{})
	for _, t := range types {
		ch := s.opts.Bus.Subscribe(t)
		subs = append(subs, ch)
		go func() {
			for {
				select {
				case <-done:
					return
				case _, ok := <-ch:
					if !ok {
						return
					}
					select {
					case out <- struct{}{}:
					default:
					}
				}
			}
		}()
	}
	return out, func() {
		close(done)
		for _, ch := range subs {
			s.opts.Bus.Unsubscribe(ch)
		}
	}
}
