package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow reviews with parts (LEG-1100, spec LEG-1055 phase 4): a shadow
// variant whose preset's Partition gives several groups reviews in parts,
// as a real pass does (review_pass_parts.go), with the real pass's code:
// its groups, prompts (decidePrompts), carry-over by group key
// (carryParts) and merge (mergeReviewParts). Each part has its own shadow
// reviewer in slot review-shadow-<variant>-<hash>-<n>, marked shadow, recorded in
// review_shadow_pass_parts. Every part counts toward the eval's budget: one
// evals.max_concurrent place, one trial and its reviewer's tokens each.
// The parts start all or none: a shadow pass whose parts cannot all start
// is skipped whole, with the reason. Once every part has submitted, their
// merged submission is captured as one shadow pass's is. A part whose
// reviewer exits fails the whole shadow pass (Watch), as a shadow pass of
// one reviewer does; it is not run again alone.

// baselineParts are the parts of the variant's shadow pass of baseline,
// with their groups and reviewers; none for a full review or a shadow pass
// there of one part.
func (r *ReviewShadows) baselineParts(ctx context.Context, trial store.EvalTrial, baseline int) ([]baselinePart, error) {
	if baseline == 0 {
		return nil, nil
	}
	prev, err := r.db.ReviewShadowPassOf(ctx, trial.ID, baseline)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parts, groups, err := shadowPassParts(ctx, r.db, prev.ID)
	if err != nil {
		return nil, err
	}
	out := make([]baselinePart, len(parts))
	for i, p := range parts {
		out[i] = baselinePart{Part: p.Part, Slot: p.Slot, Group: groups[i], Execution: p.ExecutionID}
	}
	return out, nil
}

