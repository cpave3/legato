package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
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
		Skip:       ReviewSkipInput{ReviewStageInput: base},
		Baseline:   ReviewBaselineInput{ReviewStageInput: base},
		Widening:   ReviewWideningInput{ReviewStageInput: base, Baseline: ReviewBaseline{Pass: 1}},
		Files:      ReviewFileInput{ReviewStageInput: base, Baseline: ReviewBaseline{Pass: 1}},
		Partition:  ReviewPartitionInput{ReviewStageInput: base},
		Prompt:     ReviewPromptInput{ReviewStageInput: base, Group: ReviewGroup{Name: "all"}, Baseline: ReviewBaseline{Pass: 1}},
		Runner:     ReviewRunnerInput{ReviewStageInput: base, Group: ReviewGroup{Name: "all"}, Brief: "# Review pass 2\n"},
		Submission: ReviewSubmissionInput{ReviewStageInput: base, Baseline: ReviewBaseline{Pass: 1}},
		Findings:   ReviewFindingsInput{ReviewStageInput: base},
		Publish:    ReviewPublishInput{ReviewStageInput: base},
	}
}

// runReviewModuleOnce runs a module on its review stage's fixture and gives
// its output, error included, as bytes.
func runReviewModuleOnce(ctx context.Context, m ReviewModule, f reviewStageFixture) ([]byte, error) {
	var out any
	var err error
	switch impl := m.Impl.(type) {
	case ReviewSkipper:
		out, err = impl.Skip(ctx, f.Skip)
	case ReviewBaseliner:
		out, err = impl.Baseline(ctx, f.Baseline)
	case ReviewWidener:
		out, err = impl.Widen(ctx, f.Widening)
	case ReviewFileAnnotator:
		out, err = impl.Annotate(ctx, f.Files)
	case ReviewPartitioner:
		out, err = impl.Partition(ctx, f.Partition)
	case ReviewPromptSection:
		out, err = impl.Section(ctx, f.Prompt)
	case ReviewerRunner:
		out, err = impl.StartReviewer(ctx, f.Runner)
	case ReviewSubmissionRule:
		out, err = impl.Problems(ctx, f.Submission)
	case ReviewFindingPostProcessor:
		out, err = impl.Process(ctx, f.Findings)
	case ReviewPublisherModule:
		out, err = impl.Publish(ctx, f.Publish)
	default:
		return nil, fmt.Errorf("%T is no review module", m.Impl)
	}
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
