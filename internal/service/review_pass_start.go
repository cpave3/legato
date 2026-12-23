package service

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// passStart is what a pass's start decides before anything is written:
// the reviewer's settings, the layers it pins, and what the review stages
// a pass starts with decided (Baseline, Widening, File annotators,
// Partition), with the pass's record and manifest as they would be
// written. startPass and the scope preview (LEG-1078) both come here, so
// the preview of a loop's next pass is what that pass gets.
type passStart struct {
	Pass     int
	Settings ReviewPassSettings
	Preset   ResolvedReviewPreset
	Layers   []store.HandoffReviewPR
	Input    ReviewStageInput
	Plan     reviewPassPlan
	// Carry is how each part of a pass of several starts: its slot, and
	// the baseline pass's part it resumes (LEG-1099); none for one part.
	Carry    []partCarry
	Manifest ReviewPassManifest
	// ReadFirst is a Baseline that compares fingerprints (LEG-1097): the
	// pinned layers' per-file fingerprints are then read before it, in
	// Fingerprints, and Fingerprinted when the checkout could read them
	// (only then are they stored). Otherwise startPass records them once
	// the pass is written.
	ReadFirst     bool
	Fingerprints  []store.ReviewPassFingerprint
	Fingerprinted bool
	// Record is the pass's row, not written: its baseline, configuration
	// fingerprint and manifest set.
	Record store.HandoffReviewPass
	// Requirements are the task's requirements read at the start
	// (LEG-1119), recorded in the manifest and given to the brief; nil for
	// a loop with no task.
	Requirements *ReviewRequirements
}

// passStartError is a start the loop cannot make: startPass makes the
// loop stuck with its reason.
type passStartError struct{ reason string }

func (e *passStartError) Error() string { return e.reason }

func startRefusal(prefix string, err error) error {
	return &passStartError{reason: prefix + err.Error()}
}

// decidePassStart decides a pass's start on the loop's checkout dir at the
// pull requests' heads, under preset (nil: the loop's frozen preset). pin,
// when set, pins each pull request's head in the checkout before the
// stages run, as a real start does; the preview pins nothing. It writes
// nothing to the store.
func (s *ReviewPassService) decidePassStart(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR, skip passSkip,
	preset *ResolvedReviewPreset, pin func(pr ReviewGitHubPR, ref string) error) (passStart, error) {
	st := passStart{Pass: loop.Pass + 1}
	var err error
	if st.Settings, err = s.newPassSettings(ctx, loop, st.Pass, l.Repo); err != nil {
		return passStart{}, startRefusal("Legato could not choose the reviewer: ", err)
	}
	head, _, err := s.opts.Checkout.State(ctx, dir)
	if err != nil {
		return passStart{}, startRefusal("Legato could not read the author's checkout: ", err)
	}
	st.Record = store.HandoffReviewPass{TaskID: l.TaskID, Pass: st.Pass, State: ReviewPassReviewing, Checkout: dir, HeadSHA: head, StartedAt: s.now()}
	if st.Record.ReviewerSettings, err = encodePassSettings(st.Settings); err != nil {
		return passStart{}, err
	}
	for _, pr := range prs {
		if pin != nil {
			if err := pin(pr, pinRef(l.TaskID, st.Pass, pr.Number)); err != nil {
				return passStart{}, startRefusal("Legato could not pin the head of #"+fmt.Sprint(pr.Number)+": ", err)
			}
		}
		st.Layers = append(st.Layers, store.HandoffReviewPR{TaskID: l.TaskID, Pass: st.Pass, Repo: l.Repo, Number: pr.Number, Branch: pr.Branch,
			Base: pr.Base, Title: pr.Title, Body: pr.Body, URL: pr.URL, HeadSHA: pr.HeadSHA, BaseSHA: s.pinBase(ctx, l, dir, pr),
			Author: pr.Author, LocalBranch: pr.LocalBranch, HeadRepo: pr.HeadRepo})
	}
	// The review stages a pass starts with, through the loop's frozen
	// preset: Baseline, decided once and recorded with the pass, then
	// Widening, File annotators and Partition. legato-v1 widens and
	// annotates nothing, and its one group is the whole pass.
	if preset != nil {
		st.Preset = *preset
	} else if st.Preset, err = s.passPreset(ctx, l.TaskID); err != nil {
		return passStart{}, startRefusal("Legato could not start the review pass: ", err)
	}
	st.Input = s.stageInput(l, st.Pass, st.Layers, st.Settings, dir)
	// Fingerprints are read now only for a Baseline that compares them;
	// otherwise startPass records them once the pass is written, so a
	// refused start reads none.
	if st.ReadFirst = baselineReadsFingerprints(st.Preset); st.ReadFirst {
		st.Fingerprints, st.Fingerprinted = s.pinFingerprints(ctx, l, dir, st.Pass, st.Layers)
	}
	// The requirements are read from their source now, before each pass:
	// a real start saves a changed ticket to the card, the preview (which
	// pins nothing) only reads it.
	st.Requirements = s.passRequirements(ctx, l, st.Pass, pin != nil)
	baseline, err := s.decideBaseline(ctx, st.Preset, st.Input, st.Fingerprints)
	if err != nil {
		return passStart{}, startRefusal("Legato could not start the review pass: ", err)
	}
	return s.decideStages(ctx, l, st, skip, baseline)
}