// shadowPassParts are a shadow pass's parts with their groups.
func shadowPassParts(ctx context.Context, db *store.Store, id string) ([]store.ReviewShadowPassPart, []ReviewGroup, error) {
	parts, err := db.ReviewShadowPassParts(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	groups := make([]ReviewGroup, len(parts))
	for i, p := range parts {
		if err := json.Unmarshal([]byte(p.Group), &groups[i]); err != nil {
			return nil, nil, fmt.Errorf("shadow pass %s part %d's group: %w", id, p.Part, err)
		}
	}
	return parts, groups, nil
}

// admitParts admits a shadow pass of several parts: every part needs an
// evals.max_concurrent place and room in the eval's budget, or the whole
// shadow pass is skipped with the reason. Admitted, its parts are written,
// so each holds its place. A shadow pass of one part was admitted already.
func (r *ReviewShadows) admitParts(ctx context.Context, candidate EvalTrialCandidate, row store.ReviewShadowPass, plan ReviewShadowPlan) (bool, error) {
	if len(plan.Parts) == 0 {
		return true, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if reason := r.partsSkip(ctx, candidate, len(plan.Parts)); reason != "" {
		return false, r.db.SetReviewShadowPassState(ctx, row.ID, store.ReviewShadowSkipped, reason)
	}
	parts := make([]store.ReviewShadowPassPart, len(plan.Parts))
	for i, p := range plan.Parts {
		group, err := json.Marshal(p.Group)
		if err != nil {
			return false, errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
		}
		parts[i] = store.ReviewShadowPassPart{Part: p.Part, Slot: p.Slot, Group: string(group), State: ReviewPassReviewing, Prompt: p.Prompt}
	}
	if err := r.db.SetReviewShadowPassParts(ctx, row.ID, parts); err != nil {
		return false, errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	return true, nil
}

// partsSkip is the reason n parts may not all start, "" when they may: the
// places evals.max_concurrent leaves (the shadow pass's own row holds one
// already), then the pre-start checks asked for n trials, one held.
func (r *ReviewShadows) partsSkip(ctx context.Context, candidate EvalTrialCandidate, n int) string {
	active, err := r.db.ActiveEvalTrials(ctx)
	if err != nil {
		return EvalSkipCheckFailed + ": " + err.Error()
	}
	if free := r.maxConcurrent(ctx) - active + 1; n > free {
		return fmt.Sprintf("%s: %d parts need %d places, %d free", EvalSkipMaxConcurrent, n, n, max(free, 0))
	}
	candidate.Parts, candidate.Held = n, 1
	return runTrialChecks(ctx, r.opts.PreStart, candidate)
}

// startParts starts each part's shadow reviewer, then makes the shadow
// pass reviewing. A part that cannot start fails the shadow pass, and the
// parts started before it are stopped.
func (r *ReviewShadows) startParts(ctx context.Context, trial store.EvalTrial, row store.ReviewShadowPass, plan ReviewShadowPlan, start ReviewShadowStart) error {
	parts, err := r.db.ReviewShadowPassParts(ctx, row.ID)
	if err == nil && len(parts) != len(plan.Parts) {
		err = fmt.Errorf("shadow pass %s has %d parts recorded, not %d", row.ID, len(parts), len(plan.Parts))
	}
	if err != nil {
		return errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	for i, p := range plan.Parts {
		run := ShadowPassRun{Pass: row, Trial: trial, TaskID: start.TaskID, Repo: start.Repo, Card: start.Card, Dir: start.Dir,
			Pins: groupLayers(start.Pins, p.Group), Settings: plan.Settings, Prompt: p.Prompt, Part: p.Part, Slot: p.Slot,
			Fresh: p.Resumes == 0, ResumeExecution: p.ResumeExecution}
		if parts[i].ExecutionID, err = r.opts.Reviewer.StartShadowPass(ctx, run); err == nil {
			err = r.db.UpdateReviewShadowPassPart(ctx, row.ID, parts[i])
		}
		if err != nil {
			r.stopParts(ctx, start.Card, parts[:i+1])
			return r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedStart, fmt.Errorf("part %d: %w", p.Part, err))
		}
	}
	if err := r.db.StartReviewShadowPass(ctx, row.ID, ""); err != nil {
		return errors.Join(err, r.fail(ctx, row, store.ReviewShadowFailed, ReviewShadowFailedRecord, err))
	}
	return nil
}

// stopParts stops the reviewers of parts already started, when the
// shadow reviewer can stop one.
func (r *ReviewShadows) stopParts(ctx context.Context, card string, parts []store.ReviewShadowPassPart) {
	stopper, ok := r.opts.Reviewer.(shadowReviewerStopper)
	if !ok {
		return
	}
	for _, p := range parts {
		// A reviewer left running is stopped before its slot's next shadow
		// pass starts (StartShadowPass), so a failed stop is only logged.
		if err := stopper.StopShadowReviewer(ctx, card, p.Slot); err != nil {
			log.Printf("evals: %s: stopping shadow reviewer %s: %v", card, p.Slot, err)
		}
	}
}

// submitShadowPart takes one part's submission for a shadow pass of
// several parts: checked by the shadow preset's Submission rules against
// its own pull requests and the earlier findings it rules, as a real
// part's is (submitPart). The last part's merges every part's, which is
// captured as one shadow reviewer's submission is. A part of a shadow pass
// that already ended is refused and its reviewer stopped.
func (s *ReviewPassService) submitShadowPart(ctx context.Context, executionID string, row store.ReviewShadowPass, sub ReviewSubmission) (ReviewSubmitResult, error) {
	s.shadowMu.Lock()
	defer s.shadowMu.Unlock()
	row, err := s.db.GetReviewShadowPass(ctx, row.ID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	parts, groups, err := shadowPassParts(ctx, s.db, row.ID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	i := slices.IndexFunc(parts, func(p store.ReviewShadowPassPart) bool { return p.ExecutionID == executionID })
	if i < 0 {
		return ReviewSubmitResult{}, fmt.Errorf("%w: this shadow agent reviews no part of shadow pass %d", ErrNotTheReviewer, row.Pass)
	}
	sp, err := s.shadowSubmission(ctx, row)
	sp.parts = parts
	if row.State != store.ReviewShadowReviewing || parts[i].State != ReviewPassReviewing {
		s.stopShadowReviewer(shadowSubmit{row: row, card: sp.card, parts: parts[i : i+1]})
		return ReviewSubmitResult{}, fmt.Errorf("part %d of shadow pass %d already has its result", i+1, row.Pass)
	}
	if err != nil {
		return s.endShadow(ctx, sp, ReviewShadowFailedSubmit+": "+err.Error(), "Legato could not take this review: "+err.Error()+". You are done.")
	}
	if reason := strings.TrimSpace(sub.Unable); reason != "" {
		return s.endShadow(ctx, sp, fmt.Sprintf("%s: part %d: %s", ReviewShadowFailedUnable, i+1, reason),
			"Legato recorded that you could not review. You are done.")
	}
	return s.takeShadowPart(ctx, sp, groups, i, sub)
}

// takeShadowPart checks part i's submission and keeps it; once every part
// has one, the merged submission is captured. The last part's row is saved
// only once the capture is, so a capture that fails leaves the part
// reviewing and its reviewer free to submit again.
func (s *ReviewPassService) takeShadowPart(ctx context.Context, sp shadowSubmit, groups []ReviewGroup, i int, sub ReviewSubmission) (ReviewSubmitResult, error) {
	problems, _, err := s.validateWith(ctx, sp.preset, sp.l, &sp.record, groupLayers(sp.prs, groups[i]), partFindings(sp.earlier, groups, i), sub)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if len(problems) > 0 {
		return ReviewSubmitResult{}, &ReviewSubmissionError{Problems: problems}
	}
	raw, err := json.Marshal(sub)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	part := sp.parts[i]
	part.State, part.Submission = ReviewPassSubmitted, string(raw)
	sp.parts[i] = part
	subs, done, err := partSubmissions(shadowPartRows(sp.parts))
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if done {
		result, err := s.captureShadow(ctx, sp, mergeReviewParts(groups, subs))
		if err == nil {
			err = s.db.UpdateReviewShadowPassPart(ctx, sp.row.ID, part)
		}
		return result, err
	}
	if err := s.db.UpdateReviewShadowPassPart(ctx, sp.row.ID, part); err != nil {
		return ReviewSubmitResult{}, err
	}
	s.stopShadowReviewer(shadowSubmit{row: sp.row, card: sp.card, parts: []store.ReviewShadowPassPart{part}})
	return ReviewSubmitResult{Message: "Accepted: your part of the review is in. Legato records the review once every part has submitted. You are done; end your turn."}, nil
}

// shadowPartRows are a shadow pass's parts as a real pass's, for
// partSubmissions.
func shadowPartRows(parts []store.ReviewShadowPassPart) []store.ReviewPassPart {
	out := make([]store.ReviewPassPart, len(parts))
	for i, p := range parts {
		out[i] = store.ReviewPassPart{Part: p.Part, Slot: p.Slot, Group: p.Group, State: p.State, ExecutionID: p.ExecutionID, Submission: p.Submission}
	}
	return out
}

// shadowReviewerSlots are the slots of a shadow pass's reviewers: each
// part's, or its variant's for a shadow pass of one part.
func shadowReviewerSlots(sp shadowSubmit) []string {
	if len(sp.parts) == 0 {
		return []string{ReviewShadowSlot(sp.trial.EvalName, sp.row.VariantName)}
	}
	slots := make([]string, len(sp.parts))
	for i, p := range sp.parts {
		slots[i] = p.Slot
	}
	return slots
}
