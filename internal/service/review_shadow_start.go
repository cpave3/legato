package service

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow passes (LEG-1091, decided in LEG-1059 and LEG-1062): a loop's
// preset never changes while it is open, so other presets are compared as
// shadow reviews riding the real loop. This file is the engine's side: the
// one hook startPass calls once a real pass is written (shadowPass), and
// the start of a shadow pass under a variant's preset and reviewer, at the
// real pass's pins and baseline (decideShadowStart). ReviewShadows
// (review_shadows.go) decides which shadow passes start.

// ReviewPassShadows is told of each real pass that started, after its
// heads are pinned and its record and manifest written
// (ReviewPassOptions.Shadows; ReviewShadows is one). It must not make the
// real pass wait, and nothing it does reaches the real loop.
type ReviewPassShadows interface {
	PassStarted(ctx context.Context, start ReviewShadowStart)
}

// ReviewLoopShadowsClosed is a ReviewPassShadows told when a real loop
// closes (ReviewShadows is one): its shadow reviews are scored once their
// shadow passes settle (LEG-1093). It must not make the close wait.
type ReviewLoopShadowsClosed interface {
	LoopClosed(ctx context.Context, loopID string)
}

// ReviewShadowStart is a real pass that started, as its shadow passes
// start from it.
type ReviewShadowStart struct {
	// LoopID is the real loop's record; TaskID the task that hosts it, and
	// Repo its repository.
	LoopID, TaskID, Repo string
	// Card is the task whose slots the loop's reviewers run in
	// (reviewerTask), and Dir the real pass's checkout, at its pins.
	Card, Dir string
	// Pass is the real pass's number, and Baseline the pass it reviews the
	// changes since (0 for a full review).
	Pass, Baseline int
	// Pins are the real pass's pinned pull requests.
	Pins []store.HandoffReviewPR

	decide func(ctx context.Context, ask ReviewShadowAsk) (ReviewShadowPlan, error)
	// changed reads the lines git diff -U0 gives from one commit to
	// another in the real pass's checkout (ReviewCheckout.Changed): what a
	// push changed, for the shadow reviews' outcomes (LEG-1093).
	changed func(ctx context.Context, from, to string) (map[string][][2]int, error)
}

// ReviewShadowAsk is a shadow pass to decide: a variant's preset and
// reviewer, reviewing since Baseline.
type ReviewShadowAsk struct {
	// Preset names the variant's review preset; "" is the real loop's.
	Preset string
	// Reviewer is the variant's reviewer over the loop's; nil is the real
	// pass's.
	Reviewer *ReviewPassOverride
	// Baseline is the pass it reviews since: the real pass's, or 0 for a
	// full review.
	Baseline int
	// Eval and Variant name the eval and its variant, whose parts run in
	// their part slots (ReviewShadowPartSlot) when its preset partitions
	// (LEG-1100).
	Eval, Variant string
	// baselineParts are the parts of the variant's shadow pass of
	// Baseline, which its parts of the same group key carry over.
	baselineParts []baselinePart
}

// ReviewShadowPlan is what a shadow pass's start decided.
type ReviewShadowPlan struct {
	Preset   ResolvedReviewPreset
	Settings ReviewPassSettings
	// SettingsJSON is Settings as a pass records them.
	SettingsJSON string
	Manifest     ReviewPassManifest
	// ManifestJSON is Manifest, its prompt's measure included, as a pass
	// records it.
	ManifestJSON string
	// Prompt is the reviewer's, or, for a shadow pass of several parts,
	// the record of every part's (joinPartPrompts).
	Prompt string
	// Parts are its review parts when its preset's Partition gave several
	// groups (LEG-1100); none for one.
	Parts []ReviewShadowPlanPart
}

// ReviewShadowPlanPart is one review part of a shadow pass: its slot,
// group and prompt, and the part of the baseline shadow pass it carries
// over (Resumes, 0 for none) with that part's reviewer.
type ReviewShadowPlanPart struct {
	Part            int
	Slot            string
	Group           ReviewGroup
	Prompt          string
	Resumes         int
	ResumeExecution string
}

// Decide decides a shadow pass of the real pass. It writes nothing.
func (st ReviewShadowStart) Decide(ctx context.Context, ask ReviewShadowAsk) (ReviewShadowPlan, error) {
	if st.decide == nil {
		return ReviewShadowPlan{}, fmt.Errorf("pass %d of loop %s cannot be shadowed", st.Pass, st.LoopID)
	}
	return st.decide(ctx, ask)
}

// shadowPass tells ReviewPassOptions.Shadows that a real pass started.
func (s *ReviewPassService) shadowPass(ctx context.Context, l ReviewLoop, loop store.HandoffReview, st passStart, skip passSkip) {
	if s.opts.Shadows == nil {
		return
	}
	s.opts.Shadows.PassStarted(ctx, ReviewShadowStart{LoopID: loop.LoopID, TaskID: l.TaskID, Repo: l.Repo, Pass: st.Pass,
		Card: s.reviewerTask(ctx, l.TaskID), Dir: st.Record.Checkout,
		Baseline: st.Plan.Baseline.Pass, Pins: st.Layers,
		decide: func(ctx context.Context, ask ReviewShadowAsk) (ReviewShadowPlan, error) {
			return s.decideShadowStart(ctx, l, loop, st, skip, ask)
		},
		changed: func(ctx context.Context, from, to string) (map[string][][2]int, error) {
			return s.opts.Checkout.Changed(ctx, st.Record.Checkout, from, to)
		}})
}

