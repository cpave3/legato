package service

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// A main's Attention for its workers: one that refuses it, or is unreachable,
// while it holds away tasks, with a phone notification. The away tasks
// themselves are work items: what they need of the operator is their decision
// (bring_home, or the worker's own; LEG-747). See docs/ai/attention.md
// § Handoff.

// HandoffAttentionProducer is the producer of the items below.
const HandoffAttentionProducer = "handoff"

const (
	// The kinds of an away task's items, which are made no more: a setting or
	// a client may name them.
	AttentionSignalHandoffDone        = "handoff_done"
	AttentionSignalHandoffFailed      = "handoff_failed"
	AttentionSignalHandoffLost        = "handoff_lost"
	AttentionSignalHandoffReviewStuck = "handoff_review_stuck"
	// AttentionSignalWorkerNotAccepting: a worker refuses this main's token
	// (401); pair again. One per worker.
	AttentionSignalWorkerNotAccepting = "worker_not_accepting"
	// AttentionSignalWorkerUnreachable: a worker holding away tasks has
	// been unreachable for WorkerUnreachableAttentionAfter. One per worker.
	AttentionSignalWorkerUnreachable = "worker_unreachable"
)

// WorkerUnreachableAttentionAfter is how long a worker holding away tasks
// may be unreachable before the main raises it.
const WorkerUnreachableAttentionAfter = 15 * time.Minute

// HandoffAttentionOptions configure the handoff producer.
type HandoffAttentionOptions struct {
	// Now is the clock of the 15 minutes; time.Now when nil.
	Now func() time.Time
	// Location is the time zone an outage's start is written in;
	// time.Local when nil.
	Location *time.Location
	// Notifier sends the phone notifications; nil sends none.
	Notifier Notifier
	// ServerURL is this Legato's address for a phone, for the
	// notification's link; nil or "" for none.
	ServerURL func() string
}

// HandoffAttentionAdapter is the handoff producer.
type HandoffAttentionAdapter struct {
	db   *store.Store
	opts HandoffAttentionOptions
}

func NewHandoffAttentionAdapter(db *store.Store, opts HandoffAttentionOptions) *HandoffAttentionAdapter {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Location == nil {
		opts.Location = time.Local
	}
	return &HandoffAttentionAdapter{db: db, opts: opts}
}

func (a *HandoffAttentionAdapter) Producer() string { return HandoffAttentionProducer }

// Register adds the producer to an Attention service, reconciled as rows,
// pulls and changes of reach reach the board (EventCardUpdated,
// EventCardsRefreshed).
func (a *HandoffAttentionAdapter) Register(attention *AttentionService) error {
	return attention.RegisterProducerWithEvents(a, events.EventCardUpdated, events.EventCardsRefreshed)
}

// Watch reconciles the producer every interval, so that a worker down for
// 15 minutes is raised although nothing else changes. It stops with ctx or
// the returned function.
func (a *HandoffAttentionAdapter) Watch(ctx context.Context, attention *AttentionService, interval time.Duration) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := attention.Reconcile(ctx, a.Producer()); err != nil && ctx.Err() == nil {
					log.Printf("attention: %v", err)
				}
			}
		}
	}()
	return cancel
}

// handoffNotice is a state the phone is told of: an item's title and
// message, and where its link opens.
type handoffNotice struct {
	key, title, message, path string
}

func (a *HandoffAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	rows, err := a.db.ListAwayTasks(ctx)
	if err != nil {
		return nil, err
	}
	var items []AttentionInput
	var notices []handoffNotice
	awayOn := map[string]int{}
	for _, row := range rows {
		awayOn[row.WorkerInstanceID]++
	}
	workers, err := a.db.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range workers {
		item, notice, ok := a.workerItem(w, awayOn[w.InstanceID])
		if ok {
			items = append(items, item)
			notices = append(notices, notice)
		}
	}
	a.notify(ctx, notices)
	return items, nil
}

