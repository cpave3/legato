package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// A shadow reviewer's submission (LEG-1092): submit_review from an
// execution marked shadow goes to the shadow pass that execution reviews,
// chosen by the mark, never to the real pass. The shadow pass checks it
// with its own preset's Submission rules, runs its own preset's Finding
// post-processors, and the capture Publisher records the reviews it would
// have posted, one per pinned pull request, on the shadow pass. Nothing of
// the real loop is written: not its pass, its findings, its manifest, its
// verdict or GitHub.

// ReviewShadowFailedUnable: the shadow reviewer said it could not review.
const ReviewShadowFailedUnable = "unable"

// ReviewShadowFailedSubmit: the shadow pass's submission could not be
// checked or recorded.
const ReviewShadowFailedSubmit = "submit_failed"

// routeShadowSubmission sends a shadow agent's submission to its shadow
// pass. routed is false for an execution that is no shadow's; one whose
// mark cannot be read is refused, never taken for the real reviewer's.
func (s *ReviewPassService) routeShadowSubmission(ctx context.Context, executionID string, sub ReviewSubmission) (bool, ReviewSubmitResult, error) {
	if executionID == "" {
		return false, ReviewSubmitResult{}, nil
	}
	mark, err := s.db.ExecutionEvalMark(ctx, executionID)
	if err != nil {
		return true, ReviewSubmitResult{}, fmt.Errorf("%w: the execution's eval mark cannot be read: %v", ErrNotTheReviewer, err)
	}
	if mark != store.ExecutionEvalShadow {
		return false, ReviewSubmitResult{}, nil
	}
	result, err := s.submitShadow(ctx, executionID, sub)
	return true, result, err
}

// shadowSubmit is what a shadow pass's submission is checked and captured
// against: its row and trial, the real loop, and the real pass as the
// shadow pass sees it (its own baseline, settings and manifest).
type shadowSubmit struct {
	row      store.ReviewShadowPass
	trial    store.EvalTrial
	l        ReviewLoop
	card     string
	preset   ResolvedReviewPreset
	record   store.HandoffReviewPass
	prs      []store.HandoffReviewPR
	earlier  []store.HandoffReviewFinding
	settings ReviewPassSettings
	// parts are its review parts (LEG-1100); none for one reviewer.
	parts []store.ReviewShadowPassPart
}

