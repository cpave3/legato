package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// What each review pass was given, as the run page, the Shipping page and
// GET /api/review-loops/{loop}/passes/{n} show it (LEG-1076): the loop's
// review preset, each pass's digest with what changed since its baseline
// pass, and a pass's manifest and prompt as recorded (LEG-1075).

// ErrReviewPassNotFound is a loop, or a pass of it, that is not there.
var ErrReviewPassNotFound = errors.New("no such review pass")

// ReviewPassGiven is one pass with what it was given: its manifest (nil on
// a pass from before manifests) and the prompt its reviewer got (nil until
// it is written, and on a pass from before).
type ReviewPassGiven struct {
	LoopID string `json:"loop_id"`
	Pass   int    `json:"pass"`
	State  string `json:"state"`
	// Preset is the review preset the loop froze; Digest the one the pass
	// ran under.
	Preset       string          `json:"preset"`
	Digest       string          `json:"digest,omitempty"`
	BaselinePass int             `json:"baseline_pass"`
	Manifest     json.RawMessage `json:"manifest"`
	Prompt       *string         `json:"prompt"`
}

// loopPreset is the review preset a loop froze, by name and digest: a loop
// from before review presets reads as legato-v1 with no digest, since it
// froze none and may never have run under today's (a digest is never
// invented, as its passes show none).
func loopPreset(rec *store.ReviewLoop) (string, string) {
	if p, ok := rec.FrozenPreset(); ok {
		return p.Name, p.Digest
	}
	return ReviewPresetLegatoV1, ""
}

// passDigest is the digest a pass ran under as recorded, with its manifest
// when it has one that reads; "" when neither says.
func passDigest(p store.ReviewLoopPass) (string, *ReviewPassManifest) {
	if p.Manifest != nil {
		var m ReviewPassManifest
		// codeeval-ignore lost-errors/fallback: a manifest that does not decode falls back to the digest recorded on the pass row
		if json.Unmarshal([]byte(*p.Manifest), &m) == nil && m.Digest != "" {
			return m.Digest, &m
		}
	}
	if p.PresetDigest != nil {
		return *p.PresetDigest, nil
	}
	return "", nil
}

// givenPasses adds to each shown pass its digest, whether it has a
// manifest, and how its preset differs from its baseline pass's: the
// manifest's account, else, for a pass from before manifests, the digest it
// had alone.
func givenPasses(rows []ShippingPass, passes []store.ReviewLoopPass) {
	digests, by := map[int]string{}, map[int]store.ReviewLoopPass{}
	for _, p := range passes {
		digests[p.Pass], _ = passDigest(p)
		by[p.Pass] = p
	}
	for i := range rows {
		p := by[rows[i].Pass]
		digest, m := passDigest(p)
		rows[i].Digest, rows[i].Given = digest, p.Manifest != nil
		if m != nil {
			rows[i].PresetChanged = m.PresetChanged
			if m.SizeTier != nil {
				rows[i].SizeTier = m.SizeTier.Tier
			}
			continue
		}
		if p.BaselinePass == nil || *p.BaselinePass == 0 || digest == "" {
			continue
		}
		if from := digests[*p.BaselinePass]; from != "" && from != digest {
			rows[i].PresetChanged = &ReviewManifestPresetChange{From: from}
		}
	}
}

// PassGiven is a loop's pass with its manifest and prompt;
// ErrReviewPassNotFound when the loop or the pass is not there.
func (l *ReviewLoopLookup) PassGiven(ctx context.Context, loopID string, pass int) (*ReviewPassGiven, error) {
	rec, err := l.db.GetReviewLoop(ctx, loopID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: loop %s", ErrReviewPassNotFound, loopID)
	}
	if err != nil {
		return nil, err
	}
	p, err := l.db.GetReviewLoopPass(ctx, loopID, pass)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: loop %s has no pass %d", ErrReviewPassNotFound, loopID, pass)
	}
	if err != nil {
		return nil, err
	}
	out := &ReviewPassGiven{LoopID: loopID, Pass: p.Pass, State: p.State, Prompt: p.Prompt}
	out.Preset, _ = loopPreset(rec)
	out.Digest, _ = passDigest(*p)
	if p.BaselinePass != nil {
		out.BaselinePass = *p.BaselinePass
	}
	if p.Manifest != nil {
		out.Manifest = json.RawMessage(*p.Manifest)
	}
	return out, nil
}
