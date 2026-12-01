package service

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The one order of Attention's items, which every client gets (LEG-747):
// approvals and questions that an agent waits on now, then the work's
// decisions by Mission Control's rank, then alerts, then the rest. And what is
// joined to an item as it is listed: its work item and its decision, as Mission
// Control has them.

// ErrAttentionDecision refuses to dismiss a decision.
var ErrAttentionDecision = errors.New("this is a decision, so it cannot be dismissed: it goes once it is made, or no longer needed")

// SetWork has the items say which are decisions of work items, as work has
// them. Call it before the service is used.
func (s *AttentionService) SetWork(work AttentionWork) { s.work = work }

// workItems is the work; none without it.
func (s *AttentionService) workItems(ctx context.Context) ([]WorkItem, error) {
	if s.work == nil {
		return nil, nil
	}
	items, err := s.work.List(ctx)
	return items.Items, err
}

// streamDecision is a decision with its item.
type streamDecision struct {
	item     *WorkItem
	decision *WorkDecision
}

// streamWork are the decisions of the work as entries find theirs: by the key
// of their own, and by the ID of their record.
type streamWork struct {
	entries, records map[string]streamDecision
}

func newStreamWork(items []WorkItem) streamWork {
	out := streamWork{entries: map[string]streamDecision{}, records: map[string]streamDecision{}}
	for i := range items {
		item := &items[i]
		lead := item.led()
		if lead == nil {
			continue
		}
		if key := item.entryKey(lead); out.entries[key].decision == nil {
			out.entries[key] = streamDecision{item, lead}
		}
		if item.recorded(lead) {
			out.records[lead.On.ID] = streamDecision{item, lead}
		}
		for j := range item.Also {
			if d := &item.Also[j]; item.recorded(d) {
				out.records[d.On.ID] = streamDecision{item, d}
			}
		}
	}
	return out
}

// of is the decision an entry is, its nil decision for none.
func (w streamWork) of(producer, sourceKey string) streamDecision {
	switch {
	case producer == WorkAttentionProducer:
		return w.entries[sourceKey]
	case hasRecords(producer):
		return w.records[sourceKey]
	}
	return streamDecision{}
}

// join gives the items their decisions. Work that cannot be read leaves them
// as they were last known, without.
func (s *AttentionService) join(ctx context.Context, items []AttentionItem) error {
	work, err := s.workItems(ctx)
	decisions := newStreamWork(work)
	for i := range items {
		items[i].decided(decisions.of(items[i].Producer, items[i].SourceKey))
	}
	return err
}

func (item *AttentionItem) decided(of streamDecision) {
	item.NoDismiss = of.decision != nil || (item.Producer == WorkAttentionProducer && isWorkDecision(item.SignalKind))
	if of.decision == nil {
		return
	}
	item.Decision, item.Work, item.TaskKey, item.WorkHref = of.decision, of.item.shown(), of.item.Key, workItemPath(of.item.TaskID)
	if item.Producer == WorkAttentionProducer {
		item.Title, item.Reason = cmp.Or(of.item.Title, of.item.Key), of.item.why(of.decision)
	}
}

// The places of the order.
const (
	streamAsked = iota
	streamDecided
	streamAlerts
	streamRest
	streamFYI
)

func (item *AttentionItem) place() int {
	switch {
	case item.asksNow():
		return streamAsked
	case isWorkDecision(item.SignalKind):
		return streamDecided
	case item.Tier == AttentionTierAlert:
		return streamAlerts
	case item.Tier == AttentionTierFYI:
		return streamFYI
	}
	return streamRest
}

// asksNow says an agent waits for the operator's word.
func (item *AttentionItem) asksNow() bool {
	switch item.SignalKind {
	case AttentionSignalApproval, AttentionSignalOperatorQuestion, AttentionSignalOperatorAction, AttentionSignalWorkQuestion, AttentionSignalWorkApproval:
		return true
	}
	return false
}

// rowOf is an item as a row of Needs you. An ask with no work item frees
// nothing.
func (item *AttentionItem) rowOf() (since time.Time, unblocks int, key string, lastKnown bool) {
	d := item.Decision
	if d == nil {
		return storeTime(item.CreatedAt), 0, item.SourceKey, item.NoDismiss && item.Producer == WorkAttentionProducer
	}
	if d.Unblocks != nil {
		unblocks = d.Unblocks.Count
	}
	// A record is what it says, whatever the work rests on.
	return d.Since, unblocks, item.TaskKey, d.LastKnown && item.Producer == WorkAttentionProducer
}

