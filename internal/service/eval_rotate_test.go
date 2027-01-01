package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// Rotate (LEG-925, spec LEG-905 § Variants and rotate): each top-level
// real run of a rotate eval's workflow takes the variant with the fewest
// trials, baseline included, picked and written in one store transaction;
// a latched rule or a meter over the ceiling forces the baseline; a variant
// whose tool fails the doctor check is skipped with its reason.

const rotateEval = `name: morning
kind: live
subject: { workflow: morning, step: post }
mode: rotate
variants: VARIANTS
BUDGET
scorers:
  - { name: posted, kind: check, at: run, type: pass, check: { field: "steps.post.effects[0].payload.text", empty: false } }
`

// lockedStepExecutor records the steps it starts, safe to share between
// runs started at once.
type lockedStepExecutor struct {
	typeName string
	db       *store.Store
	mu       sync.Mutex
	starts   []ResolvedWorkflowStep
	// linked is each run's trial as its first step saw it: rotate writes
	// and links the trial before the run's first step (LEG-924 marks it
	// mixed from there).
	linked map[string]store.EvalTrial
}

func (e *lockedStepExecutor) Type() string { return e.typeName }
func (e *lockedStepExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.starts = append(e.starts, step)
	if e.db != nil {
		if trial, err := e.db.EvalTrialOfRun(ctx, step.RunID); err == nil {
			if e.linked == nil {
				e.linked = map[string]store.EvalTrial{}
			}
			e.linked[step.RunID] = trial
		}
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{"message_id": "m1"}}, nil
}
func (e *lockedStepExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// variantOfRun is the variant the step of a run started with: its name, ""
// for none.
func (e *lockedStepExecutor) variantOfRun(runID string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, step := range e.starts {
		if step.RunID == runID {
			// The baseline is bound to the steps it governs (LEG-924, so
			// their spawns count as its) but changes nothing at spawn.
			if step.Variant == nil || step.Variant.Variant.IsBaseline() {
				return "", true
			}
			return step.Variant.Variant.Name, true
		}
	}
	return "", false
}

type rotateFixture struct {
	db         *store.Store
	chat       *lockedStepExecutor
	definition *workflowengine.Definition
	evals      string
	doctor     *fakeToolDoctor
	quota      *fakeQuota
	services   []*WorkflowService
}

// newRotateFixture is a store with processes workflow services on it, each
// with its own rotate listener (as each Legato process has), and a rotate
// eval with the variants and budget given.
func newRotateFixture(t *testing.T, variants, budget string, processes int) *rotateFixture {
	t.Helper()
	chat := &lockedStepExecutor{typeName: ChatSendStepType}
	first, db := controlService(t, chat)
	chat.db = db
	f := &rotateFixture{db: db, chat: chat, evals: t.TempDir(), doctor: &fakeToolDoctor{}, quota: &fakeQuota{}}
	f.definition = parseControlWorkflow(t, shadowedWorkflow)
	text := strings.Replace(strings.Replace(rotateEval, "VARIANTS", variants, 1), "BUDGET", budget, 1)
	if err := os.WriteFile(filepath.Join(f.evals, "morning.eval.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	budgets := NewEvalBudgets(db, EvalBudgetOptions{Quota: f.quota})
	availability := NewEvalAvailability(EvalAvailabilityOptions{Config: rotateConfig, Tools: rotateTools, Doctor: f.doctor})
	for i := 0; i < processes; i++ {
		workflows := first
		if i > 0 {
			workflows = NewWorkflowService(db, []WorkflowExecutor{chat})
		}
		workflows.OnRunCreated(NewEvalRotate(db, EvalRotateOptions{
			Evals: func(context.Context) []workflowengine.LoadedEval {
				return workflowengine.LoadEvals(workflowengine.EvalLoad{
					Folders:   []workflowengine.Folder{{ID: workflowengine.XDGEvalFolder, Path: f.evals}},
					Workflows: []*workflowengine.Definition{f.definition},
				})
			},
			Available: availability.Variant,
			Hold:      budgets.RotateCheck(),
		}))
		f.services = append(f.services, workflows)
	}
	return f
}

func rotateConfig() (*config.Config, error) {
	return &config.Config{
		Adapters: map[string]config.AdapterConfig{"claude-code": {Tiers: map[string]config.TierConfig{"big": {}}}},
		Usage:    config.UsageConfig{Profiles: []config.UsageProfile{{Name: "Fallback", Agent: "chimera"}, {Name: "Thrifty", Agent: "codex"}}},
	}, nil
}

func rotateTools() []string { return []string{"chimera", "claude-code", "codex"} }

// fakeToolDoctor is the doctor as tests set it: each tool's checks.
type fakeToolDoctor struct {
	mu     sync.Mutex
	checks map[string][]DoctorCheck
	asked  []string
}

func (d *fakeToolDoctor) CheckAgentTool(_ context.Context, tool string) ([]DoctorCheck, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, tool)
	checks, ok := d.checks[tool]
	if !ok {
		return []DoctorCheck{{ID: tool, Result: DoctorOK}, {ID: tool + ".auth", Result: DoctorOK}}, true
	}
	return checks, true
}

func (d *fakeToolDoctor) set(tool string, checks ...DoctorCheck) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.checks == nil {
		d.checks = map[string][]DoctorCheck{}
	}
	d.checks[tool] = checks
}

// start starts one real run of the subject, by hand, in process i.
func (f *rotateFixture) start(t *testing.T, i int) *store.WorkflowRunView {
	t.Helper()
	view, err := f.services[i].Start(context.Background(), f.definition, map[string]string{"at": "today"})
	if err != nil {
		t.Error(err)
		return nil
	}
	return view
}

func (f *rotateFixture) trials(t *testing.T) []store.EvalTrial {
	t.Helper()
	trials, err := ListEvalTrials(context.Background(), f.db, "morning", 0)
	if err != nil {
		t.Fatal(err)
	}
	return trials
}

// trialOf is the rotate trial whose run it is.
func (f *rotateFixture) trialOf(t *testing.T, runID string) store.EvalTrial {
	t.Helper()
	trial, err := f.db.EvalTrialOfRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("run %s has no trial: %v", runID, err)
	}
	return trial
}

