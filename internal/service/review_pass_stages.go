package service

import (
	"context"
	"fmt"
	"log"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// The review stages a pass calls through its loop's frozen preset
// (LEG-1070, LEG-1067): Skip before it starts (review_rebase_carry.go),
// Baseline, Widening, File annotators and Partition when it starts, the
// Reviewer runner (review_v1_runner.go),
// Finding post-processors when a submission is accepted, the Publisher
// when it posts. Each is a small helper the pass calls in one line.

// reviewPassPlan is what the review stages decided when a pass started.
type reviewPassPlan struct {
	Baseline ReviewBaseline
	Widening ReviewWidening
	// WideningReasons are each widening module's reason, for the pass's
	// manifest (LEG-1075); nil when none widened.
	WideningReasons []ReviewManifestReason
	// Files are the pass's files as the File annotators classified them
	// (LEG-1081), which Partition and the Prompt sections are given; none
	// when the preset has no File annotators.
	Files []ReviewFile
	// Groups are the pass's review parts, one reviewer's share each, in
	// order: legato-v1 gives one, every layer (LEG-1098).
	Groups []ReviewGroup
}

// ReviewPartitionError is a Partition whose groups a pass cannot be
// split into: none, or (with several) a group that names no pull request
// or one the pass does not review, two of one name, or a pull request no
// group holds.
type ReviewPartitionError struct {
	Preset string
	Module string
	Why    string
}

func (e *ReviewPartitionError) Error() string {
	return fmt.Sprintf("review preset %q: its partition %s %s", e.Preset, e.Module, e.Why)
}

// passPreset is the loop's frozen preset, its modules run from the
// registry the service was given (ReviewPassOptions.ReviewModules) when it
// was given one.
func (s *ReviewPassService) passPreset(ctx context.Context, taskID string) (ResolvedReviewPreset, error) {
	p, err := s.loopPreset(ctx, taskID)
	if err != nil || s.opts.ReviewModules == nil {
		return p, err
	}
	return p.runFrom(s.opts.ReviewModules)
}

// runFrom is the preset with each module's implementation taken from r,
// which must hold every module at the version the preset froze.
func (p ResolvedReviewPreset) runFrom(r *ReviewModuleRegistry) (ResolvedReviewPreset, error) {
	out := p
	out.stages = map[ReviewStage][]ResolvedReviewModule{}
	for _, stage := range ReviewStages { // in order, so the refusal names the first module missing
		modules, ok := p.stages[stage]
		if !ok {
			continue
		}
		list := make([]ResolvedReviewModule, 0, len(modules))
		for _, m := range modules {
			got, ok := r.Lookup(stage, m.Name)
			if !ok || got.Version != m.Version {
				return ResolvedReviewPreset{}, fmt.Errorf("review preset %q: the review modules have no %s at version %d", p.Name, m.Ref(), m.Version)
			}
			m.ReviewModule = got
			list = append(list, m)
		}
		out.stages[stage] = list
	}
	return out, nil
}

// stageInput is what every review stage is given about the pass.
func (s *ReviewPassService) stageInput(l ReviewLoop, pass int, layers []store.HandoffReviewPR, settings ReviewPassSettings, dir string) ReviewStageInput {
	return ReviewStageInput{Loop: l, Pass: pass, Layers: layers, Settings: settings, Checkout: s.opts.Checkout, Dir: dir}
}

// stageModules are a list review stage's implementations, in order. A stub
// (no implementation) is an error.
func stageModules[T any](p ResolvedReviewPreset, stage ReviewStage) ([]T, error) {
	var out []T
	for _, m := range p.Modules(stage) {
		impl, ok := m.Impl.(T)
		if !ok {
			return nil, fmt.Errorf("review preset %q: review module %s has no implementation", p.Name, m.Ref())
		}
		out = append(out, impl)
	}
	return out, nil
}

// stageModule is a single review stage's implementation.
func stageModule[T any](p ResolvedReviewPreset, stage ReviewStage) (T, error) {
	m := p.Module(stage)
	impl, ok := m.Impl.(T)
	if !ok {
		return impl, fmt.Errorf("review preset %q: review module %s has no implementation", p.Name, m.Ref())
	}
	return impl, nil
}

// planReviewPass runs the review stages a pass starts with, after
// Baseline (widen holds it): Widening, File annotators, then Partition,
// whose groups are the pass's review parts.
func planReviewPass(ctx context.Context, preset ResolvedReviewPreset, widen ReviewWideningInput) (reviewPassPlan, error) {
	in, baseline := widen.ReviewStageInput, widen.Baseline
	plan := reviewPassPlan{Baseline: baseline}
	var err error
	if plan.Widening, plan.WideningReasons, err = widenPass(ctx, preset, widen); err != nil {
		return reviewPassPlan{}, err
	}
	files := ReviewFileInput{ReviewStageInput: in, Baseline: baseline, Widening: plan.Widening, BaselineLayers: widen.BaselineLayers}
	if plan.Files, err = annotatePass(ctx, preset, files); err != nil {
		return reviewPassPlan{}, err
	}
	plan.Groups, err = partitionPass(ctx, preset, ReviewPartitionInput{ReviewStageInput: in, Files: plan.Files})
	return plan, err
}

// widenPass runs the Widening modules and combines what they say, with
// the reason of each module that widened.
func widenPass(ctx context.Context, preset ResolvedReviewPreset, in ReviewWideningInput) (ReviewWidening, []ReviewManifestReason, error) {
	modules, err := stageModules[ReviewWidener](preset, ReviewWideningStage)
	if err != nil {
		return ReviewWidening{}, nil, err
	}
	names := preset.Modules(ReviewWideningStage)
	var widenings []ReviewWidening
	var reasons []ReviewManifestReason
	for i, m := range modules {
		w, err := m.Widen(ctx, in)
		if err != nil {
			return ReviewWidening{}, nil, err
		}
		widenings = append(widenings, w)
		if w.Full {
			reasons = append(reasons, ReviewManifestReason{Module: names[i].Name, Reason: w.Reason})
		}
	}
	return combineReviewWidenings(widenings), reasons, nil
}

// annotatePass lists the pass's files and runs the File annotators on
// them, each with its own options, then combines what they say. A preset
// with none lists no files, unless a Prompt section reads them
// (presetReadsFiles): then every file is classed review.
func annotatePass(ctx context.Context, preset ResolvedReviewPreset, in ReviewFileInput) ([]ReviewFile, error) {
	modules, err := stageModules[ReviewFileAnnotator](preset, ReviewFileAnnotatorsStage)
	if err != nil || (len(modules) == 0 && !presetReadsFiles(preset)) {
		return nil, err
	}
	if in.Files, err = listReviewFiles(ctx, in); err != nil {
		return nil, err
	}
	resolved := preset.Modules(ReviewFileAnnotatorsStage)
	names := make([]string, len(resolved))
	all := make([][]ReviewFileAnnotation, len(modules))
	for i, m := range modules {
		names[i] = resolved[i].Name
		each := in
		each.Files = slices.Clone(in.Files)
		each.Options = resolved[i].Options
		if all[i], err = m.Annotate(ctx, each); err != nil {
			return nil, fmt.Errorf("file annotator %s: %w", names[i], err)
		}
	}
	return combineReviewFiles(in.Files, names, all), nil
}

// partitionPass runs the Partition module, refusing groups the pass
// cannot be split into (*ReviewPartitionError).
func partitionPass(ctx context.Context, preset ResolvedReviewPreset, in ReviewPartitionInput) ([]ReviewGroup, error) {
	module, err := stageModule[ReviewPartitioner](preset, ReviewPartitionStage)
	if err != nil {
		return nil, err
	}
	in.Options = preset.Module(ReviewPartitionStage).Options
	partition, err := module.Partition(ctx, in)
	if err != nil {
		return nil, err
	}
	if why := partitionProblem(partition.Groups, in.Layers); why != "" {
		return nil, &ReviewPartitionError{Preset: preset.Name, Module: preset.Module(ReviewPartitionStage).Name, Why: why}
	}
	return partition.Groups, nil
}

// partitionProblem is why groups cannot split a pass of layers, "" when
// they can. One group is the pass's one reviewer, whatever it names, as
// before parts (legato-v1's names every layer).
func partitionProblem(groups []ReviewGroup, layers []store.HandoffReviewPR) string {
	if len(groups) == 0 {
		return "split the pass into no groups, and a review pass has at least one reviewer"
	}
	if len(groups) == 1 {
		return ""
	}
	held, names := map[int]bool{}, map[string]bool{}
	for _, g := range groups {
		if why := groupProblem(g, layers, names); why != "" {
			return why
		}
		for _, pr := range g.PRs {
			held[pr] = true
		}
	}
	for _, pr := range layers {
		if !held[pr.Number] {
			return fmt.Sprintf("split the pass so that no group holds #%d, and every pull request of a pass is reviewed", pr.Number)
		}
	}
	return ""
}

// groupProblem is why one of several groups cannot be a review part.
func groupProblem(g ReviewGroup, layers []store.HandoffReviewPR, names map[string]bool) string {
	if names[g.Name] {
		return fmt.Sprintf("gave two groups named %q", g.Name)
	}
	names[g.Name] = true
	if len(g.PRs) == 0 {
		return fmt.Sprintf("gave group %q naming no pull request", g.Name)
	}
	for _, pr := range g.PRs {
		if !slices.ContainsFunc(layers, func(l store.HandoffReviewPR) bool { return l.Number == pr }) {
			return fmt.Sprintf("gave group %q naming #%d, which the pass does not review", g.Name, pr)
		}
	}
	return ""
}

// postProcessFindings runs an accepted submission's findings through the
// Finding post-processors, before the verdict is decided, and adds to the
// pass's manifest the findings each left out and the body lines each
// added, which the posts read back. It gives back the findings to post and
// the repeated nits, kept on the pass but never posted (LEG-1101). With no
// module (as legato-v1 has) the findings are given back as they are.
func (s *ReviewPassService) postProcessFindings(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR,
	findings []SubmittedFinding) ([]SubmittedFinding, []ReviewRepeatedFinding, error) {
	preset, err := s.passPreset(ctx, l.TaskID)
	if err != nil {
		return nil, nil, err
	}
	modules, err := stageModules[ReviewFindingPostProcessor](preset, ReviewFindingPostProcessorsStage)
	if err != nil || len(modules) == 0 {
		return findings, nil, err
	}
	in, err := s.findingsInput(ctx, l, loop, pass, prs, findings)
	if err != nil {
		return nil, nil, err
	}
	names := preset.Modules(ReviewFindingPostProcessorsStage)
	options := make([]map[string]any, len(names))
	for i, m := range names {
		options[i] = m.Options
	}
	var dropped []ReviewManifestDrop
	var lines []ReviewManifestBodyLine
	out, err := runReviewFindingPostProcessors(ctx, modules, options, in, func(i int, before []SubmittedFinding, after ReviewFindingsOutput) {
		dropped = append(dropped, droppedFindings(names[i].Name, before, after.Findings)...)
		lines = append(lines, manifestBodyLines(names[i].Name, after.BodyLines)...)
	})
	if err != nil || (len(dropped) == 0 && len(lines) == 0) {
		return out.Findings, out.Repeated, err
	}
	err = s.addToManifest(ctx, *pass, func(m *ReviewPassManifest) {
		m.Dropped = append(m.Dropped, dropped...)
		m.BodyLines = lines // what this submission's post-processors said, not a retry's twice
	})
	// codeeval-ignore lost-errors/log-and-continue: the findings are what the review needs; the manifest records what was dropped and the body lines, and a write it missed loses that record and the lines, never the review
	if err != nil {
		log.Printf("review passes: %s: recording pass %d's post-processors in its manifest: %v", pass.TaskID, pass.Pass, err)
	}
	return out.Findings, out.Repeated, nil
}

// findingsInput is what the pass's Finding post-processors are given: its
// findings, its manifest, and the findings the loop's earlier passes
// posted.
func (s *ReviewPassService) findingsInput(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR,
	findings []SubmittedFinding) (ReviewFindingsInput, error) {
	settings, err := passSettings(*pass, loopSettings(loop, s.config().Defaults))
	if err != nil {
		return ReviewFindingsInput{}, err
	}
	all, err := s.db.ListHandoffReviewFindings(ctx, l.TaskID)
	if err != nil {
		return ReviewFindingsInput{}, err
	}
	_, manifest := passManifestDigest(*pass)
	return ReviewFindingsInput{ReviewStageInput: s.stageInput(l, pass.Pass, prs, settings, pass.Checkout), Findings: findings, Manifest: manifest,
		Earlier: priorPassFindings(all, pass.Pass)}, nil
}

// priorPassFindings are the findings of the passes before pass, as a Finding
// post-processor reads them.
func priorPassFindings(all []store.HandoffReviewFinding, pass int) []ReviewEarlierFinding {
	var out []ReviewEarlierFinding
	for _, f := range all {
		if f.Pass < pass {
			out = append(out, ReviewEarlierFinding{ID: f.ID, Pass: f.Pass, PR: f.PR, Severity: f.Severity, Status: f.Status,
				Path: f.Path, StartLine: f.StartLine, Line: f.Line, Side: f.Side})
		}
	}
	return out
}

// passPublisher is the Publisher of one pass's posts, bound to the pass.
type passPublisher struct {
	module  ReviewPublisherModule
	in      ReviewStageInput
	github  ReviewPostWriter
	capture ReviewCaptureSink
}

// publisher is the pass's Publisher, from the loop's frozen preset.
func (s *ReviewPassService) publisher(ctx context.Context, l ReviewLoop, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR, settings ReviewPassSettings) (passPublisher, error) {
	preset, err := s.passPreset(ctx, l.TaskID)
	if err != nil {
		return passPublisher{}, err
	}
	module, err := stageModule[ReviewPublisherModule](preset, ReviewPublisherStage)
	if err != nil {
		return passPublisher{}, err
	}
	if _, trial := TrialReviewRun(l.Repo); trial {
		// A pure trial's reviews are captured, never posted: the capture
		// Publisher stands in for the preset's, which stays the preset the
		// loop froze and the trial reports (LEG-1088).
		module = captureReviewPublisher{}
	}
	return passPublisher{module: module, in: s.stageInput(l, pass.Pass, prs, settings, pass.Checkout), github: s.github(ctx, l.Repo),
		capture: s.captureSink(ctx, l)}, nil
}

func (p passPublisher) publish(ctx context.Context, post ReviewPost) (PostedReview, error) {
	return p.module.Publish(ctx, ReviewPublishInput{ReviewStageInput: p.in, Post: post, GitHub: p.github, Capture: p.capture})
}

func (p passPublisher) find(ctx context.Context, post ReviewPost) (PostedReview, bool, error) {
	return p.module.Find(ctx, ReviewPublishInput{ReviewStageInput: p.in, Post: post, GitHub: p.github, Capture: p.capture})
}
