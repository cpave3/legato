package service

import (
	"context"
	"errors"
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

const (
	// attentionTellMark says that what stood before Legato told of decisions
	// was taken as told.
	attentionTellMark = "attention:told-from-here"
	// attentionTellTries is how often one is sent on a channel that fails.
	attentionTellTries = 3
	// attentionTellLate is how long before a teller started what nobody told a
	// channel of may have appeared: what is older is taken as told, so that a
	// channel that comes back, or is new, is not told of all that stands.
	attentionTellLate = time.Hour
	// attentionToldKept is how long what was told is kept once it is no longer
	// open, and attentionToldPrune how often older is dropped.
	attentionToldKept  = 30 * 24 * time.Hour
	attentionToldPrune = time.Hour
)

// The channels, each told of an item once.
const (
	tellPhone   = "phone"
	tellDesktop = "desktop"
)

// desktopShower is a notifier that may have no desktop to show on, as the
// service of a machine nobody is logged in to.
type desktopShower interface{ CanShow() bool }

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
	// failed is the last failure logged, pruned when what was told was.
	failed          string
	started, pruned time.Time
}

func NewAttentionTeller(db *store.Store, attention *AttentionService, opts AttentionTellerOptions) *AttentionTeller {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &AttentionTeller{db: db, attention: attention, opts: opts, started: opts.Now()}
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

// Tell tells of what appeared since. Work that cannot be read is nothing to go
// by: not to tell of, nor to take as told.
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
	items, unread, err := t.attention.listed(ctx)
	if err := errors.Join(err, unread); err != nil {
		return err
	}
	if first, err := t.db.BaselineNotices(ctx, attentionTellMark, channelNotices(items), t.at()); err != nil || first {
		return err
	}
	var failed []error
	for i := range items {
		failed = append(failed, t.tell(ctx, &items[i]))
	}
	return errors.Join(append(failed, t.prune(ctx, items))...)
}

func (t *AttentionTeller) at() string { return t.opts.Now().UTC().Format(time.RFC3339) }

// channelNotices names what is told of items, on each channel.
func channelNotices(items []AttentionItem) []string {
	var out []string
	for i := range items {
		if notice := noticeOf(&items[i]); notice != "" {
			out = append(out, notice+"#"+tellPhone, notice+"#"+tellDesktop)
		}
	}
	return out
}

// noticeOf names what is told of an item, "" for nothing: of an alert by when
// it was listed too, as one that went and is true again is another.
func noticeOf(item *AttentionItem) string {
	switch {
	case item.asksNow() || strings.HasPrefix(item.SourceKey, untiedAgentKey):
		return "" // its own path tells of it
	case item.Tier == AttentionTierAlert && item.Producer != HandoffAttentionProducer && item.SignalKind != AttentionSignalDevicesReset:
		return "alert:" + item.Producer + ":" + item.SourceKey + "@" + item.SourceRevision + "@" + item.CreatedAt
	case item.Producer != WorkAttentionProducer || item.Decision == nil:
		return ""
	}
	return "work:" + item.SourceKey + "@" + item.Decision.Since.UTC().Format(time.RFC3339)
}

// tellPart is one channel's part of telling: nobody is told by a nil notifier,
// whose switch is off, and not later either.
type tellPart struct {
	channel string
	to      Notifier
}

// tell tells of an item what each channel was not told of it. One that is last
// known is not told of until it is read.
func (t *AttentionTeller) tell(ctx context.Context, item *AttentionItem) error {
	notice := noticeOf(item)
	if notice == "" || (item.Decision != nil && item.Decision.LastKnown) {
		return nil
	}
	parts, err := t.parts(ctx, item)
	if err != nil {
		return err
	}
	for _, part := range parts {
		claim := notice + "#" + part.channel
		claimed, err := t.db.ClaimNotice(ctx, claim, t.at())
		if err != nil {
			return err
		}
		if claimed && part.to != nil {
			go t.send(context.WithoutCancel(ctx), claim, part.to, item)
		}
	}
	return nil
}

// parts are who is told of an item, by the switches as they stand: of a card
// away on a worker the phone alone, with Handoff; of any other the desktop, and
// the phone where the card's bell is on. What has no card has no bell. A channel
// that this process does not have, or cannot show on, is another's to take.
func (t *AttentionTeller) parts(ctx context.Context, item *AttentionItem) ([]tellPart, error) {
	phone, err := t.phoneTold(ctx, item)
	if err != nil {
		return nil, err
	}
	late := t.started.Sub(appeared(item)) >= attentionTellLate
	var parts []tellPart
	for _, channel := range []struct {
		name string
		to   Notifier
		told bool
	}{{tellPhone, t.opts.Ntfy, phone}, {tellDesktop, t.opts.Desktop, item.Work == nil || item.Work.Worker == nil}} {
		if !canTell(channel.to) {
			continue
		}
		part := tellPart{channel: channel.name}
		if channel.told && !late {
			part.to = channel.to
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// appeared is when an item did: when it was listed, or its decision could be
// made since.
func appeared(item *AttentionItem) time.Time {
	at := storeTime(item.CreatedAt)
	if item.Decision != nil && item.Decision.Since.After(at) {
		return item.Decision.Since
	}
	return at
}

// canTell says a notifier is configured, and has where to show.
func canTell(to Notifier) bool {
	if to == nil || !to.Configured() {
		return false
	}
	shower, ok := to.(desktopShower)
	return !ok || shower.CanShow()
}

// phoneTold says the phone is told of an item.
func (t *AttentionTeller) phoneTold(ctx context.Context, item *AttentionItem) (bool, error) {
	if item.Work != nil && item.Work.Worker != nil {
		return t.tellsOfAway(ctx, item.Decision)
	}
	if item.TaskID == "" {
		return false, nil
	}
	return t.db.GetTaskNotifyEnabled(ctx, item.TaskID)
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

// send tells of an item on a channel. One that fails is not told: what was
// claimed of it is let go, to be tried again, a few times in all.
func (t *AttentionTeller) send(ctx context.Context, claim string, to Notifier, item *AttentionItem) {
	title := item.Title
	if item.Decision != nil {
		title = item.Decision.Verb + " · " + item.Title
	}
	err := notifyLink(to, title, item.Reason, pageAddress(t.opts.ServerURL, t.page(item)))
	if err == nil {
		return
	}
	log.Printf("attention: telling of %s: %v", claim, err)
	if err := t.db.ReleaseNotice(ctx, claim, attentionTellTries, t.at()); err != nil {
		log.Printf("attention: %v", err)
	}
}

// prune drops what was told of what is no longer open, once it is old.
func (t *AttentionTeller) prune(ctx context.Context, items []AttentionItem) error {
	now := t.opts.Now()
	if now.Sub(t.pruned) < attentionToldPrune {
		return nil
	}
	t.pruned = now
	open := append(channelNotices(items), attentionTellMark)
	for _, item := range items {
		if item.Producer == HandoffAttentionProducer {
			open = append(open, item.SourceKey+"@"+item.SourceRevision)
		}
	}
	return t.db.PruneNotices(ctx, open, now.Add(-attentionToldKept))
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