// submitShadow takes a shadow reviewer's submission for its shadow pass.
func (s *ReviewPassService) submitShadow(ctx context.Context, executionID string, sub ReviewSubmission) (ReviewSubmitResult, error) {
	row, parted, err := s.shadowPassOfReviewer(ctx, executionID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if parted {
		return s.submitShadowPart(ctx, executionID, row, sub)
	}
	if row.State != store.ReviewShadowReviewing {
		return ReviewSubmitResult{}, fmt.Errorf("shadow pass %d already has its result", row.Pass)
	}
	sp, err := s.shadowSubmission(ctx, row)
	if err != nil {
		return s.endShadow(ctx, sp, ReviewShadowFailedSubmit+": "+err.Error(), "Legato could not take this review: "+err.Error()+". You are done.")
	}
	if reason := strings.TrimSpace(sub.Unable); reason != "" {
		if err := s.db.SetReviewShadowSubmission(ctx, row.ID, encodeShadow(sub)); err != nil {
			return ReviewSubmitResult{}, err
		}
		return s.endShadow(ctx, sp, ReviewShadowFailedUnable+": "+reason, "Legato recorded that you could not review. You are done.")
	}
	problems, _, err := s.validateWith(ctx, sp.preset, sp.l, &sp.record, sp.prs, sp.earlier, sub)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if len(problems) > 0 {
		return ReviewSubmitResult{}, &ReviewSubmissionError{Problems: problems}
	}
	return s.captureShadow(ctx, sp, sub)
}

// shadowPassOfReviewer is the shadow pass a shadow agent reviews, and
// whether it reviews in parts (LEG-1100).
func (s *ReviewPassService) shadowPassOfReviewer(ctx context.Context, executionID string) (store.ReviewShadowPass, bool, error) {
	row, err := s.db.ReviewShadowPassOfExecution(ctx, executionID)
	if errors.Is(err, store.ErrNotFound) {
		return row, false, fmt.Errorf("%w: this shadow agent reviews no shadow pass", ErrNotTheReviewer)
	}
	if err != nil {
		return row, false, err
	}
	parts, err := s.db.ReviewShadowPassParts(ctx, row.ID)
	return row, len(parts) > 0, err
}

// shadowSubmission gathers what a shadow pass's submission is checked
// against. The preset is the one its shadow review froze: one that now
// resolves to another digest is refused.
func (s *ReviewPassService) shadowSubmission(ctx context.Context, row store.ReviewShadowPass) (shadowSubmit, error) {
	sp := shadowSubmit{row: row}
	rec, err := s.db.GetReviewLoop(ctx, row.LoopID)
	if err != nil {
		return sp, err
	}
	sp.card = rec.ReviewerTask()
	if sp.trial, err = s.db.GetEvalTrial(ctx, row.TrialID); err != nil {
		return sp, err
	}
	if sp.l, err = s.loop(ctx, rec.HostTask); err != nil {
		return sp, err
	}
	if sp.preset, err = s.shadowPresetOf(ctx, rec.HostTask, sp.trial); err != nil {
		return sp, err
	}
	real, err := s.db.GetHandoffReviewPass(ctx, rec.HostTask, row.Pass)
	if err != nil {
		return sp, err
	}
	sp.record = shadowRecord(*real, row)
	if sp.settings, err = passSettings(sp.record, s.config().Defaults); err != nil {
		return sp, err
	}
	if sp.prs, err = s.db.ListHandoffReviewPRs(ctx, rec.HostTask, row.Pass); err != nil {
		return sp, err
	}
	if !briefListsEarlier(sp.record) {
		return sp, nil
	}
	sp.earlier, err = s.openBlocking(ctx, rec.HostTask, row.Pass)
	return sp, err
}

// briefListsEarlier says a shadow pass's brief listed the earlier blocking
// findings to rule on, as promptInput lists them: on a pass with a
// baseline, or one widened to review in full. A full review after a skip
// was shown none, so it rules on none.
func briefListsEarlier(record store.HandoffReviewPass) bool {
	if record.BaselinePass != nil && *record.BaselinePass > 0 {
		return true
	}
	_, manifest := passManifestDigest(record)
	return manifest != nil && manifest.Widening.Full
}

// shadowRecord is the real pass as its shadow pass sees it: the real
// pass's pins and checkout, with the shadow pass's own baseline, reviewer,
// settings and manifest.
func shadowRecord(real store.HandoffReviewPass, row store.ReviewShadowPass) store.HandoffReviewPass {
	baseline := row.BaselinePass
	real.BaselinePass, real.ExecutionID, real.ReviewerSettings, real.Manifest = &baseline, row.ExecutionID, row.ReviewerSettings, row.Manifest
	real.State, real.Verdict, real.Summary = ReviewPassReviewing, "", ""
	return real
}

// shadowPresetOf is the preset a shadow review runs: its variant's, as its
// first shadow pass froze it (EvalTrial.ReviewPresetDigest).
func (s *ReviewPassService) shadowPresetOf(ctx context.Context, host string, trial store.EvalTrial) (ResolvedReviewPreset, error) {
	bound, err := parseRunVariant(trial.VariantJSON)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	name := ""
	if bound != nil {
		name = bound.Variant.ReviewPreset
	}
	real, err := s.passPreset(ctx, host)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	p, err := s.shadowPreset(ctx, real, name)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	if digest := p.Digest(); trial.ReviewPresetDigest != "" && digest != trial.ReviewPresetDigest {
		return ResolvedReviewPreset{}, fmt.Errorf("%s: review preset %q is %s now, not %s", ReviewShadowSkipPresetChanged, p.Name, digest, trial.ReviewPresetDigest)
	}
	return p, nil
}

// captureShadow runs the shadow preset's Finding post-processors on a
// checked submission and has the capture Publisher record the review of
// each pinned pull request on the shadow pass.
func (s *ReviewPassService) captureShadow(ctx context.Context, sp shadowSubmit, sub ReviewSubmission) (ReviewSubmitResult, error) {
	in := s.stageInput(sp.l, sp.row.Pass, sp.prs, sp.settings, sp.record.Checkout)
	findings, lines, err := shadowPostProcess(ctx, sp, in, sub.Findings)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	sub.Findings = findings
	sink := &shadowReviewCapture{}
	for _, post := range shadowPosts(sp, sub, lines) {
		if _, err := (captureReviewPublisher{}).Publish(ctx, ReviewPublishInput{ReviewStageInput: in, Post: post, Capture: sink}); err != nil {
			return ReviewSubmitResult{}, err
		}
	}
	verdict := submissionVerdict(sub)
	review := encodeShadow(shadowCapturedReview{Verdict: verdict, Summary: strings.TrimSpace(sub.Summary), Findings: sub.Findings,
		Rulings: sub.Rulings, Reviews: sink.reviews})
	if err := s.db.SetReviewShadowSubmission(ctx, sp.row.ID, encodeShadow(sub)); err != nil {
		return ReviewSubmitResult{}, err
	}
	if err := s.db.CaptureReviewShadowReview(ctx, sp.row.ID, review); err != nil {
		return ReviewSubmitResult{}, err
	}
	s.stopShadowReviewer(sp)
	return ReviewSubmitResult{Verdict: verdict,
		Message: fmt.Sprintf("Accepted: the verdict is %s. Legato records the review now. You are done; end your turn.", verdict)}, nil
}

// endShadow ends a shadow pass without a review, for reason, and stops its
// reviewer.
func (s *ReviewPassService) endShadow(ctx context.Context, sp shadowSubmit, reason, message string) (ReviewSubmitResult, error) {
	if err := s.db.SetReviewShadowPassState(ctx, sp.row.ID, store.ReviewShadowFailed, reason); err != nil {
		return ReviewSubmitResult{}, err
	}
	s.stopShadowReviewer(sp)
	return ReviewSubmitResult{Message: message}, nil
}

// stopShadowReviewer stops a shadow pass's reviewer, or the reviewers of
// sp.parts (LEG-1100), once its pass, or their part, has its result, after the call that gave it returns, as the real reviewer is
// stopped once its review posts; its conversation stays saved for the
// next pass to resume.
func (s *ReviewPassService) stopShadowReviewer(sp shadowSubmit) {
	if s.opts.Agents == nil || sp.card == "" {
		return
	}
	card, slots, pass := sp.card, shadowReviewerSlots(sp), sp.row.Pass
	s.opts.Run(func() {
		for _, slot := range slots {
			// A reviewer left running is stopped before its slot's next
			// shadow pass starts (StartShadowPass), so a failed stop is
			// only logged.
			if err := s.opts.Agents.KillAgentInSlot(context.Background(), card, slot); err != nil {
				log.Printf("evals: %s: stopping shadow reviewer %s after pass %d: %v", card, slot, pass, err)
			}
		}
	})
}

// shadowPostProcess runs the shadow preset's Finding post-processors: the
// findings they give back, and their body lines by pull request. Nothing
// is written to the real pass's manifest.
func shadowPostProcess(ctx context.Context, sp shadowSubmit, in ReviewStageInput, findings []SubmittedFinding) ([]SubmittedFinding, map[int][]string, error) {
	modules, err := stageModules[ReviewFindingPostProcessor](sp.preset, ReviewFindingPostProcessorsStage)
	if err != nil || len(modules) == 0 {
		return findings, nil, err
	}
	_, manifest := passManifestDigest(sp.record)
	names := sp.preset.Modules(ReviewFindingPostProcessorsStage)
	options := make([]map[string]any, len(names))
	for i, m := range names {
		options[i] = m.Options
	}
	// A shadow pass's earlier findings are its own captured reviews, not the
	// real loop's, so repeat-nit is given none here and leaves nothing out.
	out, err := runReviewFindingPostProcessors(ctx, modules, options, ReviewFindingsInput{ReviewStageInput: in, Findings: findings, Manifest: manifest}, nil)
	if err != nil {
		return nil, nil, err
	}
	lines := map[int][]string{}
	for _, l := range out.BodyLines {
		lines[l.PR] = append(lines[l.PR], l.Text)
	}
	return out.Findings, lines, nil
}

// shadowPosts are the reviews a shadow pass would have posted, one per
// pinned pull request: its findings and rulings on that pull request, a
// comment when any blocks or stays open, else an approval.
func shadowPosts(sp shadowSubmit, sub ReviewSubmission, lines map[int][]string) []ReviewPost {
	posts := make([]ReviewPost, 0, len(sp.prs))
	for _, pr := range sp.prs {
		post := ReviewPost{Repo: pr.Repo, Number: pr.Number, CommitID: pr.HeadSHA, Event: ReviewApprove, Summary: strings.TrimSpace(sub.Summary),
			BodyLines: lines[pr.Number], Footer: reviewFooter(sp.settings, sp.row.Pass),
			Marker: passReviewMarker(sp.record, pr.Number) + "/shadow-" + sp.row.VariantName}
		for _, f := range sub.Findings {
			if f.PR == pr.Number {
				// As the real review posts it: the finding as the loop
				// would keep it (storedFinding), titled by severityTitle.
				stored := storedFinding(sp.l.TaskID, sp.row.Pass, f)
				post.Findings = append(post.Findings, ReviewPostFinding{Title: severityTitle(stored), Body: stored.Body, Place: f.Place})
				post.Event = shadowEvent(post.Event, f.Severity == SeverityBlocking)
			}
		}
		post.Rulings = shadowRulings(sp, sub.Rulings, pr.Number, &post)
		posts = append(posts, post)
	}
	return posts
}

// shadowRulings are the ruling lines of one pull request's review: each
// ruling on an earlier finding of it, as the real review says it.
func shadowRulings(sp shadowSubmit, rulings []SubmittedRuling, number int, post *ReviewPost) []string {
	var out []string
	for _, r := range rulings {
		for _, f := range sp.earlier {
			if f.ID != r.Finding || f.PR != number {
				continue
			}
			f.Status, f.Ruling = r.Status, strings.TrimSpace(r.Reason)
			out = append(out, rulingLine(f, sp.row.Pass))
			post.Event = shadowEvent(post.Event, r.Status == "open")
		}
	}
	return out
}

func shadowEvent(event string, blocks bool) string {
	if blocks {
		return ReviewComment
	}
	return event
}

// submissionVerdict is a checked submission's verdict: changes when a
// finding blocks or a ruling leaves an earlier one open, else clean. A
// real pass (accept) and a shadow pass derive it alike.
func submissionVerdict(sub ReviewSubmission) string {
	for _, f := range sub.Findings {
		if f.Severity == SeverityBlocking {
			return VerdictChanges
		}
	}
	for _, r := range sub.Rulings {
		if r.Status == "open" {
			return VerdictChanges
		}
	}
	return VerdictClean
}

// shadowCapturedReview is what a shadow pass records as its review: the
// verdict, the submission after its post-processors, and each review the
// capture Publisher recorded.
type shadowCapturedReview struct {
	Verdict  string             `json:"verdict"`
	Summary  string             `json:"summary"`
	Findings []SubmittedFinding `json:"findings"`
	Rulings  []SubmittedRuling  `json:"rulings,omitempty"`
	Reviews  []map[string]any   `json:"reviews"`
}

// shadowReviewCapture is the capture Publisher's sink for a shadow pass:
// it keeps each review, for the shadow pass's row.
type shadowReviewCapture struct {
	reviews []map[string]any
}

func (c *shadowReviewCapture) CaptureReview(_ context.Context, post ReviewPost) (PostedReview, error) {
	c.reviews = append(c.reviews, reviewCapturePayload(post))
	return PostedReview{}, nil
}

func (c *shadowReviewCapture) FindCapturedReview(context.Context, ReviewPost) (PostedReview, bool, error) {
	return PostedReview{}, false, nil
}

// encodeShadow is v as JSON; what cannot be encoded is "{}".
func encodeShadow(v any) string {
	b, err := json.Marshal(v)
	// codeeval-ignore lost-errors/fallback: v is a submission or a captured review, plain structs and maps of JSON values that always encode; "{}" only keeps the row's column valid JSON
	if err != nil {
		return "{}"
	}
	return string(b)
}
