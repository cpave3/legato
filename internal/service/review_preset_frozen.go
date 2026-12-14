package service

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// A review loop freezes the review preset it runs when it opens: legato-v1
// (LEG-1066), or the preset its open step names, else review_passes.preset
// (LEG-1074). It keeps the preset's canonical form and runs from it, so
// nothing done to the preset afterwards (edited, deleted) changes an open
// loop. A loop or pass from before review presets (its columns NULL) reads
// as legato-v1 with its current digest.

// ErrUnknownReviewPreset is a loop frozen with a review preset this Legato
// cannot run: a module it lacks, or a frozen form it cannot read.
var ErrUnknownReviewPreset = errors.New("unknown review preset")

// frozenPresetError is a loop's frozen review preset this Legato cannot
// run, with why.
type frozenPresetError struct{ name, loop, why string }

func (e *frozenPresetError) Error() string {
	return fmt.Sprintf("review preset %q, frozen on review loop %s, cannot run on this Legato: %s", e.name, e.loop, e.why)
}

func (e *frozenPresetError) Is(target error) bool { return target == ErrUnknownReviewPreset }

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

// reviewModules are the review modules this engine runs presets from.
func (s *ReviewPassService) reviewModules() *ReviewModuleRegistry {
	if s.opts.ReviewModules != nil {
		return s.opts.ReviewModules
	}
	return BuiltinReviewModules()
}

// openPreset is the review preset a loop opening with name freezes; ""
// is review_passes.preset. A preset that is not there or cannot be used
// is refused with its reason (unknown_preset, invalid_preset).
func (s *ReviewPassService) openPreset(ctx context.Context, name string) (ResolvedReviewPreset, error) {
	resolve := s.opts.Presets
	if resolve == nil {
		resolve = builtinPresets(s.reviewModules())
	}
	p, err := resolve(ctx, name)
	if err != nil && name == "" {
		err = fmt.Errorf("review_passes.preset: %w", err)
	}
	switch {
	case errors.Is(err, ErrReviewPresetNotFound):
		return p, reviewRefused(ReviewRefusalUnknownPreset, "%v", err)
	case errors.Is(err, ErrReviewPresetInvalid):
		return p, reviewRefused(ReviewRefusalInvalidPreset, "%v", err)
	}
	return p, err
}

// builtinPresets resolves the built-in presets only, against reg: an
// engine given no catalog (ReviewPassOptions.Presets).
func builtinPresets(reg *ReviewModuleRegistry) func(context.Context, string) (ResolvedReviewPreset, error) {
	return func(_ context.Context, name string) (ResolvedReviewPreset, error) {
		return ResolveReviewPresetIn(&config.Config{}, reg, name)
	}
}

// loopPreset is the review preset the loop taskID hosts froze: legato-v1
// when it froze none or it hosts no loop.
func (s *ReviewPassService) loopPreset(ctx context.Context, taskID string) (ResolvedReviewPreset, error) {
	l, err := s.db.CurrentReviewLoop(ctx, taskID)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	return presetOfLoop(l, s.reviewModules())
}

// presetOfLoop is the review preset a loop froze (legato-v1 for nil or
// NULL), read from its frozen form with its modules from reg: a module
// reg lacks at the version it froze is ErrUnknownReviewPreset.
func presetOfLoop(l *store.ReviewLoop, reg *ReviewModuleRegistry) (ResolvedReviewPreset, error) {
	if l == nil {
		return legatoV1Resolved(), nil
	}
	frozen, ok := l.FrozenPreset()
	if !ok || frozen.Name == ReviewPresetLegatoV1 {
		return legatoV1Resolved(), nil
	}
	p, err := thawReviewPreset(frozen, reg)
	if err != nil {
		return ResolvedReviewPreset{}, &frozenPresetError{name: frozen.Name, loop: l.ID, why: err.Error()}
	}
	return p, nil
}

// reviewPassPresetDigest is the digest of the review preset a pass ran
// under: legato-v1's for a pass from before review presets.
func reviewPassPresetDigest(p store.ReviewLoopPass) string {
	if p.PresetDigest != nil {
		return *p.PresetDigest
	}
	return legatoV1Resolved().Digest()
}