// workerItem is a worker's item, if it holds away tasks and no longer
// accepts this main, or has been unreachable for 15 minutes.
func (a *HandoffAttentionAdapter) workerItem(w store.Worker, away int) (AttentionInput, handoffNotice, bool) {
	if away == 0 {
		return AttentionInput{}, handoffNotice{}, false
	}
	name := w.Name
	if name == "" {
		name = w.InstanceID
	}
	tasks := fmt.Sprintf("%d away tasks", away)
	if away == 1 {
		tasks = "1 away task"
	}
	item := AttentionInput{
		Category: "handoff", Urgency: "high",
		Navigation: AttentionNavigation{Kind: "settings", Target: "workers"},
	}
	switch {
	case w.RefusedAt != nil:
		item.SignalKind, item.SourceKey, item.SourceRevision = AttentionSignalWorkerNotAccepting, "worker:"+w.InstanceID+":refused", *w.RefusedAt
		item.Title = name + " no longer accepts this main"
		item.Reason = fmt.Sprintf("Pair again to follow its %s and bring them back.", tasks)
		item.Detail = name + " refused this main's token: it was unpaired there. Until it is paired again, the Away lane keeps what " + name + " last said."
		item.Actions = []AttentionAction{{ID: "pair", Label: "Pair again", Kind: "navigate", Intent: "primary"}}
	case w.UnreachableSince != nil:
		since, err := time.Parse(time.RFC3339, *w.UnreachableSince)
		if err != nil || a.opts.Now().Sub(since) < WorkerUnreachableAttentionAfter {
			return AttentionInput{}, handoffNotice{}, false
		}
		item.SignalKind, item.SourceKey, item.SourceRevision = AttentionSignalWorkerUnreachable, "worker:"+w.InstanceID+":unreachable", *w.UnreachableSince
		item.Title = fmt.Sprintf("%s unreachable since %s, %s", name, a.clock(since), tasks)
		item.Reason = "Legato keeps trying to reach it. If it is gone, take its tasks back from the Away lane."
		item.Actions = []AttentionAction{{ID: "open", Label: "Open Settings › Workers", Kind: "navigate", Intent: "primary"}}
	default:
		return AttentionInput{}, handoffNotice{}, false
	}
	return item, handoffNotice{key: item.SourceKey + "@" + item.SourceRevision, title: item.Title, message: item.Reason, path: "/settings#workers"}, true
}

// clock writes a time as the person reads it: the time of day today, else
// the date too.
func (a *HandoffAttentionAdapter) clock(t time.Time) string {
	t, now := t.In(a.opts.Location), a.opts.Now().In(a.opts.Location)
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// notify tells the phone of each state not told of before by any Legato on
// this database. The claim is made first, so a failed send is not retried.
func (a *HandoffAttentionAdapter) notify(ctx context.Context, notices []handoffNotice) {
	if a.opts.Notifier == nil || !a.opts.Notifier.Configured() {
		return
	}
	for _, n := range notices {
		claimed, err := a.db.ClaimNotice(ctx, n.key, a.opts.Now().UTC().Format(time.RFC3339))
		if err != nil {
			log.Printf("attention: recording a handoff notification: %v", err)
			continue
		}
		if claimed {
			go func() {
				if err := notifyLink(a.opts.Notifier, n.title, n.message, pageAddress(a.opts.ServerURL, n.path)); err != nil {
					log.Printf("attention: a handoff notification: %v", err)
				}
			}()
		}
	}
}

// pageAddress is a page of this Legato's web UI as a phone opens it, "" while
// its address is not known.
func pageAddress(serverURL func() string, path string) string {
	if serverURL == nil {
		return ""
	}
	base := strings.TrimRight(serverURL(), "/")
	if base == "" {
		return ""
	}
	return base + path
}

// notifyLink sends a notification that opens link, where the notifier can.
func notifyLink(notifier Notifier, title, message, link string) error {
	if linker, ok := notifier.(LinkNotifier); ok {
		return linker.NotifyLink(title, message, link)
	}
	return notifier.Notify(title, message)
}
