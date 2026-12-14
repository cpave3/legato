package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// reviewStageFixture is one input for every review stage, which the
// determinism harness gives each module of that stage.
type reviewStageFixture struct {
	Skip       ReviewSkipInput
	Baseline   ReviewBaselineInput
	Widening   ReviewWideningInput
	Files      ReviewFileInput
	Partition  ReviewPartitionInput
	Prompt     ReviewPromptInput
	Runner     ReviewRunnerInput
	Submission ReviewSubmissionInput
	Findings   ReviewFindingsInput
	Publish    ReviewPublishInput
}

// reviewDeterminismFixture is the fixture the built-in modules are held to.
// Modules that read more (the checkout, the task) fill it in as they come
// (LEG-1067 to LEG-1070).
func reviewDeterminismFixture() reviewStageFixture {
	base := ReviewStageInput{
		Loop:     ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets", AuthorTaskID: "author-1"},
		Pass:     2,
		Settings: ReviewPassSettings{Agent: "claude-code"},
		Dir:      "/nowhere",
	}
	return reviewStageFixture{
		Skip:       reviewSkipFixture(base),
		Baseline:   reviewBaselineFixture(base),
		Widening:   reviewWideningFixture(base),
		Files:      reviewFilesFixture(base),
		Partition:  reviewPartitionFixture(base),
		Prompt:     reviewPromptFixture(base),
		Runner:     ReviewRunnerInput{ReviewStageInput: base, Group: ReviewGroup{Name: "all"}, Brief: "# Review pass 2\n"},
		Submission: submissionFixture(),
		Findings:   reviewFindingsFixture(base),
		Publish:    ReviewPublishInput{ReviewStageInput: base},
	}
}

// reviewPartitionFixture is a pass of two layers whose files are in six
// directories and the root, one of them only skimmed, past
// directory-groups' default of four groups (LEG-1099).
func reviewPartitionFixture(base ReviewStageInput) ReviewPartitionInput {
	files := append(dirFiles(12, "web/a.ts", "api/a.go", "README.md", "cli/main.go", "vendor/x.lock"), dirFiles(13, "docs/x.md", "api/b.go", "site/i.md")...)
	return ReviewPartitionInput{ReviewStageInput: withLayers(base, 12, 13), Files: files}
}

// reviewFindingsFixture is a later pass whose manifest lists files in two
// layers, some skimmed, for coverage-line to count (LEG-1084), and earlier
// findings for repeat-nit to compare with, with a repeated nit counted
// (LEG-1101).
func reviewFindingsFixture(base ReviewStageInput) ReviewFindingsInput {
	return ReviewFindingsInput{ReviewStageInput: base, Findings: []SubmittedFinding{{PR: 12, Severity: "nit", Title: "Name it"},
		{PR: 12, Severity: "nit", Title: "Again", Place: &ReviewPlace{Path: "pkg/b.go", StartLine: 10, Line: 20}},
		{PR: 12, Severity: "blocking", Title: "Bug", Place: &ReviewPlace{Path: "pkg/b.go", StartLine: 10, Line: 20}}},
		Earlier: []ReviewEarlierFinding{
			{ID: "f-1", Pass: 1, PR: 12, Severity: "nit", Status: "open", Path: "pkg/b.go", StartLine: 12, Line: 20, Side: "RIGHT"},
			{ID: "f-2", Pass: 1, PR: 12, Severity: "blocking", Status: "resolved", Path: "pkg/b.go", StartLine: 10, Line: 20, Side: "RIGHT"},
		},
		Repeated: []ReviewRepeatedFinding{{Finding: SubmittedFinding{PR: 13, Severity: "nit", Title: "Before"}, Repeats: "f-0"}},
		Manifest: &ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 1}, Files: []ReviewManifestFile{
			{PR: 13, Path: "pkg/a.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{}},
			{PR: 12, Path: "go.sum", Class: ReviewFileClassSkim, Tags: []string{"lockfile"}},
			{PR: 12, Path: "logo.png", Class: ReviewFileClassSkim, Tags: []string{"binary"}},
			{PR: 12, Path: "pkg/b.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{}},
		}}}
}

