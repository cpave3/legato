package service

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Telling the operator of a decision or an alert as it appears (LEG-747), once
// each: by the decision's ID and since when it can be decided, kept in the
// database, so it is told once whichever process sees it first, after a
// restart, and wherever else it shows. An approval, a question and what an
// agent asks at its prompt are told by their own paths alone.

// attentionTellMark says that what stood before Legato told of decisions was
// taken as told.
const attentionTellMark = "attention:told-from-here"

// AttentionTellerOptions configure a teller.
type AttentionTellerOptions struct {
	// Ntfy tells the phone of a card whose bell is on, and, with Handoff
	// (notifications.handoff), of cards away on a worker. Desktop tells of
	// everything but those (notifications.os.enabled). Nil tells nobody.
	Ntfy, Desktop Notifier
	Handoff       bool
	// ServerURL is this Legato's address for a phone, nil or "" for none.
	ServerURL func() string
	// Ready says the work is as a sweep read it: until then nothing is told,
	// and nothing taken as told. Nil is ready.
	Ready func() bool
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// AttentionTeller tells of decisions and alerts.
type AttentionTeller struct {
	db        *store.Store
	attention *AttentionService
	opts      AttentionTellerOptions
	// failed is the last failure logged.
	failed string
}

func NewAttentionTeller(db *store.Store, attention *AttentionService, opts AttentionTellerOptions) *AttentionTeller {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &AttentionTeller{db: db, attention: attention, opts: opts}
}

// Run tells as Attention and the work change, and each interval, until ctx is
// done.
func (t *AttentionTeller) Run(ctx context.Context, bus *events.Bus, interval time.Duration) {
	changes, stop := bus.SubscribeInvalidations(events.EventAttentionChanged, events.EventWorkItemsChanged)
	defer stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case <-ticker.C:
		}
		t.logged(ctx, t.Tell(ctx))
	}
}

func (t *AttentionTeller) logged(ctx context.Context, err error) {
	failed := ""
	if err != nil {
		failed = err.Error()
	}
	if failed != t.failed && failed != "" && ctx.Err() == nil {
		log.Printf("attention: telling of it: %v", err)
	}
	t.failed = failed
}

// Tell tells of what appeared since.
func (t *AttentionTeller) Tell(ctx context.Context) error {
	if t.opts.Ready != nil && !t.opts.Ready() {
		return nil
	}
	// The items are of the work as it is now, whichever heard of it first.
	if t.attention.HasProducer(WorkAttentionProducer) {
		if err := t.attention.Reconcile(ctx, WorkAttentionProducer); err != nil {
			return err
		}
	}
	items, err := t.attention.List(ctx, AttentionFilter{})
	if err != nil {
		return err
	}
	told := map[string]*AttentionItem{}
	var keys []string
	for i := range items {
		if key := noticeOf(&items[i]); key != "" {
			told[key], keys = &items[i], append(keys, key)
		}
	}
	at := t.opts.Now().UTC().Format(time.RFC3339)
	if first, err := t.db.BaselineNotices(ctx, attentionTellMark, keys, at); err != nil || first {
		return err
	}
	for _, key := range keys {
		claimed, err := t.db.ClaimNotice(ctx, key, at)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if err := t.tell(ctx, told[key]); err != nil {
			return err
		}
	}
	return nil
}

// noticeOf names what is told of an item, "" for nothing. Each is told of once
// at most: one that nobody is told of, as its switch is off, is not told of
// when that is turned on.
func noticeOf(item *AttentionItem) string {
	switch {
	case item.Tier == AttentionTierAlert && item.Producer != HandoffAttentionProducer && item.SignalKind != AttentionSignalDevicesReset:
		return "alert:" + item.Producer + ":" + item.SourceKey + "@" + item.SourceRevision
	case item.Producer != WorkAttentionProducer || item.Decision == nil || item.Decision.LastKnown || item.asksNow():
		return ""
	}
	return "work:" + item.Decision.ID + "@" + item.Decision.Since.UTC().Format(time.RFC3339)
}

// tellers are what tells of an item, by the switches as they stand: of a card
// away on a worker the phone alone, with Handoff; of any other the desktop,
// and the phone where the card's bell is on. What has no card has no bell.
func (t *AttentionTeller) tellers(ctx context.Context, item *AttentionItem) ([]Notifier, error) {
	if item.Work != nil && item.Work.Worker != nil {
		tells, err := t.tellsOfAway(ctx, item.Decision)
		if err != nil || !tells {
			return nil, err
		}
		return []Notifier{t.opts.Ntfy}, nil
	}
	if item.TaskID == "" {
		return []Notifier{t.opts.Desktop}, nil
	}
	bell, err := t.db.GetTaskNotifyEnabled(ctx, item.TaskID)
	if err != nil || !bell {
		return []Notifier{t.opts.Desktop}, err
	}
	return []Notifier{t.opts.Ntfy, t.opts.Desktop}, nil
}

// tellsOfAway says the main tells of a decision of a card away on a worker:
// what the worker cannot tell of, and a review that stopped. The worker's own
// notifications tell of the rest, and of a card it is done with.
func (t *AttentionTeller) tellsOfAway(ctx context.Context, d *WorkDecision) (bool, error) {
	if !t.opts.Handoff {
		return false, nil
	}
	if d.Kind != WorkDecideBringHome && d.Kind != WorkDecideAway {
		return d.Kind == WorkDecideStuck, nil
	}
	row, err := t.db.GetAwayTask(ctx, d.thread())
	if err != nil {
		return false, err
	}
	away := awayTaskFromRow(*row)
	if d.Kind == WorkDecideAway {
		return away.Review.Stuck(), nil
	}
	return awayEnded(away) != AwayViewDone, nil
}

// tell sends it, in the background.
func (t *AttentionTeller) tell(ctx context.Context, item *AttentionItem) error {
	tellers, err := t.tellers(ctx, item)
	title, message := item.Title, item.Reason
	if item.Decision != nil {
		title = item.Decision.Verb + " · " + item.Title
	}
	link := pageAddress(t.opts.ServerURL, t.page(item))
	for _, notifier := range tellers {
		if notifier != nil && notifier.Configured() {
			go notifyLink(notifier, title, message, link)
		}
	}
	return err
}

// page is the page a notification opens.
func (t *AttentionTeller) page(item *AttentionItem) string {
	if item.WorkHref != "" {
		return item.WorkHref
	}
	if action, ok := PrimaryAction(item.Actions); ok && strings.HasPrefix(action.Href, "/") {
		return action.Href
	}
	return "/attention?view=all"
}
