package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Review precision by the operator (LEG-1090, spec LEG-1055 phase 3): a
// trial's captured review findings (each captured github.pr.review effect's
// findings, LEG-1088) are marked real or false by the operator on the run
// page. A precision scorer (a human ratio scorer with findings: review)
// scores real ÷ marked once every finding in its scope is marked, as the
// operator's human score; while any is unmarked it waits, pending
// (awaiting_human); with none in its scope it is unknown (no_findings). A
// model judge may take this over once judges are wired; not here.

// EvalNoFindings is a precision scorer's reason when its scope captured no
// review finding: precision has no denominator.
const EvalNoFindings = "no_findings"

// ErrFindingMarkRefused is a mark that cannot be set: a finding the run did
// not capture, one captured again since it was read, a mark that is not
// real or false, a run that has not ended, or one no precision scorer
// scores.
var ErrFindingMarkRefused = errors.New("finding mark refused")

// ReviewFinding is one captured review finding of a run with the
// operator's mark ("" while unmarked). StepPath, Effect and Index name it;
// Digest is the finding as captured.
type ReviewFinding struct {
	StepPath  string `json:"step_path"`
	Effect    string `json:"effect"`
	Index     int    `json:"index"`
	Digest    string `json:"digest"`
	PR        int    `json:"pr,omitempty"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	Mark      string `json:"mark,omitempty"`
}

// FindingMark is the operator's mark of one finding of a run. Digest, when
// given, is the finding as the operator saw it: a finding captured again
// differently since is refused rather than marked unseen.
type FindingMark struct {
	RunID    string `json:"-"`
	StepPath string `json:"step_path"`
	Effect   string `json:"effect"`
	Index    int    `json:"index"`
	Digest   string `json:"digest,omitempty"`
	Mark     string `json:"mark"`
}

func refuseMark(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFindingMarkRefused, fmt.Sprintf(format, args...))
}

// capturedReview is what a captured review's payload holds that a finding
// needs.
type capturedReview struct {
	PR       int               `json:"pr"`
	Findings []json.RawMessage `json:"findings"`
}

// capturedFinding is one finding as the capture publisher records it.
type capturedFinding struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line"`
}

// readRunFindings are a run's captured review findings in the order they
// were captured, each with its current mark when that mark is of the
// finding as captured now.
func readRunFindings(ctx context.Context, db *store.Store, runID string) ([]ReviewFinding, error) {
	effects, err := db.ListCapturedWorkflowStepEffects(ctx, runID)
	if err != nil {
		return nil, err
	}
	marks, err := db.EvalFindingMarks(ctx, runID)
	if err != nil {
		return nil, err
	}
	var out []ReviewFinding
	for _, effect := range effects {
		out = append(out, reviewFindingsOf(effect)...)
	}
	applyMarks(out, marks)
	return out, nil
}

// reviewFindingsOf are the findings of one captured effect: none unless it
// is a review.
func reviewFindingsOf(effect store.WorkflowStepEffect) []ReviewFinding {
	if !strings.HasPrefix(effect.Effect, ReviewEffectReview+":") {
		return nil
	}
	var review capturedReview
	if json.Unmarshal([]byte(effect.Payload), &review) != nil {
		return nil
	}
	out := make([]ReviewFinding, 0, len(review.Findings))
	for i, raw := range review.Findings {
		var f capturedFinding
		// codeeval-ignore lost-errors/ignored-error: a finding that does not decode is still a finding to mark, shown by its digest with no title
		_ = json.Unmarshal(raw, &f)
		sum := sha256.Sum256(raw)
		out = append(out, ReviewFinding{StepPath: effect.Path, Effect: effect.Effect, Index: i, Digest: "sha256:" + hex.EncodeToString(sum[:]),
			PR: review.PR, Title: f.Title, Body: f.Body, Path: f.Path, Line: f.Line, StartLine: f.StartLine})
	}
	return out
}

type markKey struct {
	step, effect string
	index        int
}

// applyMarks puts each current mark on its finding, when it marked the
// finding as captured now.
func applyMarks(findings []ReviewFinding, marks []store.EvalFindingMark) {
	byKey := map[markKey]store.EvalFindingMark{}
	for _, mark := range marks {
		byKey[markKey{mark.StepPath, mark.Effect, mark.Finding}] = mark
	}
	for i := range findings {
		f := &findings[i]
		if mark, ok := byKey[markKey{f.StepPath, f.Effect, f.Index}]; ok && mark.Digest == f.Digest {
			f.Mark = mark.Mark
		}
	}
}

// findingsAt are the findings a precision scorer's target holds: every one
// for a run scorer (stepPath ""), else those its step instance captured.
func findingsAt(findings []ReviewFinding, stepPath string) []ReviewFinding {
	if stepPath == "" {
		return findings
	}
	var out []ReviewFinding
	for _, f := range findings {
		if f.StepPath == stepPath {
			out = append(out, f)
		}
	}
	return out
}

