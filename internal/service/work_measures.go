package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// How well Needs you does (LEG-742), from the decisions in the log of states:
// both counts of WithoutAct and NeverARow should be 0.

const (
	// WorkMeasureDays is how many days are measured when none are named, and
	// WorkMeasureDaysMost how many may be: what the log keeps.
	WorkMeasureDays     = 7
	WorkMeasureDaysMost = int(workStateLogKept / (24 * time.Hour))
	// workMeasuresListed is how many of what should not be are listed.
	workMeasuresListed = 50
)

// WorkMeasures are of Days up to now, from Since: no earlier than the first
// decision that was logged.
type WorkMeasures struct {
	Days  int       `json:"days"`
	Since time.Time `json:"since,omitzero"`
	// Entered counts the decisions that entered; those that left did by the
	// operator's act (Decided), by their parking the item (Parked), without
	// (WithoutAct), or Legato cannot tell (Unknown).
	Entered    int `json:"entered"`
	Decided    int `json:"decided"`
	Parked     int `json:"parked"`
	WithoutAct int `json:"without_act"`
	Unknown    int `json:"unknown"`
	// NeverARow counts the operator's answers, verdicts and merges that were
	// never a decision here.
	NeverARow int `json:"never_a_row"`
	// DecideSeconds is the median from when one could be decided to when it
	// was, nil for none.
	DecideSeconds *int64 `json:"decide_seconds"`
	// Left are those that left without an act, Acts those that never were a
	// decision, newest first, 50 of each at most.
	Left []store.WorkStateChange `json:"left"`
	Acts []store.WorkOperatorAct `json:"acts"`
}

// Measures are of the last days.
func (e *WorkEngine) Measures(ctx context.Context, days int) (*WorkMeasures, error) {
	m := &WorkMeasures{Days: days, Since: e.opts.Now().AddDate(0, 0, -days).UTC(), Left: []store.WorkStateChange{}, Acts: []store.WorkOperatorAct{}}
	first, err := e.db.FirstWorkDecision(ctx)
	if err != nil || first == "" {
		m.Since = time.Time{}
		return m, err
	}
	if at := storeTime(first); at.After(m.Since) {
		m.Since = at
	}
	lines, err := e.db.ListWorkDecisionLog(ctx, m.Since)
	if err != nil {
		return nil, err
	}
	m.count(lines)
	return m, e.countActs(ctx, m)
}

func (m *WorkMeasures) count(lines []store.WorkStateChange) {
	var took []int64
	for _, line := range lines {
		switch line.Event {
		case store.WorkDecisionEntered:
			m.Entered++
		case store.WorkDecisionDecided:
			m.Decided++
			took = append(took, max(0, int64(storeTime(line.At).Sub(storeTime(line.Since)).Seconds())))
		case store.WorkDecisionParked:
			m.Parked++
		case store.WorkDecisionLeft:
			m.WithoutAct++
			m.Left = append(m.Left, line)
		default:
			m.Unknown++
		}
	}
	slices.Reverse(m.Left)
	m.Left = m.Left[:min(len(m.Left), workMeasuresListed)]
	if len(took) > 0 {
		slices.Sort(took)
		m.DecideSeconds = &took[len(took)/2]
	}
}

// countActs counts what the operator did that never was a decision.
func (e *WorkEngine) countActs(ctx context.Context, m *WorkMeasures) error {
	entered, err := e.db.ListWorkDecisionsEntered(ctx)
	if err != nil {
		return err
	}
	acts, err := e.db.ListWorkOperatorActs(ctx, m.Since)
	if err != nil {
		return err
	}
	operator, err := e.db.GetInstanceValue(ctx, operatorLoginKey)
	if err != nil {
		return err
	}
	apps, err := workAppLogins(ctx, e.db, e.opts)
	if err != nil {
		return err
	}
	who := WorkFacts{Operator: operator}
	for _, act := range slices.Backward(acts) {
		if slices.Contains(entered, act.Decision) || who.mergedByOther(act, apps) {
			continue
		}
		if m.NeverARow++; len(m.Acts) < workMeasuresListed {
			m.Acts = append(m.Acts, act)
		}
	}
	return nil
}

// mergedByOther says an act is a merge that was not the operator's to make.
func (f *WorkFacts) mergedByOther(act store.WorkOperatorAct, apps []string) bool {
	if !strings.HasPrefix(act.Decision, WorkDecideMerge+":") {
		return false
	}
	return act.ByItself || f.mergerOf(&WorkPRFact{Author: act.Author, ByApp: anyLogin(apps, act.Author)}) != ""
}