// AC 27: each real run gets a trial with the variant of fewest trials,
// ties in list order, the baseline included, and the run's subject step
// runs under it.
func TestRotateGivesEachRealRunTheVariantWithFewestTrials(t *testing.T) {
	t.Parallel()
	f := newRotateFixture(t, `[{ name: baseline }, { name: fallback, profile: Fallback }]`, "", 1)
	var got []string
	for range 3 {
		run := f.start(t, 0)
		trial := f.trialOf(t, run.Run.ID)
		if trial.Mode != store.EvalTrialRotate || trial.Status != store.EvalTrialApplied || trial.Reason != "" {
			t.Fatalf("trial = %+v", trial)
		}
		bound, err := RunVariantOf(context.Background(), f.db, run.Run.ID)
		if err != nil || bound == nil || bound.Variant.Name != trial.VariantName || bound.Eval != "morning" {
			t.Fatalf("run's variant = %+v, %v; trial's %s", bound, err, trial.VariantName)
		}
		applied, ok := f.chat.variantOfRun(run.Run.ID)
		want := trial.VariantName
		if want == "baseline" {
			want = "" // the baseline changes nothing at spawn
		}
		if !ok || applied != want {
			t.Fatalf("the subject step ran under %q (%v), want %q", applied, ok, want)
		}
		f.chat.mu.Lock()
		linked, ok := f.chat.linked[run.Run.ID]
		f.chat.mu.Unlock()
		if !ok || linked.ID != trial.ID || linked.Status != store.EvalTrialApplied {
			t.Fatalf("at the first step the run's trial was %+v (%v), want %s applied", linked, ok, trial.ID)
		}
		if run.Run.DefinitionDigest == "" || run.Run.TrialMode != "" {
			t.Fatalf("a rotate run is a real run: %+v", run.Run)
		}
		got = append(got, trial.VariantName)
	}
	if strings.Join(got, ",") != "baseline,fallback,baseline" {
		t.Fatalf("variants = %v", got)
	}
}

// AC 27: runs started at once, in two processes on one store, never take
// the same slot by mistake: a trial in flight holds its variant's place.
func TestRunsStartedAtOnceNeverTakeTheSameSlot(t *testing.T) {
	t.Parallel()
	f := newRotateFixture(t, `[{ name: baseline }, { name: fallback, profile: Fallback }, { name: thrifty, profile: Thrifty }]`, "", 2)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.start(t, i%2)
		}()
	}
	wg.Wait()
	counts := map[string]int{}
	for _, trial := range f.trials(t) {
		if trial.Status != store.EvalTrialApplied || trial.RunID == nil {
			t.Fatalf("trial = %+v", trial)
		}
		counts[trial.VariantName]++
	}
	if counts["baseline"] != 2 || counts["fallback"] != 2 || counts["thrifty"] != 2 {
		t.Fatalf("variants = %v, want two each", counts)
	}
}

