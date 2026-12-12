package store

import "context"

// Review presets on the loop record (LEG-1066): a loop freezes the review
// preset it runs when it opens, and each pass records the preset's digest
// and its baseline. The store knows nothing of what a preset holds; the
// review service resolves it. See docs/ai/database.md § Loop record.

// ReviewLoopPreset is a review preset as a loop freezes it: its name, the
// digest of its canonical form, and the canonical form (JSON).
type ReviewLoopPreset struct {
	Name     string
	Digest   string
	Resolved string
}

// FreezePreset sets the review preset the loop opens with.
func (l *ReviewLoop) FreezePreset(p ReviewLoopPreset) {
	l.Preset, l.PresetDigest, l.PresetResolved = &p.Name, &p.Digest, &p.Resolved
}

// FrozenPreset is the review preset the loop froze; false for a loop from
// before review presets (its columns NULL), which reads as legato-v1.
func (l ReviewLoop) FrozenPreset() (ReviewLoopPreset, bool) {
	if l.Preset == nil || l.PresetDigest == nil {
		return ReviewLoopPreset{}, false
	}
	p := ReviewLoopPreset{Name: *l.Preset, Digest: *l.PresetDigest}
	if l.PresetResolved != nil {
		p.Resolved = *l.PresetResolved
	}
	return p, true
}

// SetReviewLoopPreset sets the review preset a loop this store opens
// freezes when its opener names none: a handed-off card's loop the store
// opens itself, among others. Until it is set such a loop's columns stay
// NULL, which reads as legato-v1 too.
func (s *Store) SetReviewLoopPreset(p ReviewLoopPreset) {
	s.reviewPreset.Store(&p)
}

// withReviewPreset is l with the store's review preset frozen, unless it
// names one of its own.
func (s *Store) withReviewPreset(l ReviewLoop) ReviewLoop {
	if l.Preset != nil {
		return l
	}
	if p := s.reviewPreset.Load(); p != nil {
		l.FreezePreset(*p)
	}
	return l
}

// SetReviewLoopPassBaseline records the pass a loop's pass is reviewed
// against (0: none). ErrNotFound when the loop has no such pass.
func (s *Store) SetReviewLoopPassBaseline(ctx context.Context, loopID string, pass, baseline int) error {
	result, err := s.db.ExecContext(ctx, `UPDATE review_loop_passes SET baseline_pass = ? WHERE loop_id = ? AND pass = ?`, baseline, loopID, pass)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}
