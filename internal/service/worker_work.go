package service

import (
	"slices"
	"strings"
)

// A worker's word for a card's state (HandoffSummary.Work) is another
// machine's: its main takes the state and what is said of it, and no more
// than that (LEG-739). Its lane is worked out again (workAway).

const (
	// keptWorkText is the longest text kept of it, in bytes, and
	// keptWorkConditions and keptWorkDecisions how many conditions, and
	// decisions beside the one that leads.
	keptWorkText       = 500
	keptWorkConditions = 20
	keptWorkDecisions  = 10
)

// keptWork is what a main keeps of the state a worker sent: nil for none, or
// one it does not know.
func keptWork(sent *WorkerWork) *WorkerWork {
	if sent == nil || !knownWorkState(sent.State) {
		return nil
	}
	kept := &WorkerWork{AsOf: sent.AsOf, WorkState: WorkState{
		State: sent.State, Lane: workLanes[sent.State], Reason: cutBytes(sent.Reason, keptWorkText), Rule: cutBytes(sent.Rule, keptWorkText),
		Pass: max(sent.Pass, 0), LastProgressAt: sent.LastProgressAt, SlowAt: sent.SlowAt, Conditions: []WorkCondition{},
	}}
	for _, c := range sent.Conditions[:min(len(sent.Conditions), keptWorkConditions)] {
		kept.Conditions = append(kept.Conditions, keptCondition(c))
	}
	if sent.Decision != nil {
		kept.Decision = keptDecision(*sent.Decision)
	}
	for _, d := range sent.Also[:min(len(sent.Also), keptWorkDecisions)] {
		if d := keptDecision(d); d != nil {
			kept.Also = append(kept.Also, *d)
		}
	}
	kept.Stall = keptStall(sent.Stall)
	for _, name := range sent.Behind {
		if _, known := WorkSourceBudgets[name]; known && !slices.Contains(kept.Behind, name) {
			kept.Behind = append(kept.Behind, name)
		}
	}
	return kept
}

// keptDecision is what a main keeps of a decision, nil for one that this
// Legato could not have made. Its choices are the worker's to offer, its
// target an address there; of the rest only what is an address is kept.
func keptDecision(sent WorkDecision) *WorkDecision {
	cut := func(text string) string { return cutBytes(text, keptWorkText) }
	kept, err := newWorkDecision(WorkDecision{ID: cut(sent.ID), Kind: cut(sent.Kind), Verb: cut(sent.Verb), Target: cut(sent.Target),
		Reason: cut(sent.Reason), Since: sent.Since, ClearedWhen: cut(sent.ClearedWhen), GitHub: sent.GitHub})
	if err != nil || !workAddress(kept.Target) {
		return nil
	}
	return kept
}

// workAddress says a decision's target is an address of a web UI, or an
// https one.
func workAddress(target string) bool {
	return (strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "//") && !strings.HasPrefix(target, `/\`)) || strings.HasPrefix(target, "https://")
}

// keptStall is what a main keeps of a stall: what stalled and since when, and
// its next try. It is healed or nudged on the worker alone.
func keptStall(sent *WorkStall) *WorkStall {
	if sent == nil {
		return nil
	}
	kept := &WorkStall{Key: cutBytes(sent.Key, keptWorkText), Rule: cutBytes(sent.Rule, keptWorkText), Since: sent.Since}
	if h := sent.Healing; h != nil {
		kept.Healing = &WorkHealing{Act: cutBytes(h.Act, keptWorkText), Try: max(h.Try, 0), Of: max(h.Of, 0), NextAt: h.NextAt}
	}
	return kept
}

// keptCondition is what a main keeps of a condition: not its ID, nor the card
// its target is of, which are the worker's own.
func keptCondition(c WorkCondition) WorkCondition {
	cut := func(text string) string { return cutBytes(text, keptWorkText) }
	kept := WorkCondition{Predicate: cut(c.Predicate), Target: cut(c.Target), Label: cut(c.Label), Source: cut(c.Source),
		DeclaredBy: cut(c.DeclaredBy), Reason: cut(c.Reason), On: cut(c.On), Answer: WorkUnknown}
	if c.Answer == WorkUnmet {
		kept.Answer, kept.LastKnown = WorkUnmet, c.LastKnown
	}
	return kept
}
