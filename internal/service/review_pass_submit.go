package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewSubmission is a reviewer's result, given through submit_review.
type ReviewSubmission struct {
	Summary  string             `json:"summary"`
	Findings []SubmittedFinding `json:"findings,omitempty"`
	Rulings  []SubmittedRuling  `json:"rulings,omitempty"`
	Unable   string             `json:"unable,omitempty"`
}

// SubmittedFinding is one finding of a submission.
type SubmittedFinding struct {
	PR       int          `json:"pr"`
	Severity string       `json:"severity"`
	Title    string       `json:"title"`
	Body     string       `json:"body"`
	Place    *ReviewPlace `json:"place,omitempty"`
	// FailureScenario is how a blocking finding fails: what happens, and
	// what goes wrong. Required for blocking; posted with the finding.
	FailureScenario string `json:"failure_scenario,omitempty"`
	// Critical is why a new blocking finding of a later pass, not on
	// lines both changed since the last posted pass and in the pull
	// request's own diff, cannot wait.
	Critical string `json:"critical,omitempty"`
}

// SubmittedRuling rules on an earlier blocking finding: resolved or open,
// with why either way.
type SubmittedRuling struct {
	Finding string `json:"finding"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// ReviewSubmitResult is what the reviewer is told of its submission.
type ReviewSubmitResult struct {
	Verdict  string   `json:"verdict,omitempty"`
	Findings []string `json:"findings,omitempty"`
	Message  string   `json:"message"`
}

// ReviewSubmissionError lists what is wrong with a submission; the reviewer
// fixes it and submits again.
type ReviewSubmissionError struct {
	Problems []string
	// Tool is the tool to call again: submit_review when empty, or
	// submit_brief for a brief.
	Tool string
}

func (e *ReviewSubmissionError) Error() string {
	if e.Tool == "submit_brief" {
		return "the brief was not accepted; fix these and call submit_brief again:\n- " + strings.Join(e.Problems, "\n- ")
	}
	return "the review was not accepted; fix these and call submit_review again:\n- " + strings.Join(e.Problems, "\n- ")
}

// Submit takes a reviewer's result for the card's running pass. It checks
// the result against the pinned heads and the earlier blocking findings,
// derives the verdict, and has the review posted. A submission from any
// session but the pass's reviewer is refused.
func (s *ReviewPassService) Submit(ctx context.Context, taskID, executionID string, sub ReviewSubmission) (ReviewSubmitResult, error) {
	// A shadow reviewer's goes to its shadow pass, never to the real one
	// (LEG-1092), and takes none of the real loop's lock.
	if routed, result, err := s.routeShadowSubmission(ctx, executionID, sub); routed {
		return result, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The reviewer names the card it runs on: the loop's host task, or the
	// work's own card the loop runs its reviewer on (LEG-774).
	taskID, err := s.db.ReviewLoopHostOfReviewer(ctx, taskID, executionID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil || loop == nil || loop.Phase != ReviewPhaseReviewing {
		return ReviewSubmitResult{}, fmt.Errorf("%w: no review pass is running on %s", ErrNotTheReviewer, taskID)
	}
	pass, err := s.db.GetHandoffReviewPass(ctx, taskID, loop.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if pass.State != ReviewPassReviewing {
		return ReviewSubmitResult{}, fmt.Errorf("pass %d already has its result", pass.Pass)
	}
	if slots := passPartSlots(ctx, s.db, taskID, pass.Pass); len(slots) > 0 {
		return s.submitPart(ctx, taskID, executionID, loop, pass, sub)
	}
	if executionID == "" || (pass.ExecutionID != "" && pass.ExecutionID != executionID) {
		return ReviewSubmitResult{}, ErrNotTheReviewer
	}
	l, err := s.loop(ctx, taskID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if reason := strings.TrimSpace(sub.Unable); reason != "" {
		if err := s.unable(ctx, l, loop, *pass, "the reviewer was unable to review: "+reason); err != nil {
			return ReviewSubmitResult{}, err
		}
		return ReviewSubmitResult{Message: "Legato recorded that you could not review, and posts nothing. You are done."}, nil
	}
	prs, err := s.db.ListHandoffReviewPRs(ctx, taskID, pass.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	earlier, err := s.openBlocking(ctx, taskID, pass.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	problems, byRule, err := s.validate(ctx, l, pass, prs, earlier, sub)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if len(problems) > 0 {
		s.noteRefusal(ctx, *pass, byRule)
		return ReviewSubmitResult{}, &ReviewSubmissionError{Problems: problems}
	}
	return s.accept(ctx, l, loop, pass, prs, sub, SlotReviewer)
}

// accept takes a pass's checked submission, its one reviewer's or its
// parts' merged: the Finding post-processors run, a head that moved sets
// it aside, and otherwise the verdict is derived and the review posted.
// slot is the reviewer slot whose submission completed it.
func (s *ReviewPassService) accept(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR,
	sub ReviewSubmission, slot string) (ReviewSubmitResult, error) {
	taskID := l.TaskID
	var repeated []ReviewRepeatedFinding
	var err error
	if sub.Findings, repeated, err = s.postProcessFindings(ctx, l, loop, pass, prs, sub.Findings); err != nil {
		return ReviewSubmitResult{}, err
	}
	moved, err := s.headsMoved(ctx, pass, prs)
	// codeeval-ignore lost-errors/log-and-continue: GitHub did not answer: mayWrite's check of the heads before posting decides
	if err != nil {
		// GitHub did not answer: the check before posting decides.
		log.Printf("review passes: %s: reading the heads of pass %d at submit: %v", taskID, pass.Pass, err)
	}
	if moved != "" {
		if err := s.discard(ctx, loop, *pass, moved); err != nil {
			return ReviewSubmitResult{}, err
		}
		return ReviewSubmitResult{Message: "What you reviewed changed while you reviewed (" + moved + "), so Legato set this result aside and will review the new heads. You are done."}, nil
	}

	verdict := submissionVerdict(sub)
	var findings []store.HandoffReviewFinding
	var ids []string
	for _, f := range sub.Findings {
		finding := storedFinding(taskID, pass.Pass, f)
		findings = append(findings, finding)
		ids = append(ids, finding.ID)
	}
	for _, r := range repeated {
		finding := storedFinding(taskID, pass.Pass, r.Finding)
		finding.Status, finding.Repeats = store.ReviewFindingRepeated, r.Repeats
		findings = append(findings, finding)
	}
	var rulings []store.HandoffReviewRuling
	for _, r := range sub.Rulings {
		rulings = append(rulings, store.HandoffReviewRuling{Finding: r.Finding, Status: r.Status, Ruling: strings.TrimSpace(r.Reason)})
	}
	pass.State, pass.Verdict, pass.Summary = ReviewPassSubmitted, verdict, strings.TrimSpace(sub.Summary)
	// Findings, rulings and the pass's state together: a submission is
	// whole or not there.
	if err := s.db.SubmitHandoffReviewPass(ctx, *pass, findings, rulings); err != nil {
		return ReviewSubmitResult{}, err
	}
	publishMilestone(s.opts.Bus, events.WorkMilestonePayload{TaskID: s.reviewerTask(ctx, taskID), Slot: slot,
		Stage: store.WorkStageFinished, Reason: fmt.Sprintf("pass %d submitted", pass.Pass)})
	s.opts.Run(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.post(context.Background(), taskID); err != nil {
			log.Printf("review passes: posting %s: %v", taskID, err)
		}
	})
	return ReviewSubmitResult{Verdict: verdict, Findings: ids,
		Message: fmt.Sprintf("Accepted: the verdict is %s. Legato posts the review to GitHub now. You are done; end your turn.", verdict)}, nil
}

// storedFinding is a submitted finding as the loop keeps it, open, with
// its failure scenario and why it is critical in its body.
func storedFinding(taskID string, pass int, f SubmittedFinding) store.HandoffReviewFinding {
	body := strings.TrimSpace(f.Body)
	if scenario := strings.TrimSpace(f.FailureScenario); scenario != "" {
		body += "\n\n**Failure scenario:** " + scenario
	}
	if critical := strings.TrimSpace(f.Critical); critical != "" && f.Severity == SeverityBlocking {
		body += "\n\n**Critical:** " + critical
	}
	finding := store.HandoffReviewFinding{ID: findingID(), TaskID: taskID, Pass: pass, PR: f.PR, Severity: f.Severity,
		Title: strings.TrimSpace(f.Title), Body: body, Status: "open"}
	if f.Place != nil {
		finding.Path, finding.Line, finding.StartLine, finding.Side = f.Place.Path, f.Place.Line, f.Place.StartLine, sideOf(f.Place)
	}
	return finding
}

// openBlocking are the blocking findings of earlier passes still open: each
// needs a ruling.
func (s *ReviewPassService) openBlocking(ctx context.Context, taskID string, pass int) ([]store.HandoffReviewFinding, error) {
	all, err := s.db.ListHandoffReviewFindings(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return openBlockingAt(all, pass), nil
}

// openBlockingAt are the blocking findings of passes before pass that were
// open when pass started: still open, or ruled by pass or a later one,
// whose ruling is put back to open. Only a pass's accepted submission
// rules, so for a real pass this is what is open now; a shadow pass of it
// (LEG-1092), which reviews beside it, sees the same findings whichever
// submits first, and never the real reviewer's rulings.
func openBlockingAt(all []store.HandoffReviewFinding, pass int) []store.HandoffReviewFinding {
	var out []store.HandoffReviewFinding
	for _, f := range all {
		if f.Pass >= pass || f.Severity != SeverityBlocking {
			continue
		}
		if f.Status != "open" && f.RuledPass >= pass {
			f.Status, f.RuledPass, f.Ruling = "open", 0, ""
		}
		if f.Status == "open" {
			out = append(out, f)
		}
	}
	return out
}

// validate lists what is wrong with a submission: the problems of the
// loop's frozen preset's Submission rules, combined, and those of each
// rule that found any, for the pass's manifest.
func (s *ReviewPassService) validate(ctx context.Context, l ReviewLoop, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR, earlier []store.HandoffReviewFinding, sub ReviewSubmission) ([]string, []ReviewManifestRule, error) {
	preset, err := s.loopPreset(ctx, pass.TaskID)
	if err != nil {
		return nil, nil, err
	}
	return s.validateWith(ctx, preset, l, pass, prs, earlier, sub)
}

// validateWith is validate under a given preset: a shadow pass's
// (LEG-1092), or the loop's.
func (s *ReviewPassService) validateWith(ctx context.Context, preset ResolvedReviewPreset, l ReviewLoop, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR,
	earlier []store.HandoffReviewFinding, sub ReviewSubmission) ([]string, []ReviewManifestRule, error) {
	rules, err := reviewSubmissionRulesOf(preset)
	if err != nil {
		return nil, nil, err
	}
	baseline, layers := s.submissionBaseline(ctx, pass)
	// The rules read no reviewer settings, so they are not given them.
	in := ReviewSubmissionInput{
		ReviewStageInput: ReviewStageInput{Loop: l, Pass: pass.Pass, Layers: prs, Checkout: s.opts.Checkout, Dir: pass.Checkout},
		Record:           *pass, Earlier: earlier, Baseline: baseline, BaselineLayers: layers, Diffs: s.github(ctx, l.Repo), Submission: sub,
	}
	problems, reports, err := checkReviewSubmission(ctx, rules, in)
	if err != nil {
		return nil, nil, err
	}
	names := preset.Modules(ReviewSubmissionRulesStage)
	var byRule []ReviewManifestRule
	for i, report := range reports {
		if len(report.Problems) == 0 {
			continue
		}
		rule := ReviewManifestRule{Module: names[i].Name}
		for _, p := range report.Problems {
			rule.Problems = append(rule.Problems, p.Text)
		}
		byRule = append(byRule, rule)
	}
	return problems, byRule, nil
}

// submissionBaseline is what a later pass's submission is checked since:
// what the pass reviews since (reviewedSince: its recorded baseline, none
// when it was widened) with the heads the baseline pinned. None when
// there is none, or it cannot be read: what cannot be read holds no
// finding to it.
func (s *ReviewPassService) submissionBaseline(ctx context.Context, pass *store.HandoffReviewPass) (ReviewBaseline, []store.HandoffReviewPR) {
	var passes []store.HandoffReviewPass
	if pass.BaselinePass == nil {
		// codeeval-ignore lost-errors/fallback: a pass from before whose loop cannot be read is held to no baseline, as before
		passes, _ = s.db.ListHandoffReviewPasses(ctx, pass.TaskID)
	}
	since, _ := reviewedSince(*pass, passes)
	if since.Pass == 0 {
		return ReviewBaseline{}, nil
	}
	layers, err := s.db.ListHandoffReviewPRs(ctx, pass.TaskID, since.Pass)
	if err != nil {
		return ReviewBaseline{}, nil
	}
	return since, layers
}

// onHeldLines says whether a place has a line in both sets of changed
// lines; a nil set does not limit it. It intersects ranges, so the time it
// takes never depends on the length of the place's span.
func onHeldLines(p *ReviewPlace, changed, own map[string][][2]int) bool {
	if p == nil || p.Side == "LEFT" {
		return false
	}
	span := [2]int{p.Line, p.Line}
	if p.StartLine > 0 {
		span[0] = p.StartLine
	}
	whole := [][2]int{span}
	in := func(set map[string][][2]int) [][2]int {
		if set == nil {
			return whole
		}
		return set[p.Path]
	}
	for _, c := range in(changed) {
		c, ok := overlap(span, c)
		if !ok {
			continue
		}
		for _, o := range in(own) {
			if _, ok := overlap(c, o); ok {
				return true
			}
		}
	}
	return false
}

// overlap is the lines two ranges share, and whether they share any.
func overlap(a, b [2]int) ([2]int, bool) {
	r := [2]int{max(a[0], b[0]), min(a[1], b[1])}
	return r, r[0] <= r[1]
}

// headsMoved says how what a pass reviews differs from what it pinned:
// the checkout (moved), or a head on GitHub, read as the reviewer App, of
// any of layers; "" when nothing moved. An error is GitHub not answering:
// whether a head moved is not known.
func (s *ReviewPassService) headsMoved(ctx context.Context, pass *store.HandoffReviewPass, layers []store.HandoffReviewPR) (string, error) {
	if moved := s.moved(ctx, pass); moved != "" {
		return moved, nil
	}
	var why []string
	for _, pr := range layers {
		now, _, err := s.github(ctx, pr.Repo).PullRequest(ctx, pr.Repo, pr.Number)
		if err != nil {
			return "", fmt.Errorf("reading the head of #%d: %w", pr.Number, err)
		}
		if now.HeadSHA != pr.HeadSHA {
			why = append(why, fmt.Sprintf("#%d moved from %s to %s on GitHub", pr.Number, short(pr.HeadSHA), short(now.HeadSHA)))
		}
	}
	return strings.Join(why, "; "), nil
}

// beforePost is the check every post of a pass's reviews goes through:
// once for every layer before the first, and for each layer again just
// before its own. A head that moved discards the pass (D2), and nothing
// more of it is posted (false). Last, nearest the write, the loop must
// still be open and its owner's (mayWrite, D11). An error leaves the pass
// submitted, to be tried again on the next tick.
func (s *ReviewPassService) beforePost(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, layers []store.HandoffReviewPR) (bool, error) {
	moved, err := s.headsMoved(ctx, pass, layers)
	if err != nil {
		return false, err
	}
	if moved != "" {
		return false, s.discard(ctx, loop, *pass, moved)
	}
	return s.mayWrite(ctx, l, pass.Pass)
}

// moved says how the author's checkout differs from the pass's pin: HEAD,
// or the working tree; "" when it does not.
func (s *ReviewPassService) moved(ctx context.Context, pass *store.HandoffReviewPass) string {
	head, clean, err := s.opts.Checkout.State(ctx, pass.Checkout)
	switch {
	case err != nil:
		return "the checkout could not be read: " + err.Error()
	case head != pass.HeadSHA:
		return fmt.Sprintf("HEAD moved from %s to %s", short(pass.HeadSHA), short(head))
	case !clean:
		return "the working tree changed"
	}
	return ""
}

// discard sets a pass's result aside: nothing more of it is posted, its
// findings and rulings do not stand, and it counts toward no limit. The
// same pass is pinned again at the new heads once the author is idle, so
// pushes made by then fold into it.
func (s *ReviewPassService) discard(ctx context.Context, loop *store.HandoffReview, pass store.HandoffReviewPass, why string) error {
	s.killReviewers(ctx, s.reviewerTask(ctx, loop.TaskID), loop.TaskID)
	pass.State, pass.Reason, pass.EndedAt = ReviewPassDiscarded, why, s.now()
	before := *loop
	if loop.Pass == pass.Pass {
		loop.Pass = pass.Pass - 1
	}
	loop.Phase, loop.Mismatches, loop.UpdatedAt = ReviewPhaseReady, 0, s.now()
	if err := s.db.DiscardHandoffReviewPass(ctx, pass, *loop); err != nil {
		*loop = before
		return err
	}
	log.Printf("review passes: %s: pass %d discarded, to be pinned again: %s", loop.TaskID, pass.Pass, why)
	s.changed(loop.TaskID)
	return nil
}

// post posts a submitted pass to GitHub, one review per pull request, then
// its rulings, and moves the loop on. Call with s.mu held.
func (s *ReviewPassService) post(ctx context.Context, taskID string) error {
	cfg := s.config()
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil || loop == nil {
		return err
	}
	pass, err := s.db.GetHandoffReviewPass(ctx, taskID, loop.Pass)
	if err != nil || pass.State != ReviewPassSubmitted {
		return err
	}
	l, err := s.loop(ctx, taskID)
	if err != nil {
		return err
	}
	settings := loopSettings(loop, cfg.Defaults)
	reviewer, err := passSettings(*pass, settings)
	if err != nil {
		return err
	}
	prs, err := s.db.ListHandoffReviewPRs(ctx, taskID, pass.Pass)
	if err != nil {
		return err
	}
	publisher, err := s.publisher(ctx, l, pass, prs, reviewer)
	if err != nil {
		return err
	}
	all, err := s.db.ListHandoffReviewFindings(ctx, taskID)
	if err != nil {
		return err
	}
	items, err := s.db.ListHandoffReviewItems(ctx, taskID)
	if err != nil {
		return err
	}
	var previous map[int]store.HandoffReviewPR
	if pass.Pass > 1 {
		earlier, err := s.db.ListHandoffReviewPRs(ctx, taskID, pass.Pass-1)
		if err != nil {
			return err
		}
		previous = map[int]store.HandoffReviewPR{}
		for _, pr := range earlier {
			previous[pr.Number] = pr
		}
	}
	var failures []string
	var layers []layerPost
	for _, pr := range prs {
		if pr.ReviewID != 0 || pr.Event == ReviewKept {
			continue // posted before a retry
		}
		layer, err := s.layerPost(ctx, l, loop, pass, reviewer, pr, previous, all, items)
		if err != nil {
			return err // left submitted: the next Tick tries again
		}
		layers = append(layers, layer)
	}
	// The first try starts the clock. A pass tried before may be on
	// GitHub, whatever the try's answer was.
	if pass.PostingStartedAt == "" {
		pass.PostingStartedAt = s.now()
		if err := s.db.SetHandoffReviewPassPosting(ctx, taskID, pass.Pass, pass.PostingStartedAt, pass.PostAttempts); err != nil {
			return err
		}
	} else {
		// An earlier try's outcome may not be known: GitHub may have
		// taken reviews of it. Each is looked for by its marker first.
		var waiting []layerPost
		for _, layer := range layers {
			if layer.kept {
				waiting = append(waiting, layer)
				continue
			}
			found, ok, err := publisher.find(ctx, layer.post)
			if err != nil {
				return s.postFailed(ctx, l, loop, pass, layers, err)
			}
			if !ok {
				waiting = append(waiting, layer)
				continue
			}
			if err := s.posted(ctx, l, pass, layer, found, all, &failures); err != nil {
				return droppedIsDone(err)
			}
		}
		layers = waiting
	}
	// Checked even when every review was found by its marker: a pass is
	// never finished on heads that moved. The reviews found stay recorded,
	// as a lower layer's does when a head moves before the next.
	if ok, err := s.beforePost(ctx, l, loop, pass, prs); !ok {
		if err != nil {
			return s.postFailed(ctx, l, loop, pass, layers, err)
		}
		return nil
	}
	for i, layer := range layers {
		// Each layer's head is read just before its own write: its post,
		// or the record that its approval stands, which must not be kept
		// at a head GitHub has replaced.
		if ok, err := s.beforePost(ctx, l, loop, pass, []store.HandoffReviewPR{layer.pr}); !ok {
			if err != nil {
				return s.postFailed(ctx, l, loop, pass, layers[i:], err)
			}
			return nil
		}
		if layer.kept {
			if err := s.db.SetHandoffReviewPRPosted(ctx, taskID, pass.Pass, layer.pr.Number, layer.keptID, layer.keptURL, ReviewKept); err != nil {
				return err
			}
			continue
		}
		posted, err := publisher.publish(ctx, layer.post)
		if err != nil {
			var gh *GitHubError
			if errors.As(err, &gh) && gh.Status < 500 {
				// GitHub saw it and said no: the pass ends unable, so
				// it holds no reviewer slot, and the person decides.
				// It counts toward max_passes, the reviews of layers
				// posted before stay recorded, and Another pass starts
				// a new pass, as it always did.
				return s.unable(ctx, l, loop, *pass, fmt.Sprintf("GitHub refused the review of #%d: %v", layer.pr.Number, err))
			}
			return s.postFailed(ctx, l, loop, pass, layers[i:], err)
		}
		if err := s.posted(ctx, l, pass, layer, posted, all, &failures); err != nil {
			return droppedIsDone(err)
		}
	}
	// A loop closed while its last write was under way: what GitHub took
	// stands, but the pass does not move the loop on (a cancelled run does
	// not end succeeded).
	if ok, err := s.mayWrite(ctx, l, pass.Pass); !ok {
		return err
	}
	s.killReviewers(ctx, s.reviewerTask(ctx, taskID), taskID)
	pass.State, pass.EndedAt, pass.Reason = ReviewPassPosted, s.now(), strings.Join(failures, "; ")
	loop.Reason, loop.UpdatedAt = "", s.now()
	stage := ReviewStageClean
	var raised []store.HandoffReviewItem
	if pass.Verdict == VerdictClean {
		// Clean, and not approved until Confirm finds GitHub's heads at
		// this pass's pins.
		loop.Phase, loop.ConfirmClean = ReviewPhaseClean, true
	} else {
		if raised, err = s.passItems(ctx, taskID, pass.Pass, prs); err != nil {
			return err
		}
		// Two passes in a row that each found new problems: the author fixes
		// these, then the person decides whether another pass is worth it.
		// The limit counts the current pass window (spec LEG-559: it
		// resets at each approval).
		inWindow := pass.Pass - s.windowStart(ctx, loop.LoopID)
		if notConverging(all, pass.Pass) && (settings.MaxPasses == 0 || settings.MaxPasses > inWindow) {
			settings.MaxPasses = inWindow
			if loop.Settings, err = encodeJSON(settings); err != nil {
				return err
			}
		}
		loop.Phase, stage = ReviewPhaseWaitingForAuthor, ReviewStageAuthor
	}
	// The pass posted, the items it raises and the loop moved on, together.
	if err := s.db.FinishHandoffReviewPass(ctx, *pass, raised, *loop); err != nil {
		return err
	}
	s.changed(taskID)
	if stage == ReviewStageClean {
		return s.confirmLoop(ctx, l, loop.LoopID)
	}
	s.backToAuthor(ctx, l)
	return nil
}

// Posting a pass whose outcome is unknown: tries before the loop needs the
// operator (D12).
const (
	postAttemptsMax = 10
	postRetryWindow = time.Hour
)

// layerPost is one pull request's review of a pass, as it is posted.
type layerPost struct {
	pr   store.HandoffReviewPR
	post ReviewPost
	// mine are the pass's findings on it, in the order of post.Findings.
	mine []store.HandoffReviewFinding
	// kept: an earlier approval stands, and nothing is posted. keptID and
	// keptURL are that approval's when the head moved since it, so the
	// pin names the approval GitHub counts at the new head (LEG-1113).
	kept    bool
	keptID  int64
	keptURL string
}

// layerPost is a pull request's review of a pass: APPROVE when the pass
// leaves it clean, else COMMENT, with its findings and the rulings that
// have no thread; kept when its approval stands.
func (s *ReviewPassService) layerPost(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, settings ReviewPassSettings,
	pr store.HandoffReviewPR, previous map[int]store.HandoffReviewPR, all []store.HandoffReviewFinding, items []store.HandoffReviewItem) (layerPost, error) {
	event, summary := ReviewComment, pass.Summary
	clean := prClean(pass.Pass, pr.Number, all, items, l.CountChecks)
	if clean {
		outside, err := s.outsideAuthor(ctx, l, pr)
		if err != nil {
			return layerPost{}, err
		}
		if outside {
			// An injection the reviewer obeyed must not buy an
			// outsider an approval (X2): say it is clean, and comment.
			clean, summary = false, ReviewOutsideAuthor+"\n\n"+pass.Summary
		}
	}
	// nothing: a clean pass that says nothing new of the pull request after
	// an earlier approval, which only says so (LEG-1113).
	var nothing *store.HandoffReviewPR
	if clean {
		event = ReviewApprove
		// An approval that stands: the head has not moved and the pass
		// says nothing new of it. No second approval.
		if before, ok := previous[pr.Number]; ok && (before.Event == ReviewApprove || before.Event == ReviewKept) && before.HeadSHA == pr.HeadSHA &&
			!saysAnything(pass.Pass, pr.Number, all) {
			return layerPost{pr: pr, kept: true}, nil
		}
		var kept *store.HandoffReviewPR
		if kept, nothing = s.nothingNew(ctx, l, pass, pr, all); kept != nil {
			return layerPost{pr: pr, kept: true, keptID: kept.ReviewID, keptURL: kept.ReviewURL}, nil
		}
	}
	footer := reviewFooter(settings, pass.Pass)
	if carriedPass(pass) {
		footer = carriedFooter(pass.Pass)
	}
	layer := layerPost{pr: pr, post: ReviewPost{Repo: pr.Repo, Number: pr.Number, CommitID: pr.HeadSHA, Event: event, Summary: summary,
		BodyLines: passBodyLines(*pass, pr.Number), Footer: footer, Marker: passReviewMarker(*pass, pr.Number)}}
	if nothing != nil {
		// The detail stays in Legato: the pass's summary is on its page.
		layer.post.Summary = fmt.Sprintf("No new issues since pass %d.", nothing.Pass)
		layer.post.BodyLines, layer.post.Footer = nil, ""
	}
	for _, f := range all {
		switch {
		case f.Pass == pass.Pass && f.PR == pr.Number:
			layer.mine = append(layer.mine, f)
			finding := ReviewPostFinding{Title: severityTitle(f), Body: f.Body}
			if f.Path != "" {
				finding.Place = &ReviewPlace{Path: f.Path, Line: f.Line, StartLine: f.StartLine, Side: f.Side}
			}
			layer.post.Findings = append(layer.post.Findings, finding)
		case f.RuledPass == pass.Pass && f.PR == pr.Number && f.CommentID == 0:
			layer.post.Rulings = append(layer.post.Rulings, rulingLine(f, pass.Pass))
		}
	}
	return layer, nil
}

// nothingNew is what a clean pass that found nothing new on a pull request
// whose head moved makes of its earlier approval: the approval to keep,
// while GitHub still counts it, else the approval a new one that says only
// so follows. Neither when the pass says something of it, or nothing
// approved it before.
func (s *ReviewPassService) nothingNew(ctx context.Context, l ReviewLoop, pass *store.HandoffReviewPass, pr store.HandoffReviewPR,
	all []store.HandoffReviewFinding) (kept, follows *store.HandoffReviewPR) {
	if carriedPass(pass) || saysAnything(pass.Pass, pr.Number, all) {
		return nil, nil
	}
	earlier, ok := s.earlierApproval(ctx, l.TaskID, pass.Pass, pr.Number)
	if !ok {
		return nil, nil
	}
	if s.approvalStands(ctx, l, pr, earlier) {
		return &earlier, nil
	}
	return nil, &earlier
}

// earlierApproval is legato-reviews' newest APPROVE of a pull request
// before a pass, through the passes that kept it: false when a pass since
// commented instead, or none approved it.
func (s *ReviewPassService) earlierApproval(ctx context.Context, taskID string, pass, number int) (store.HandoffReviewPR, bool) {
	for p := pass - 1; p > 0; p-- {
		pins, err := s.db.ListHandoffReviewPRs(ctx, taskID, p)
		if err != nil {
			return store.HandoffReviewPR{}, false
		}
		for _, pin := range pins {
			if pin.Number != number {
				continue
			}
			switch {
			case pin.Event == ReviewApprove && pin.ReviewID != 0:
				return pin, true
			case pin.Event != ReviewKept:
				return store.HandoffReviewPR{}, false
			}
		}
	}
	return store.HandoffReviewPR{}, false
}

// approvalStands says whether GitHub still counts an earlier approval of a
// pull request at the head a pass reviewed: read now, at that head, the
// approval among those that stand (not dismissed, as branch protection
// dismisses stale approvals on a push), and no review required again or
// changes requested. A read that fails says no: a new approval is posted
// rather than leaving the pull request without one.
func (s *ReviewPassService) approvalStands(ctx context.Context, l ReviewLoop, pr store.HandoffReviewPR, approval store.HandoffReviewPR) bool {
	gh, ok := s.github(ctx, pr.Repo).(ReviewWatchGitHub)
	if !ok || gh == nil {
		return false
	}
	session := gh.WatchSession(pr.Repo)
	defer session.Close()
	layers, err := session.Watch(ctx, []int{pr.Number})
	if err != nil || len(layers) != 1 {
		if err != nil {
			log.Printf("review passes: %s: reading whether #%d's approval stands: %v", l.TaskID, pr.Number, err)
		}
		return false
	}
	w := layers[0]
	return w.HeadSHA == pr.HeadSHA && slices.Contains(w.ApprovalIDs, approval.ReviewID) && !slices.Contains(w.DismissedReviews, approval.ReviewID) &&
		w.ReviewDecision != "REVIEW_REQUIRED" && w.ReviewDecision != "CHANGES_REQUESTED"
}

// posted records a layer's review, posted or found by its marker: its ID,
// its findings' threads, and the rulings replied in the threads of earlier
// findings (a resolved one resolves its thread). A reply that fails is
// added to failures.
func (s *ReviewPassService) posted(ctx context.Context, l ReviewLoop, pass *store.HandoffReviewPass, layer layerPost, review PostedReview,
	all []store.HandoffReviewFinding, failures *[]string) error {
	pr := layer.pr
	if err := s.db.SetHandoffReviewPRPosted(ctx, l.TaskID, pass.Pass, pr.Number, review.ID, review.URL, layer.post.Event); err != nil {
		return err
	}
	for i, index := range review.Inline {
		if i < len(review.CommentIDs) && index < len(layer.mine) {
			_ = s.db.SetHandoffReviewFindingComment(ctx, l.TaskID, layer.mine[index].ID, review.CommentIDs[i])
		}
	}
	for _, f := range all {
		if f.RuledPass != pass.Pass || f.PR != pr.Number || f.CommentID == 0 {
			continue
		}
		if ok, err := s.mayWrite(ctx, l, pass.Pass); !ok {
			return writeDropped(err)
		}
		if err := s.github(ctx, pr.Repo).Reply(ctx, AsReviewer, pr.Repo, pr.Number, f.CommentID, rulingLine(f, pass.Pass), rulingMarker(*pass, f.ID)); err != nil {
			*failures = append(*failures, fmt.Sprintf("replying on %s: %v", f.ID, err))
			continue
		}
		if f.Status == "resolved" {
			if ok, err := s.mayWrite(ctx, l, pass.Pass); !ok {
				return writeDropped(err)
			}
			if err := s.github(ctx, pr.Repo).ResolveThread(ctx, pr.Repo, pr.Number, f.CommentID); err != nil {
				*failures = append(*failures, fmt.Sprintf("resolving the thread of %s (left for a person): %v", f.ID, err))
			}
		}
	}
	return nil
}

// postFailed takes a try at posting a pass that ended without knowing what
// GitHub did (a 5xx, a timeout, a read that failed): the pass stays
// submitted, and the next tick looks for its reviews' markers before it
// posts again. A rate limit is not counted; the installation backs off. At
// postAttemptsMax tries, or postRetryWindow after the first, the loop is
// stuck for the operator, naming the pull requests not yet posted; no
// other pass starts, and Another pass tries this one again.
func (s *ReviewPassService) postFailed(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, waiting []layerPost, err error) error {
	if errors.As(err, new(*GitHubRateLimit)) {
		return err
	}
	pass.PostAttempts++
	if dbErr := s.db.SetHandoffReviewPassPosting(ctx, l.TaskID, pass.Pass, pass.PostingStartedAt, pass.PostAttempts); dbErr != nil {
		return dbErr
	}
	started, _ := time.Parse(time.RFC3339, pass.PostingStartedAt)
	since := s.opts.Now().Sub(started)
	if pass.PostAttempts < postAttemptsMax && since < postRetryWindow {
		return fmt.Errorf("posting pass %d (try %d, tried again on the next tick): %w", pass.Pass, pass.PostAttempts, err)
	}
	var prs []string
	for _, layer := range waiting {
		if !layer.kept {
			prs = append(prs, fmt.Sprintf("%s#%d", layer.pr.Repo, layer.pr.Number))
		}
	}
	if len(prs) == 0 {
		prs = []string{"its pull requests' heads"} // every review found; the head check failed
	}
	s.killReviewers(ctx, s.reviewerTask(ctx, l.TaskID), l.TaskID)
	log.Printf("review passes: %s: pass %d not confirmed on GitHub after %d tries: %v", l.TaskID, pass.Pass, pass.PostAttempts, err)
	return s.stuck(ctx, l, loop, fmt.Sprintf("GitHub did not confirm pass %d's review of %s after %d tries over %s (%v). Another pass looks for it on GitHub and posts only what is not there",
		pass.Pass, strings.Join(prs, ", "), pass.PostAttempts, since.Round(time.Minute), err))
}

// ReviewOutsideAuthor opens the COMMENT a clean pass posts in place of an
// APPROVE on a person-authored loop's pull request whose author is outside
// the repository.
const ReviewOutsideAuthor = "clean; not approved: the author is outside the repository"

// outsideAuthor says whether a pull request of a person-authored loop
// (agent_author false) was opened by someone outside the repository: any
// author association but OWNER, MEMBER or COLLABORATOR, read from GitHub
// now. An agent-authored loop's pull request is the author App's, whose
// association reads NONE (LEG-604), and is never outside. An error is
// GitHub not answering: nothing is posted until it does.
func (s *ReviewPassService) outsideAuthor(ctx context.Context, l ReviewLoop, pr store.HandoffReviewPR) (bool, error) {
	if l.AuthorTaskID != "" {
		return false, nil
	}
	now, _, err := s.github(ctx, pr.Repo).PullRequest(ctx, pr.Repo, pr.Number)
	if err != nil {
		return false, fmt.Errorf("reading the author of #%d: %w", pr.Number, err)
	}
	return !insideRepository(now.AuthorAssociation), nil
}

// ReviewKept is a pull request's review in a pass that posted nothing on it:
// its earlier approval stands (head unchanged, nothing new on it).
const ReviewKept = "kept"

// prClean says whether a pass leaves a pull request clean, so its review is
// an approval: no blocking finding of the pass on it, no earlier finding on
// it ruled still open, and, when the loop counts checks, no failing
// counted check on it (one answered by a reply aside). The loop's verdict
// stays the whole stack's.
func prClean(pass, number int, findings []store.HandoffReviewFinding, items []store.HandoffReviewItem, checks bool) bool {
	for _, f := range findings {
		if f.PR != number {
			continue
		}
		if f.Pass == pass && f.Severity == SeverityBlocking {
			return false
		}
		if f.RuledPass == pass && f.Status == "open" {
			return false
		}
	}
	if checks {
		for _, item := range items {
			if item.Kind == ItemCheck && item.PR == number && !item.Closed && item.Answer != AnswerReplied {
				return false
			}
		}
	}
	return true
}

// saysAnything says whether a pass has a finding or a ruling on a pull
// request.
func saysAnything(pass, number int, findings []store.HandoffReviewFinding) bool {
	for _, f := range findings {
		if f.PR == number && (f.Pass == pass || f.RuledPass == pass) {
			return true
		}
	}
	return false
}

// notConverging says whether a pass and the one before it each raised new
// blocking findings, from the third pass on: the fixes keep bringing new
// problems.
func notConverging(findings []store.HandoffReviewFinding, pass int) bool {
	if pass < 3 {
		return false
	}
	raised := map[int]bool{}
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			raised[f.Pass] = true
		}
	}
	return raised[pass] && raised[pass-1]
}

func severityTitle(f store.HandoffReviewFinding) string {
	if f.Severity == SeverityNit {
		return "Nit (optional): " + f.Title
	}
	return f.Title + " [" + f.ID + "]"
}

func rulingLine(f store.HandoffReviewFinding, pass int) string {
	if f.Status == "resolved" {
		reason := f.Ruling
		if reason == "" {
			reason = "fixed"
		}
		return fmt.Sprintf("Resolved in pass %d: %s (%s)", pass, reason, f.Title)
	}
	return fmt.Sprintf("Still open in pass %d: %s (%s)", pass, f.Ruling, f.Title)
}

func reviewFooter(settings ReviewPassSettings, pass int) string {
	model := settings.Model
	if model == "" && settings.Tier != "" {
		model = "tier " + settings.Tier
	}
	who := settings.Agent
	if model != "" {
		who += " (" + model + ")"
	}
	text := fmt.Sprintf("Review pass %d by %s", pass, who)
	if settings.Skill != "" {
		text += " with the " + settings.Skill + " skill"
	}
	return text + ", posted by Legato."
}

func findingID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "f-" + hex.EncodeToString(b)
}

// errWriteDropped stops a post whose loop closed or changed owner between
// two of its writes (mayWrite said no): nothing more of the pass is posted.
var errWriteDropped = errors.New("the review loop closed: nothing more is posted")

// writeDropped is what a write mayWrite refused returns: the store's
// error to try again, else errWriteDropped.
func writeDropped(err error) error {
	if err != nil {
		return err
	}
	return errWriteDropped
}

// droppedIsDone ends a post quietly when mayWrite dropped its writes.
func droppedIsDone(err error) error {
	if errors.Is(err, errWriteDropped) {
		return nil
	}
	return err
}
