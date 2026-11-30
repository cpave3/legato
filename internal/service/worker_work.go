package service

import "slices"

// A worker's word for a card's state (HandoffSummary.Work) is another
// machine's: its main takes the state and what is said of it, and no more
// than that (LEG-739). Its lane is worked out again (workAway).

const (
	// keptWorkText is the longest text kept of it, in bytes, and
	// keptWorkConditions how many conditions.
	keptWorkText       = 500
	keptWorkConditions = 20
)

// keptWork is what a main keeps of the state a worker sent: nil for none, or
// one it does not know.
func keptWork(sent *WorkerWork) *WorkerWork {
	if sent == nil || !knownWorkState(sent.State) {
		return nil
	}
	kept := &WorkerWork{AsOf: sent.AsOf, WorkState: WorkState{
		State: sent.State, Lane: workLanes[sent.State], Reason: cutBytes(sent.Reason, keptWorkText), Rule: cutBytes(sent.Rule, keptWorkText),
		Pass: max(sent.Pass, 0), LastProgressAt: sent.LastProgressAt, Conditions: []WorkCondition{},
	}}
	for _, c := range sent.Conditions[:min(len(sent.Conditions), keptWorkConditions)] {
		kept.Conditions = append(kept.Conditions, keptCondition(c))
	}
	if d := sent.Decision; d != nil {
		kept.Decision = &WorkDecision{ID: cutBytes(d.ID, keptWorkText), Kind: cutBytes(d.Kind, keptWorkText),
			Verb: cutBytes(d.Verb, keptWorkText), Target: cutBytes(d.Target, keptWorkText)}
	}
	kept.Stall = keptStall(sent.Stall)
	for _, name := range sent.Behind {
		if _, known := WorkSourceBudgets[name]; known && !slices.Contains(kept.Behind, name) {
			kept.Behind = append(kept.Behind, name)
		}
	}
	return kept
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