// compareStream puts a before b as Mission Control ranks its rows (needsYou):
// what frees most first, then the oldest; those last known after, by key.
func compareStream(a, b *AttentionItem) int {
	if by := cmp.Compare(a.place(), b.place()); by != 0 || a.place() > streamDecided {
		return by
	}
	aSince, aFrees, aKey, aLast := a.rowOf()
	bSince, bFrees, bKey, bLast := b.rowOf()
	byKey := cmp.Or(cmp.Compare(aKey, bKey), cmp.Compare(a.TaskID, b.TaskID), cmp.Compare(a.SourceKey, b.SourceKey))
	switch {
	case aLast != bLast:
		if bLast {
			return -1
		}
		return 1
	case aLast:
		return byKey
	}
	return cmp.Or(cmp.Compare(bFrees, aFrees), aSince.Compare(bSince), byKey)
}

// order puts the items in the order, ranked from 1. What is not ranked stays
// as it was listed.
func order(items []AttentionItem) {
	slices.SortStableFunc(items, func(a, b AttentionItem) int { return compareStream(&a, &b) })
	for i := range items {
		items[i].Rank = i + 1
	}
}

// withoutRepeats leaves out an operator question that its agent also asks with
// its tool's own question prompt: one wait is one item.
func (s *AttentionService) withoutRepeats(ctx context.Context, items []AttentionItem) ([]AttentionItem, error) {
	if !slices.ContainsFunc(items, isOperatorQuestion) {
		return items, nil
	}
	approvals, err := s.store.ListApprovals(ctx, store.ApprovalFilter{Status: store.ApprovalPending})
	if err != nil {
		return nil, err
	}
	open, err := s.store.ListOpenOperatorItems(ctx)
	if err != nil {
		return nil, err
	}
	questioned, repeats := map[string]bool{}, map[string]bool{}
	for _, approval := range approvals {
		if approval.Source == ApprovalSourceAgentQuestion && approval.ExecutionID != "" {
			questioned[approval.ExecutionID] = true
		}
	}
	for _, item := range open {
		repeats[item.ID] = questioned[item.ExecutionID]
	}
	return slices.DeleteFunc(items, func(item AttentionItem) bool { return isOperatorQuestion(item) && repeats[item.SourceKey] }), nil
}

func isOperatorQuestion(item AttentionItem) bool {
	return item.Producer == OperatorItemsAttentionProducer && item.SignalKind == AttentionSignalOperatorQuestion
}

// refuseDismissal refuses to dismiss a decision. One whose work cannot be read
// is refused too, where it may be one.
func (s *AttentionService) refuseDismissal(ctx context.Context, stored *store.AttentionItem) error {
	if stored.Producer == WorkAttentionProducer && isWorkDecision(stored.SignalKind) {
		return ErrAttentionDecision
	}
	if !hasRecords(stored.Producer) {
		return nil
	}
	work, err := s.workItems(ctx)
	if err != nil {
		return err
	}
	if newStreamWork(work).of(stored.Producer, stored.SourceKey).decision != nil {
		return ErrAttentionDecision
	}
	return nil
}

// reopenDecisions opens the items that are decisions and were dismissed: before
// this Legato (LEG-747), or by an older one beside it, or before they were one.
func (s *AttentionService) reopenDecisions(ctx context.Context) error {
	work, err := s.workItems(ctx)
	if err != nil {
		return err
	}
	decisions := newStreamWork(work)
	records := slices.Collect(maps.Keys(decisions.records))
	for producer, keys := range map[string][]string{WorkAttentionProducer: slices.Collect(maps.Keys(decisions.entries)), "approvals": records, OperatorItemsAttentionProducer: records} {
		reopened, err := s.store.ReopenAttention(ctx, producer, keys)
		if err != nil {
			return err
		}
		if reopened > 0 {
			s.publish(&store.AttentionItem{Producer: producer}, "upserted")
		}
	}
	return nil
}

// RetiredAttentionProducers made items of the work before the state engine
// did: they judge nothing any more (LEG-747). Nothing of theirs is listed, as no
// Legato registers them: an older Legato on the database, which no migration stops, may make it still.
var RetiredAttentionProducers = []string{"workflows", "pull_requests", "agents", "interrupted_agents", "plans"}

// Retire resolves what the retired producers left open or dismissed. It is
// asked at each start and sweep: an older Legato may make it again.
func (s *AttentionService) Retire(ctx context.Context) error {
	n, err := s.store.RetireAttention(ctx, RetiredAttentionProducers)
	if n > 0 {
		log.Printf("attention: resolved %d items of producers that are no more", n)
		s.publish(&store.AttentionItem{}, "resolved")
	}
	return err
}