// reviewBaselineFixture is a later pass with fingerprints to compare with
// its baseline pass's: an edited file, a new one, a gone one and one only
// rebased, over map iteration (LEG-1097).
func reviewBaselineFixture(base ReviewStageInput) ReviewBaselineInput {
	in := fingerprintsBaselineFixture()
	layers := in.Layers
	in.ReviewStageInput = base
	in.Layers = layers
	in.Pass = 3
	return in
}

// reviewFilesFixture is a File annotators input with something for every
// built-in annotator to say: a lockfile, a binary, a generated file by
// .gitattributes, a migration, a large file and a plain one, in two
// layers.
func reviewFilesFixture(base ReviewStageInput) ReviewFileInput {
	base.Checkout = attrCheckout{root: "gen/** linguist-generated\n*.bin -diff\n"}
	return ReviewFileInput{ReviewStageInput: base, Baseline: ReviewBaseline{Pass: 1}, Files: []ReviewFile{
		{PR: 12, Path: "go.sum", Status: ReviewFileModified, Added: 3, Deleted: 1},
		{PR: 12, Path: "logo.png", Status: ReviewFileAdded, Binary: true},
		{PR: 12, Path: "gen/api.go", Status: ReviewFileAdded, Added: 40},
		{PR: 13, Path: "migrations/2_b.sql", Status: ReviewFileAdded, Added: 9, ChangedSinceBaseline: true},
		{PR: 13, Path: "pkg/big.go", Status: ReviewFileModified, Added: 900, Deleted: 12, ChangedSinceBaseline: true},
		{PR: 13, Path: "pkg/small.go", Status: ReviewFileDeleted, Deleted: 4},
	}}
}

// reviewWideningFixture is a later pass whose skill changed and whose
// second layer was retargeted since its baseline (LEG-1082).
func reviewWideningFixture(base ReviewStageInput) ReviewWideningInput {
	was := ReviewConfigFingerprint{PresetDigest: "sha256:p", Agent: "claude-code", Skill: "review", SkillHash: "sha256:s1"}
	now := was
	now.SkillHash = "sha256:s2"
	base.Layers = []store.HandoffReviewPR{{Number: 7, Base: "main", BaseSHA: "m2"}, {Number: 8, Base: "main"}}
	return ReviewWideningInput{ReviewStageInput: base, Baseline: ReviewBaseline{Pass: 1},
		BaselineLayers: []store.HandoffReviewPR{{Number: 7, Base: "main", BaseSHA: "m1"}, {Number: 8, Base: "widgets"}},
		Fingerprint:    now, BaselineFingerprint: &was}
}

// reviewSkipFixture is an approved stack of two whose layers both moved:
// one only rebased, the other changed a patch.
func reviewSkipFixture(base ReviewStageInput) ReviewSkipInput {
	var queries []RebaseQuery
	in := rebaseSkipInput(map[string]RebaseComparison{"a1": {Same: true}, "b1": {Why: "a patch changed", RangeDiff: "1: a ! 1: b"}}, &queries)
	checkout := in.Checkout
	in.ReviewStageInput = base
	in.Checkout = checkout
	return in
}