// findingPrecision counts the findings marked real and those marked at
// all.
func findingPrecision(findings []ReviewFinding) (real, marked int) {
	for _, f := range findings {
		switch f.Mark {
		case store.FindingReal:
			real++
			marked++
		case store.FindingFalse:
			marked++
		}
	}
	return real, marked
}

// scoreHuman is the human kind as the sweep scores it: a precision scorer
// with no finding in its scope is unknown (no_findings); every other
// waits for the operator.
func (s *EvalScoring) scoreHuman(ctx context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
	if !req.Scorer.MarksFindings() {
		return awaitingKind(ctx, req)
	}
	findings, err := readRunFindings(ctx, s.db, req.Run.ID)
	if err == nil && len(findingsAt(findings, req.StepPath)) == 0 {
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreUnknown, Reason: EvalNoFindings}
	}
	return awaitingKind(ctx, req)
}

// MarkFinding makes the operator's mark the current one of its finding
// (the earlier kept), then scores every precision scorer of the run whose
// scope is now wholly marked, and tells of what it wrote (Changed).
// ErrTraceRunNotFound for a run the store does not have;
// ErrFindingMarkRefused for what cannot be marked.
func (s *EvalScoring) MarkFinding(ctx context.Context, m FindingMark) (*ReviewFinding, error) {
	view, err := s.db.GetWorkflowRun(ctx, m.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrTraceRunNotFound, m.RunID)
	}
	if err != nil {
		return nil, err
	}
	finding, scorers, err := s.checkMark(ctx, view, m)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.SetEvalFindingMark(ctx, store.EvalFindingMark{RunID: view.Run.ID, StepPath: finding.StepPath, Effect: finding.Effect,
		Finding: finding.Index, Digest: finding.Digest, Mark: m.Mark}); err != nil {
		return nil, err
	}
	finding.Mark = m.Mark
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	return &finding, s.scorePrecision(ctx, view, scorers, written)
}

// checkMark finds the finding a mark names and the precision scorers of
// the run, refusing what cannot be marked.
func (s *EvalScoring) checkMark(ctx context.Context, view *store.WorkflowRunView, m FindingMark) (ReviewFinding, []evalScorer, error) {
	if m.Mark != store.FindingReal && m.Mark != store.FindingFalse {
		return ReviewFinding{}, nil, refuseMark("a finding is marked %s or %s, not %q", store.FindingReal, store.FindingFalse, m.Mark)
	}
	if !WorkflowRunTerminal(view.Run.Status) {
		return ReviewFinding{}, nil, refuseMark("run %s has not ended", view.Run.ID)
	}
	scorers := s.precisionScorers(ctx, view.Run)
	if len(scorers) == 0 {
		return ReviewFinding{}, nil, refuseMark("no valid eval scores the precision of runs of %s", view.Run.WorkflowName)
	}
	findings, err := readRunFindings(ctx, s.db, view.Run.ID)
	if err != nil {
		return ReviewFinding{}, nil, err
	}
	for _, f := range findings {
		if f.StepPath != m.StepPath || f.Effect != m.Effect || f.Index != m.Index {
			continue
		}
		if m.Digest != "" && m.Digest != f.Digest {
			return ReviewFinding{}, nil, refuseMark("finding %d of %s was captured again since it was read", m.Index, m.Effect)
		}
		return f, scorers, nil
	}
	return ReviewFinding{}, nil, refuseMark("run %s captured no finding %d of %s at step %q", view.Run.ID, m.Index, m.Effect, m.StepPath)
}

// evalScorer is one scorer of a loaded eval.
type evalScorer struct {
	eval   workflowengine.LoadedEval
	scorer workflowengine.Scorer
}

// precisionScorers are the precision scorers of the valid evals that score
// the run.
func (s *EvalScoring) precisionScorers(ctx context.Context, run store.WorkflowRun) []evalScorer {
	if s.opts.Evals == nil {
		return nil
	}
	var out []evalScorer
	for _, loaded := range s.opts.Evals(ctx) {
		if !loaded.Valid || loaded.Eval == nil || (loaded.Eval.Subject.Workflow != run.WorkflowName && !runBoundTo(run, loaded.Name)) {
			continue
		}
		for _, scorer := range loaded.Eval.Scorers {
			if scorer.MarksFindings() {
				out = append(out, evalScorer{loaded, scorer})
			}
		}
	}
	return out
}

