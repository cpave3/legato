package service

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/cpave3/legato/internal/engine/store"
)

// A review loop freezes the review preset it runs when it opens (LEG-1066):
// legato-v1, the only preset in phase 0. A loop or pass from before review
// presets (its columns NULL) reads as legato-v1 with its current digest.

// ErrUnknownReviewPreset is a loop frozen with a review preset this Legato
// does not have.
var ErrUnknownReviewPreset = errors.New("unknown review preset")

// legatoV1Resolved is legato-v1 resolved against the built-in modules,
// once.
var legatoV1Resolved = sync.OnceValue(func() ResolvedReviewPreset {
	p, err := BuiltinReviewModules().Resolve(LegatoV1ReviewPreset())
	if err != nil {
		panic(fmt.Sprintf("legato-v1: %v", err)) // a programming error, held by its tests
	}
	return p
})

// frozenReviewPreset is a resolved preset as a loop freezes it.
func frozenReviewPreset(p ResolvedReviewPreset) store.ReviewLoopPreset {
	return store.ReviewLoopPreset{Name: p.Name, Digest: p.Digest(), Resolved: string(p.Canonical())}
}

// freezeReviewPreset gives a loop about to open legato-v1, unless its
// opener named a preset.
func freezeReviewPreset(l *store.ReviewLoop) {
	if l.Preset == nil {
		l.FreezePreset(frozenReviewPreset(legatoV1Resolved()))
	}
}

// loopPreset is the review preset the loop taskID hosts froze: legato-v1
// when it froze none or it hosts no loop.
func (s *ReviewPassService) loopPreset(ctx context.Context, taskID string) (ResolvedReviewPreset, error) {
	l, err := s.db.CurrentReviewLoop(ctx, taskID)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	return presetOfLoop(l)
}

// presetOfLoop is the review preset a loop froze (legato-v1 for nil or
// NULL). Phase 0 has no other preset: a loop frozen with another is
// ErrUnknownReviewPreset.
func presetOfLoop(l *store.ReviewLoop) (ResolvedReviewPreset, error) {
	if l == nil {
		return legatoV1Resolved(), nil
	}
	frozen, ok := l.FrozenPreset()
	if !ok || frozen.Name == ReviewPresetLegatoV1 {
		return legatoV1Resolved(), nil
	}
	return ResolvedReviewPreset{}, fmt.Errorf("%w %q on review loop %s", ErrUnknownReviewPreset, frozen.Name, l.ID)
}

// reviewPassPresetDigest is the digest of the review preset a pass ran
// under: legato-v1's for a pass from before review presets.
func reviewPassPresetDigest(p store.ReviewLoopPass) string {
	if p.PresetDigest != nil {
		return *p.PresetDigest
	}
	return legatoV1Resolved().Digest()
}