// reviewPromptFixture is a later pass's Prompt input with something for
// every legato-v1 section to write: two layers, a run's card, comments,
// an answered finding and two rebases.
func reviewPromptFixture(base ReviewStageInput) ReviewPromptInput {
	base.Layers = []store.HandoffReviewPR{
		{Number: 7, Title: "Add widgets", Branch: "widgets", Base: "main", HeadSHA: "aaa", Body: "Adds them."},
		{Number: 8, Title: "Use widgets", Branch: "use", Base: "widgets", HeadSHA: "bbb", HeadRepo: "fork/widgets", LocalBranch: "use"},
	}
	base.Settings.Skill = "review"
	return ReviewPromptInput{
		ReviewStageInput: base,
		Group:            ReviewGroup{Name: "all"},
		Baseline:         ReviewBaseline{Pass: 1},
		Rebases: map[int]RebaseComparison{
			8: {Why: "a patch changed", RangeDiff: "1: abc ! 1: def"},
			7: {Same: true},
		},
		Task:    &store.Task{ID: "loop-1", Title: "Review run wr-1"},
		Card:    &store.Task{ID: "card-1", Title: "Widgets", DescriptionMD: "Make widgets."},
		Run:     "wr-1",
		Subject: "a pull request on GitHub",
		// For the scope-manifest and size-tier sections (LEG-1083): a
		// skimmed lockfile, a large file and one unchanged since pass 1.
		Files: []ReviewFile{
			{PR: 7, Path: "go.sum", Status: ReviewFileModified, Added: 3, Deleted: 1, ChangedSinceBaseline: true, Class: ReviewFileClassSkim, Tags: []string{"lockfile"}, Reasons: []string{"skim-builtin: lockfile (go.sum)"}},
			{PR: 7, Path: "pkg/big.go", Status: ReviewFileModified, Added: 900, Deleted: 12, ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{"large"}, Reasons: []string{}},
			{PR: 8, Path: "pkg/small.go", Status: ReviewFileDeleted, Deleted: 4, Class: ReviewFileClassReview, Tags: []string{}, Reasons: []string{}},
		},
		Earlier: ReviewEarlier{
			Heads:    []store.HandoffReviewPR{{Number: 7, HeadSHA: "a0"}, {Number: 8, HeadSHA: "b0"}},
			Comments: []store.HandoffReviewItem{{PR: 7, Title: "Typo", Body: "In the README.", Answer: "fixed", AnswerNote: "done"}},
			Open: []ReviewOpenFinding{{HandoffReviewFinding: store.HandoffReviewFinding{ID: "f-1", PR: 8, Title: "Leaks", Path: "a.go", Line: 3},
				Answer: "disagree: it is closed"}},
		},
	}
}

// reviewStageRuns calls a module's method for its review stage, on that
// stage's fixture. It dispatches on the module's review stage, not its Go
// type, since one type may serve two stages (since-last-pass does).
var reviewStageRuns = map[ReviewStage]func(context.Context, any, reviewStageFixture) (any, error){
	ReviewSkipStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewSkipper).Skip(ctx, f.Skip)
	},
	ReviewBaselineStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewBaseliner).Baseline(ctx, f.Baseline)
	},
	ReviewWideningStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewWidener).Widen(ctx, f.Widening)
	},
	ReviewFileAnnotatorsStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewFileAnnotator).Annotate(ctx, f.Files)
	},
	ReviewPartitionStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewPartitioner).Partition(ctx, f.Partition)
	},
	ReviewPromptSectionsStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewPromptSection).Section(ctx, f.Prompt)
	},
	ReviewerRunnerStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewerRunner).StartReviewer(ctx, f.Runner)
	},
	ReviewSubmissionRulesStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewSubmissionRule).Check(ctx, f.Submission)
	},
	ReviewFindingPostProcessorsStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewFindingPostProcessor).Process(ctx, f.Findings)
	},
	ReviewPublisherStage: func(ctx context.Context, impl any, f reviewStageFixture) (any, error) {
		return impl.(ReviewPublisherModule).Publish(ctx, f.Publish)
	},
}