// scorePrecision brings each precision scorer's targets in line with the
// marks: where every finding is marked, real ÷ marked as the operator's
// score, unless its current score already holds that value at the scorer's
// digest; where any is not (findings captured again since they were
// marked), the operator's score superseded so the scorer waits again. What
// it writes is noted in written.
func (s *EvalScoring) scorePrecision(ctx context.Context, view *store.WorkflowRunView, scorers []evalScorer, written *scoresWritten) error {
	findings, err := readRunFindings(ctx, s.db, view.Run.ID)
	if err != nil {
		return err
	}
	current, err := s.db.ListEvalScores(ctx, store.EvalScoreFilter{RunID: view.Run.ID})
	if err != nil {
		return err
	}
	for _, es := range scorers {
		for _, target := range scoreTargets(view, es.scorer) {
			if err := s.precisionAt(ctx, view, es, target, findingsAt(findings, target.path), current, written); err != nil {
				return err
			}
		}
	}
	return nil
}

// precisionAt brings one target of a precision scorer in line with the
// marks of its findings.
func (s *EvalScoring) precisionAt(ctx context.Context, view *store.WorkflowRunView, es evalScorer, target scoreTarget, scope []ReviewFinding, current []store.EvalScore, written *scoresWritten) error {
	value, ok := precisionOf(scope)
	if !ok {
		return s.unscorePrecision(ctx, view, es, target, written)
	}
	if holdsValue(current, es, target.path, value) {
		return nil
	}
	return s.writePrecision(ctx, view, es, target, value, scope, written)
}

// unscorePrecision supersedes the operator's precision score of a target
// whose findings are no longer all marked, then scores the run as the sweep
// does, so the scorer reads pending (or unknown, with no findings) again.
// With no such score it writes nothing.
func (s *EvalScoring) unscorePrecision(ctx context.Context, view *store.WorkflowRunView, es evalScorer, target scoreTarget, written *scoresWritten) error {
	superseded, err := s.db.SupersedeHumanEvalScore(ctx, view.Run.ID, target.path, es.eval.Name, es.scorer.Name)
	if err != nil || !superseded {
		return err
	}
	written.add(view.Run.ID, es.eval.Name)
	return s.scoreRun(ctx, written, es.eval, es.scorer, view.Run.ID)
}

// recheckPrecision brings the operator's current scores of a precision
// scorer in line with the marks, at each sweep: findings captured again
// since they were marked, or a scorer edited (a changed threshold), which
// the sweep's runs to score never reach since the operator's score stands
// at any digest.
func (s *EvalScoring) recheckPrecision(ctx context.Context, written *scoresWritten, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer) {
	scores, err := s.db.ListEvalScores(ctx, store.EvalScoreFilter{EvalName: loaded.Name, ScorerName: scorer.Name})
	if err != nil {
		log.Printf("evals: the scores of %s/%s: %v", loaded.Name, scorer.Name, err)
		return
	}
	runs := map[string]bool{}
	for _, score := range scores {
		if score.By == store.ScoredByHuman {
			runs[score.RunID] = true
		}
	}
	for _, runID := range slices.Sorted(maps.Keys(runs)) {
		view, err := s.db.GetWorkflowRun(ctx, runID)
		if err == nil {
			err = s.scorePrecision(ctx, view, []evalScorer{{loaded, scorer}}, written)
		}
		if err != nil {
			log.Printf("evals: checking the precision of run %s with %s/%s: %v", runID, loaded.Name, scorer.Name, err)
		}
	}
}

// precisionOf is real ÷ marked when every finding is marked; false while
// any is not, or when there are none.
func precisionOf(findings []ReviewFinding) (float64, bool) {
	real, marked := findingPrecision(findings)
	if len(findings) == 0 || marked < len(findings) {
		return 0, false
	}
	return float64(real) / float64(marked), true
}

// holdsValue says the operator's current score of the scorer at the step
// path already holds value at the scorer's digest: a scorer edited since
// (its threshold, say) scores again.
func holdsValue(scores []store.EvalScore, es evalScorer, stepPath string, value float64) bool {
	digest := es.eval.ScorerDigests[es.scorer.Name]
	for _, score := range scores {
		if score.By == store.ScoredByHuman && score.EvalName == es.eval.Name && score.ScorerName == es.scorer.Name &&
			score.StepPath == stepPath && score.ScorerDigest == digest && score.Value != nil && *score.Value == value {
			return true
		}
	}
	return false
}

func (s *EvalScoring) writePrecision(ctx context.Context, view *store.WorkflowRunView, es evalScorer, target scoreTarget, value float64, findings []ReviewFinding, written *scoresWritten) error {
	score, err := s.humanScoreOf(ctx, view, es.eval, es.scorer, target)
	if err != nil {
		return err
	}
	real, marked := findingPrecision(findings)
	score.Value = &value
	score.Reason = fmt.Sprintf("%d of %d findings marked real", real, marked)
	if es.scorer.Threshold != nil {
		pass := es.scorer.Threshold.Passes(value)
		score.Pass = &pass
	}
	out, err := s.db.SetHumanEvalScore(ctx, score)
	if err != nil {
		return err
	}
	written.add(out.RunID, out.EvalName)
	return nil
}
