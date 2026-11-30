package service

import (
	"slices"
	"time"
)

// A worker's word for a card's state (HandoffSummary.Work) is another
// machine's: its main takes the state and what is said of it, and no more
// than that (LEG-739). Its lane is worked out again (workAway).

const (
	// keptWorkText is the longest text kept of it, in bytes, and
	// keptWorkConditions how many conditions.
	keptWorkText       = 500
	keptWorkConditions = 20
	// keptWorkAhead is how far a worker's clock may be ahead: a time past
	// that is none.
	keptWorkAhead = 5 * time.Minute
)

// keptWork is what a main keeps of the state a worker sent, received at now:
// nil for none, or one it does not know.
func keptWork(sent *WorkerWork, now time.Time) *WorkerWork {
	if sent == nil || !knownWorkState(sent.State) {
		return nil
	}
	kept := &WorkerWork{AsOf: keptWorkTime(sent.AsOf, now), WorkState: WorkState{
		State: sent.State, Lane: workLanes[sent.State], Reason: cutBytes(sent.Reason, keptWorkText), Rule: cutBytes(sent.Rule, keptWorkText),
		Pass: max(sent.Pass, 0), LastProgressAt: keptWorkTime(sent.LastProgressAt, now), Conditions: []WorkCondition{},
	}}
	for _, c := range sent.Conditions[:min(len(sent.Conditions), keptWorkConditions)] {
		kept.Conditions = append(kept.Conditions, WorkCondition{Predicate: cutBytes(c.Predicate, keptWorkText), Target: cutBytes(c.Target, keptWorkText),
			Source: cutBytes(c.Source, keptWorkText), Reason: cutBytes(c.Reason, keptWorkText)})
	}
	if d := sent.Decision; d != nil {
		kept.Decision = &WorkDecision{ID: cutBytes(d.ID, keptWorkText), Kind: cutBytes(d.Kind, keptWorkText),
			Verb: cutBytes(d.Verb, keptWorkText), Target: cutBytes(d.Target, keptWorkText)}
	}
	for _, name := range sent.Behind {
		if _, known := WorkSourceBudgets[name]; known && !slices.Contains(kept.Behind, name) {
			kept.Behind = append(kept.Behind, name)
		}
	}
	return kept
}

func keptWorkTime(at, now time.Time) time.Time {
	if at.After(now.Add(keptWorkAhead)) {
		return time.Time{}
	}
	return at
}