// runReviewModuleOnce runs a module on its review stage's fixture and gives
// its output, error included, as bytes. The registry has already checked
// that the module serves its stage.
func runReviewModuleOnce(ctx context.Context, m ReviewModule, f reviewStageFixture) ([]byte, error) {
	run, ok := reviewStageRuns[m.Stage]
	if !ok {
		return nil, fmt.Errorf("%s: no review stage %q", m.Ref(), m.Stage)
	}
	out, err := run(ctx, m.Impl, f)
	b, merr := json.Marshal(struct {
		Out any    `json:"out"`
		Err string `json:"err,omitempty"`
	}{out, errText(err)})
	return b, merr
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// reviewReporter is the part of *testing.T the harness reports through.
type reviewReporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// checkReviewModulesDeterministic runs every module declared deterministic
// twice on one fixture and reports any whose two outputs differ by a byte.
// A stub (no Impl) is skipped. It gives the modules it ran.
func checkReviewModulesDeterministic(t reviewReporter, modules []ReviewModule, f reviewStageFixture) []ReviewModuleRef {
	t.Helper()
	ctx := context.Background()
	var ran []ReviewModuleRef
	for _, m := range modules {
		if !m.Deterministic || m.Impl == nil {
			continue
		}
		first, err := runReviewModuleOnce(ctx, m, f)
		if err != nil {
			t.Errorf("%s: %v", m.Ref(), err)
			continue
		}
		second, err := runReviewModuleOnce(ctx, m, f)
		if err != nil {
			t.Errorf("%s: %v", m.Ref(), err)
			continue
		}
		if string(first) != string(second) {
			t.Errorf("%s is declared deterministic but gave\n%s\nthen\n%s", m.Ref(), first, second)
		}
		ran = append(ran, m.Ref())
	}
	return ran
}

func TestEveryDeterministicBuiltInReviewModuleGivesTheSameOutputTwice(t *testing.T) {
	t.Parallel()
	checkReviewModulesDeterministic(t, BuiltinReviewModules().Modules(), reviewDeterminismFixture())
}

// countingSection is a Prompt section that says how often it ran: not
// deterministic, whatever it declares.
type countingSection struct{ n *int }

func (c countingSection) Section(context.Context, ReviewPromptInput) (string, error) {
	*c.n++
	return fmt.Sprintf("run %d\n", *c.n), nil
}

// recordingReporter keeps what the harness reported.
type recordingReporter struct{ errors []string }

func (r *recordingReporter) Helper() {}
func (r *recordingReporter) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestTheDeterminismHarnessCatchesAModuleThatGivesTwoOutputs(t *testing.T) {
	t.Parallel()
	n := 0
	modules := []ReviewModule{
		{Stage: ReviewPromptSectionsStage, Name: "counting", Version: 1, Deterministic: true, Impl: countingSection{&n}},
		{Stage: ReviewBaselineStage, Name: "fixed", Version: 1, Deterministic: true, Impl: fixedReviewBaseline{}},
		{Stage: ReviewPromptSectionsStage, Name: "undeclared", Version: 1, Impl: countingSection{&n}},
		{Stage: ReviewPromptSectionsStage, Name: "stub", Version: 1, Deterministic: true},
	}
	var r recordingReporter
	ran := checkReviewModulesDeterministic(&r, modules, reviewDeterminismFixture())
	if len(r.errors) != 1 || !strings.Contains(r.errors[0], "prompt-sections/counting") {
		t.Fatalf("reported %q", r.errors)
	}
	if len(ran) != 2 || ran[1].Name != "fixed" {
		t.Fatalf("ran %v", ran)
	}
}

// withLayers is the stage input with pull requests of those numbers.
func withLayers(in ReviewStageInput, numbers ...int) ReviewStageInput {
	for _, n := range numbers {
		in.Layers = append(in.Layers, store.HandoffReviewPR{Number: n, HeadSHA: fmt.Sprintf("sha%d", n)})
	}
	return in
}

// checkFingerprintsDeterministic fingerprints one pin twice, as a pass
// records them (LEG-1096), and reports any difference: the same pins give
// the same IDs.
func checkFingerprintsDeterministic(t reviewReporter, fp ReviewFingerprinter, dir, base, head string) {
	t.Helper()
	ctx := context.Background()
	first, err := fp.Fingerprints(ctx, dir, base, head)
	if err != nil {
		t.Errorf("fingerprints: %v", err)
		return
	}
	second, err := fp.Fingerprints(ctx, dir, base, head)
	if err != nil {
		t.Errorf("fingerprints: %v", err)
		return
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) || len(first) == 0 {
		t.Errorf("the same pins gave\n%s\nthen\n%s", a, b)
	}
}

func TestTheSamePinsGiveTheSameFingerprints(t *testing.T) {
	t.Parallel()
	r := newFingerprintRepo(t)
	c := GitReviewCheckout{}
	base, err := c.MergeBase(context.Background(), r.dir, r.main, "main", r.head)
	if err != nil {
		t.Fatal(err)
	}
	checkFingerprintsDeterministic(t, c, r.dir, base, r.head)
}