// AC 28: while a usage rule on the picked variant's meter is latched, or
// the meter is over meter_ceiling, the run takes the baseline with the
// reason recorded. The eval's own caps never hold a rotate run back: it
// adds no runs.
func TestAHeldVariantMakesRotateTakeTheBaseline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		meters []EvalMeter
		want   string
	}{
		{name: "latched", meters: []EvalMeter{{Meter: "m.weekly", Read: true, Percent: 5, Latched: "save weekly"}}, want: EvalSkipRuleLatched},
		{name: "over the ceiling", meters: []EvalMeter{{Meter: "m.five_hour", Read: true, Percent: 75}}, want: EvalSkipMeterCeiling},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newRotateFixture(t, `[{ name: fallback, profile: Fallback }, { name: baseline }]`, "budget: { meter_ceiling: 70, trials_per_day: 1 }", 1)
			f.quota.set(EvalDraw{Profile: "Fallback"}, tc.meters...)
			for range 2 {
				run := f.start(t, 0)
				trial := f.trialOf(t, run.Run.ID)
				if trial.VariantName != "baseline" || trial.Status != store.EvalTrialApplied || !strings.HasPrefix(trial.Reason, tc.want) {
					t.Fatalf("trial = %s %s %q, want the baseline for %s", trial.VariantName, trial.Status, trial.Reason, tc.want)
				}
				if applied, _ := f.chat.variantOfRun(run.Run.ID); applied != "" {
					t.Fatalf("the step ran under %q, want the baseline", applied)
				}
			}
			// Once released, fallback (with no trials) is next.
			f.quota.set(EvalDraw{Profile: "Fallback"})
			if trial := f.trialOf(t, f.start(t, 0).Run.ID); trial.VariantName != "fallback" || trial.Reason != "" {
				t.Fatalf("released: trial = %+v", trial)
			}
		})
	}
}

// AC 30: a variant whose tool fails the doctor check is skipped with its
// reason, and the run takes the next variant.
func TestRotateSkipsAVariantWhoseToolFailsTheDoctor(t *testing.T) {
	t.Parallel()
	f := newRotateFixture(t, `[{ name: fallback, profile: Fallback }, { name: baseline }]`, "", 1)
	f.doctor.set("chimera", DoctorCheck{ID: "chimera", Result: DoctorMissing, Detail: "chimera not found on Legato's PATH"})
	run := f.start(t, 0)
	if trial := f.trialOf(t, run.Run.ID); trial.VariantName != "baseline" || trial.Status != store.EvalTrialApplied {
		t.Fatalf("trial = %+v, want the baseline", trial)
	}
	var skipped []store.EvalTrial
	for _, trial := range f.trials(t) {
		if trial.Status == store.EvalTrialSkipped {
			skipped = append(skipped, trial)
		}
	}
	if len(skipped) != 1 || skipped[0].VariantName != "fallback" || skipped[0].RunID != nil || skipped[0].PrimaryRunID != run.Run.ID ||
		!strings.HasPrefix(skipped[0].Reason, EvalSkipNotInstalled) {
		t.Fatalf("skipped = %+v", skipped)
	}
}

// AC 30, for shadows: the availability preflight is a pre-start check.
func TestAShadowWhoseToolFailsTheDoctorIsSkipped(t *testing.T) {
	t.Parallel()
	doctor := &fakeToolDoctor{}
	doctor.set("chimera", DoctorCheck{ID: "chimera", Result: DoctorOK}, DoctorCheck{ID: "chimera.auth", Result: DoctorNotSignedIn, Detail: "no provider key"})
	f := newShadowStartFixtureWith(t, true, func(*shadowStartFixture) []EvalTrialCheck {
		return []EvalTrialCheck{NewEvalAvailability(EvalAvailabilityOptions{Config: rotateConfig, Tools: rotateTools, Doctor: doctor}).Check()}
	})
	f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	if trial := f.only(t); trial.Status != store.EvalTrialSkipped || !strings.HasPrefix(trial.Reason, EvalSkipNotSignedIn) {
		t.Fatalf("trial = %s %q, want skipped not signed in", trial.Status, trial.Reason)
	}
}