// decideStages decides the stages a pass starts with after its Baseline,
// reviewing since baseline: the configuration fingerprint, Widening, File
// annotators and Partition, then the manifest, each set on st's record. A
// real pass's Baseline is its preset's; a shadow pass's is its real pass's
// (decideShadowStart, LEG-1091).
func (s *ReviewPassService) decideStages(ctx context.Context, l ReviewLoop, st passStart, skip passSkip, baseline ReviewBaseline) (passStart, error) {
	var err error
	st.Record.BaselinePass = &baseline.Pass
	fingerprint := s.configFingerprint(ctx, st.Preset, st.Settings)
	if st.Record.ConfigFingerprint, err = encodeConfigFingerprint(fingerprint); err != nil {
		return passStart{}, err
	}
	widen, err := s.wideningInput(ctx, st.Input, baseline, fingerprint)
	if err != nil {
		return passStart{}, startRefusal("Legato could not start the review pass: ", err)
	}
	if st.Plan, err = planReviewPass(ctx, st.Preset, widen); err != nil {
		return passStart{}, startRefusal("Legato could not start the review pass: ", err)
	}
	if st.Carry, err = s.decideCarry(ctx, l.TaskID, baseline.Pass, st.Plan.Groups); err != nil {
		return passStart{}, startRefusal("Legato could not read the baseline pass's review parts: ", err)
	}
	st.Manifest = s.startManifest(ctx, st.Preset, l.TaskID, skip, st.Plan)
	st.Manifest.Requirements = st.Requirements
	if st.Record.Manifest, err = encodeManifest(st.Manifest); err != nil {
		return passStart{}, err
	}
	return st, nil
}

// startBrief is the reviewer's prompt for a pass decidePassStart decided:
// its Prompt sections under the start's preset, reviewing since the
// baseline the start's record holds (reviewedSince), as a re-brief reads it
// back.
func (s *ReviewPassService) startBrief(ctx context.Context, l ReviewLoop, st passStart, rebases map[int]RebaseComparison) (reviewBrief, error) {
	since, widening := reviewedSince(st.Record, nil)
	in, err := s.promptInputSince(ctx, l, st.Pass, st.Layers, st.Settings, rebases, since, widening)
	if err != nil {
		return reviewBrief{}, err
	}
	if len(st.Plan.Groups) == 1 {
		in.Group = st.Plan.Groups[0]
	}
	in.Files = st.Plan.Files
	in.Requirements = st.Requirements
	return joinReviewPromptSections(ctx, st.Preset, in)
}