// decideShadowStart decides a shadow pass of the real pass real decided:
// its pins and layers, under the variant's preset and reviewer, reviewing
// since the real pass's baseline or, when ask says so, in full. Its stages
// after Baseline are decided as a real pass's are (decideStages), and its
// prompt is written as a real pass's (startBrief). It writes nothing.
func (s *ReviewPassService) decideShadowStart(ctx context.Context, l ReviewLoop, loop store.HandoffReview, real passStart, skip passSkip,
	ask ReviewShadowAsk) (ReviewShadowPlan, error) {
	st := real
	var err error
	if st.Preset, err = s.shadowPreset(ctx, real.Preset, ask.Preset); err != nil {
		return ReviewShadowPlan{}, err
	}
	if st.Settings, err = s.shadowSettings(ctx, l, loop, real.Settings, ask.Reviewer); err != nil {
		return ReviewShadowPlan{}, err
	}
	if st.Record.ReviewerSettings, err = encodePassSettings(st.Settings); err != nil {
		return ReviewShadowPlan{}, err
	}
	st.Input = s.stageInput(l, st.Pass, st.Layers, st.Settings, real.Record.Checkout)
	baseline := ReviewBaseline{Pass: ask.Baseline}
	if ask.Baseline == real.Plan.Baseline.Pass {
		baseline = real.Plan.Baseline
	}
	// The shadow pass starts because its real pass started: its own Skip
	// stage does not run.
	shadowSkip := passSkip{Decision: skip.Decision}
	if st, err = s.decideStages(ctx, l, st, shadowSkip, baseline); err != nil {
		return ReviewShadowPlan{}, err
	}
	// Its parts carry over its own baseline shadow pass's, never the real
	// pass's, and run in the variant's part slots (LEG-1100).
	st.Carry = shadowCarry(st.Plan.Groups, ask)
	prompts, err := s.decidePrompts(ctx, l, st, skip.Decision.Rebases)
	if err != nil {
		return ReviewShadowPlan{}, err
	}
	st.Manifest = withPrompts(st.Manifest, st, prompts)
	manifest, err := encodeManifest(st.Manifest)
	if err != nil {
		return ReviewShadowPlan{}, err
	}
	return ReviewShadowPlan{Preset: st.Preset, Settings: st.Settings, SettingsJSON: st.Record.ReviewerSettings,
		Manifest: st.Manifest, ManifestJSON: *manifest, Prompt: prompts.Brief.Text, Parts: shadowPlanParts(st, prompts)}, nil
}

// shadowCarry is how each part of a shadow pass of several starts, as
// carryParts decides a real pass's: against the variant's baseline shadow
// pass's parts, in the variant's part slots. None for one part.
func shadowCarry(groups []ReviewGroup, ask ReviewShadowAsk) []partCarry {
	if len(groups) <= 1 {
		return nil
	}
	return carryParts(groups, ask.baselineParts, func(n int) string { return ReviewShadowPartSlot(ask.Eval, ask.Variant, n) })
}

// shadowPlanParts are a shadow pass's parts as decided; none for one part.
func shadowPlanParts(st passStart, prompts passPrompts) []ReviewShadowPlanPart {
	var out []ReviewShadowPlanPart
	for i, brief := range prompts.Parts {
		out = append(out, ReviewShadowPlanPart{Part: i + 1, Slot: st.Carry[i].Slot, Group: st.Plan.Groups[i], Prompt: brief.Text,
			Resumes: st.Carry[i].From, ResumeExecution: st.Carry[i].Execution})
	}
	return out
}

// shadowPreset is the review preset a shadow pass runs: the one name
// resolves to, as a loop opening with it would freeze it, run from this
// engine's modules; "" is the real loop's.
func (s *ReviewPassService) shadowPreset(ctx context.Context, real ResolvedReviewPreset, name string) (ResolvedReviewPreset, error) {
	if name == "" {
		return real, nil
	}
	p, err := s.openPreset(ctx, name)
	if err != nil || s.opts.ReviewModules == nil {
		return p, err
	}
	return p.runFrom(s.opts.ReviewModules)
}

// shadowSettings are a shadow pass's reviewer: the variant's over the
// loop's settings, resolved as a new pass's are; nil is the real pass's.
func (s *ReviewPassService) shadowSettings(ctx context.Context, l ReviewLoop, loop store.HandoffReview, real ReviewPassSettings,
	reviewer *ReviewPassOverride) (ReviewPassSettings, error) {
	if reviewer == nil {
		return real, nil
	}
	settings := loopSettings(&loop, s.config().Defaults)
	o := *reviewer
	settings.ReviewerOverride = &o
	return s.resolveReviewerSettings(ctx, settings, l.Repo)
}