// The preflight's reasons, from the configuration and the doctor.
func TestTheAvailabilityPreflightSaysWhyAVariantCannotRun(t *testing.T) {
	t.Parallel()
	doctor := &fakeToolDoctor{}
	doctor.set("codex", DoctorCheck{ID: "codex", Result: DoctorFailed, Detail: "did not answer"}, DoctorCheck{ID: "codex.auth", Result: DoctorSkipped})
	doctor.set("chimera", DoctorCheck{ID: "chimera", Result: DoctorOK}, DoctorCheck{ID: "chimera.auth", Result: DoctorNotSignedIn})
	a := NewEvalAvailability(EvalAvailabilityOptions{Config: rotateConfig, Tools: rotateTools, Doctor: doctor})
	for _, tc := range []struct {
		variant workflowengine.Variant
		want    string
	}{
		{workflowengine.Variant{Name: "baseline"}, ""},
		{workflowengine.Variant{Name: "big", Agent: "claude-code", Tier: "big"}, ""},
		{workflowengine.Variant{Name: "huge", Agent: "claude-code", Tier: "huge"}, EvalSkipUnknownTier},
		{workflowengine.Variant{Name: "other", Agent: "gemini", Tier: "big"}, EvalSkipNotConfigured},
		{workflowengine.Variant{Name: "gone", Profile: "Gone"}, EvalSkipNotConfigured},
		{workflowengine.Variant{Name: "thrifty", Profile: "Thrifty"}, EvalSkipNotInstalled},
		{workflowengine.Variant{Name: "fallback", Profile: "Fallback"}, EvalSkipNotSignedIn},
	} {
		got, err := a.Variant(context.Background(), tc.variant)
		if err != nil {
			t.Fatalf("%s: %v", tc.variant.Name, err)
		}
		code, _, _ := strings.Cut(got, ":")
		if code != tc.want {
			t.Errorf("%s: %q, want %q", tc.variant.Name, got, tc.want)
		}
	}
	// A configuration that cannot be read tells nothing: an error, which
	// fails the trial closed.
	broken := NewEvalAvailability(EvalAvailabilityOptions{Config: func() (*config.Config, error) { return nil, fmt.Errorf("unreadable") }, Doctor: doctor})
	if _, err := broken.Variant(context.Background(), workflowengine.Variant{Name: "x", Profile: "Fallback"}); err == nil {
		t.Fatal("an unreadable configuration let the variant through")
	}
}

// A review-loop variant that names no tool runs the default reviewer's
// (LEG-1086): a preset alone has nothing more to check, and a tier is the
// reviewer tool's.
func TestTheAvailabilityPreflightChecksAReviewVariantAgainstTheDefaultReviewer(t *testing.T) {
	t.Parallel()
	doctor := &fakeToolDoctor{}
	doctor.set("claude-code", DoctorCheck{ID: "claude-code", Result: DoctorOK})
	withReviewer := func(agent string) func() (*config.Config, error) {
		return func() (*config.Config, error) {
			cfg, _ := rotateConfig()
			cfg.ReviewPasses.Reviewer.Agent = agent
			return cfg, nil
		}
	}
	a := NewEvalAvailability(EvalAvailabilityOptions{Config: withReviewer("claude-code"), Tools: rotateTools, Doctor: doctor})
	for _, tc := range []struct {
		variant workflowengine.Variant
		want    string
	}{
		{workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"}, ""},
		{workflowengine.Variant{Name: "scoped-big", ReviewPreset: "scoped", Tier: "big"}, ""},
		{workflowengine.Variant{Name: "scoped-huge", ReviewPreset: "scoped", Tier: "huge"}, EvalSkipUnknownTier},
	} {
		got, err := a.Variant(context.Background(), tc.variant)
		if err != nil {
			t.Fatalf("%s: %v", tc.variant.Name, err)
		}
		if code, _, _ := strings.Cut(got, ":"); code != tc.want {
			t.Errorf("%s: %q, want %q", tc.variant.Name, got, tc.want)
		}
	}
	none := NewEvalAvailability(EvalAvailabilityOptions{Config: withReviewer(""), Tools: rotateTools, Doctor: doctor})
	if got, err := none.Variant(context.Background(), workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"}); err != nil || got != "" {
		t.Fatalf("a preset with no default reviewer: %q, %v", got, err)
	}
}

func TestUnsupportedSessionControlIsNeverIgnored(t *testing.T) {
	v := workflowengine.Variant{Name: "unsupported", Agent: "other", Session: &evalsession.Plan{}}
	a := NewEvalAvailability(EvalAvailabilityOptions{Config: rotateConfig})
	if reason, err := a.Variant(t.Context(), v); err != nil || !strings.Contains(reason, "does not support controlled sessions") {
		t.Fatalf("%s %v", reason, err)
	}
}
