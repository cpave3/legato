package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The EGM additions to refine (LEG-765): the spec template, critic lenses,
// the paraphrase, the author's contests and declines, and later rounds that
// judge what changed.

const refineParaphrase = "## What this proposes\n\nA row store in SQLite.\n\n## How the existing system works, per this document\n\nRows are kept in memory today.\n"

// critic is the round's critic of a lens: the newest started for it.
func (f *refineFixture) critic(lens string) refineSpawn {
	f.t.Helper()
	critics := f.agents.critics()
	for i := len(critics) - 1; i >= 0; i-- {
		if critics[i].opts.ExtraEnv["LEGATO_REFINE_LENS"] == lens {
			return critics[i]
		}
	}
	f.t.Fatalf("no critic of the lens %s", lens)
	return refineSpawn{}
}

func refuses(t *testing.T, err error, says string) {
	t.Helper()
	var refused *WorkflowCompletionRefused
	if !errors.As(err, &refused) || refused.Accepted || !strings.Contains(refused.Reason, says) {
		t.Fatalf("%v, want it refused for %q", err, says)
	}
}

// A new author drafts to the bundled EGM template by default.
func TestANewAuthorDraftsToTheEGMTemplateByDefault(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec"})
	f.waiting("draft")
	author := f.agents.spawns[0]
	template, err := os.ReadFile(filepath.Join(author.opts.WorkingDir, "template.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, heading := range []string{"## Overview", "## Open questions", "## User journeys", "## Decisions", "## Risks", "## Implementation", "### Verification"} {
		if !strings.Contains(string(template), heading) {
			t.Errorf("the template has no %q", heading)
		}
	}
	if strings.Index(string(template), "## Overview") > strings.Index(string(template), "## The problem") {
		t.Error("the overview does not come first")
	}
	if !strings.Contains(author.opts.Assignment, "template.md") {
		t.Fatalf("the author was not told of the template: %q", author.opts.Assignment)
	}
}

// template none drafts as before; a path is that file's template.
func TestTheTemplateCanBeNoneOrAFile(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec", "template": "none"})
	f.waiting("draft")
	author := f.agents.spawns[0]
	if _, err := os.Stat(filepath.Join(author.opts.WorkingDir, "template.md")); err == nil || strings.Contains(author.opts.Assignment, "template") {
		t.Fatalf("template none still gave a template: %q", author.opts.Assignment)
	}

	g := newRefineFixture(t)
	mine := filepath.Join(t.TempDir(), "mine.md")
	_ = os.WriteFile(mine, []byte("# Mine\n\n## Why\n\n## How\n"), 0o600)
	g.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec", "template": mine})
	g.waiting("draft")
	raw, _ := os.ReadFile(filepath.Join(g.agents.spawns[0].opts.WorkingDir, "template.md"))
	if string(raw) != "# Mine\n\n## Why\n\n## How\n" {
		t.Fatalf("template = %q", raw)
	}
}

// An existing author is told its artifact follows the template, and to keep
// each answer in the section it belongs to; not with template none.
func TestAnExistingAuthorIsToldItsArtifactFollowsTheTemplate(t *testing.T) {
	t.Parallel()
	for template, told := range map[string]bool{"": true, "none": false} {
		f := newRefineFixture(t)
		spec := f.authorWrote("# Spec\n")
		f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "template": template})
		if err := f.critique(refineTwoFindings); err != nil {
			t.Fatal(err)
		}
		message := f.agents.prompts["author-1"][0]
		if got := strings.Contains(message, "section it belongs to") && strings.Contains(message, "Open questions"); got != told {
			t.Errorf("template %q: told of the template %v, want %v: %q", template, got, told, message)
		}
	}
}

func TestRefineRefusesAnUnknownTemplateOrLens(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	for name, inputs := range map[string]map[string]string{
		"a relative template":  {"task": "card-1", "artifact": spec, "author": "author-1", "template": "mine.md"},
		"a missing template":   {"task": "card-1", "artifact": spec, "author": "author-1", "template": "/no/such/template.md"},
		"an unknown lens":      {"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["questions","vibes"]`},
		"a lens twice":         {"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["style","style"]`},
		"lenses that are none": {"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `{"style":true}`},
	} {
		view, err := f.svc.Start(context.Background(), workflowengine.BuiltInRefine(), inputs)
		if err == nil && view.Run.Status != "failed" {
			t.Errorf("%s: run %+v", name, view.Run)
		}
	}
}

// Several lenses are separate blind critics started together, each in a
// slot and folder of its own; the round is decided once each has completed
// its part, with every finding tagged with its lens and ids unique.
func TestSeveralLensesCritiqueInParallelAndMergeIntoTheRound(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n\n## Overview\n\nStore rows.\n\n---\n\n## Implementation\n\nEdit store.go.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["questions","style","readiness"]`})
	critics := f.agents.critics()
	if len(critics) != 3 {
		t.Fatalf("critics = %d, want 3 started together", len(critics))
	}
	slots, folders := map[string]bool{}, map[string]bool{}
	for _, critic := range critics {
		if !critic.opts.Blind || critic.opts.SessionPolicy != "new" {
			t.Fatalf("critic %s: %+v", critic.opts.Slot, critic.opts)
		}
		slots[critic.opts.Slot], folders[critic.opts.WorkingDir] = true, true
	}
	if !slots["goldfish"] || !slots["goldfish-style"] || !slots["goldfish-readiness"] || len(folders) != 3 {
		t.Fatalf("slots %v, folders %v", slots, folders)
	}
	style, readiness, questions := f.critic("style").opts.LaunchPrompt, f.critic("readiness").opts.LaunchPrompt, f.critic("questions").opts.LaunchPrompt
	if !strings.Contains(style, "copy editor") || !strings.Contains(readiness, "Zero decisions") {
		t.Fatalf("lens prompts: %q / %q", style, readiness)
	}
	// readiness judges only the Implementation section; the others the
	// part above it.
	if !strings.Contains(readiness, "only the Implementation section") || !strings.Contains(style, "above the Implementation section") || !strings.Contains(questions, "above the Implementation section") {
		t.Fatalf("scopes: %q / %q", readiness, style)
	}
	if !strings.Contains(style, "cut") {
		t.Fatalf("style may not ask for a cut: %q", style)
	}

	err := f.critiqueAs(f.critic("style"), `[{"id":"f1","severity":"minor","title":"Wordy overview"}]`, "")
	var refused *WorkflowCompletionRefused
	if !errors.As(err, &refused) || !refused.Accepted || !strings.Contains(err.Error(), "recorded") {
		t.Fatalf("the first lens's completion: %v, want it recorded with the round still waiting", err)
	}
	f.waiting("critique")
	if err := f.critiqueAs(f.critic("readiness"), `[{"id":"f1","severity":"blocking","title":"Which tests?"}]`, ""); err == nil {
		t.Fatal("the round was decided with a lens still at work")
	}
	if err := f.critiqueAs(f.critic("questions"), `[{"id":"f1","severity":"blocking","title":"Which database?"}]`, ""); err != nil {
		t.Fatal(err)
	}
	f.waiting("answer")
	prompt := f.agents.prompts["author-1"][0]
	for _, want := range []string{"questions-f1", "readiness-f1", "style-f1"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the author was not told of %s: %q", want, prompt)
		}
	}
	_ = os.WriteFile(spec, []byte("# Spec\n\n## Overview\n\nStore rows in SQLite.\n\n---\n\n## Implementation\n\nEdit store.go; test store_test.go.\n"), 0o600)
	if err := f.answer(`[{"finding":"questions-f1","how":"edited","quote":"in SQLite"},{"finding":"readiness-f1","how":"edited","quote":"test store_test.go"}]`); err != nil {
		t.Fatal(err)
	}
	for _, lens := range []string{"questions", "style", "readiness"} {
		_ = f.critiqueAs(f.critic(lens), `[]`, "")
	}
	out := f.outputs()
	if out["outcome"] != "clean" {
		t.Fatalf("outputs = %v", out)
	}
	logged, _ := json.Marshal(out["findings"])
	if !strings.Contains(string(logged), `"id":"style-f1","lens":"style"`) {
		t.Fatalf("findings = %s", logged)
	}
	// Every lens's critic is stopped with the refinement.
	for _, slot := range []string{"goldfish", "goldfish-style", "goldfish-readiness"} {
		if _, err := f.db.GetAgentSessionInSlot(context.Background(), "card-1", slot); err == nil {
			t.Errorf("the critic in %s is still running", slot)
		}
	}
}

// The comprehension lens paraphrases first; the latest paraphrase is an
// output of refine, and the gate and the log show it.
func TestTheComprehensionLensParaphrasesFirst(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["comprehension"]`, "max_rounds": "1"})
	critic := f.critic("comprehension")
	if !strings.Contains(critic.opts.LaunchPrompt, "paraphrase.md") || !strings.Contains(critic.opts.LaunchPrompt, "What this proposes") {
		t.Fatalf("prompt = %q", critic.opts.LaunchPrompt)
	}
	refuses(t, f.critiqueAs(critic, `[]`, ""), "paraphrase.md")
	refuses(t, f.critiqueAs(critic, `[]`, "Rows, somehow."), "What this proposes")
	if err := f.critiqueAs(critic, `[{"id":"f1","severity":"blocking","title":"What is a row?"}]`, refineParaphrase); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readOpen(t, f), "A row store in SQLite.") {
		t.Fatalf("the gate does not show the paraphrase: %q", readOpen(t, f))
	}
	if _, err := f.svc.StepAction(context.Background(), f.runID, "decide", GateChoiceAction("Accept as it stands"), ""); err != nil {
		t.Fatal(err)
	}
	out := f.outputs()
	if paraphrase, _ := out["paraphrase"].(string); !strings.Contains(paraphrase, "Rows are kept in memory today.") {
		t.Fatalf("outputs = %v", out)
	}
	log, _ := os.ReadFile(out["log_path"].(string))
	if !strings.Contains(string(log), "A row store in SQLite.") {
		t.Fatalf("log = %s", log)
	}
}

// The author may contest a finding with evidence the critic could check,
// and decline a minor one; a contest without evidence, of a comprehension
// gap, or a decline of a blocking finding is refused back.
func TestTheAuthorMayContestOrDeclineByTheRules(t *testing.T) {
	t.Parallel()
	edited := `{"finding":"comprehension-f1","how":"edited","quote":"A row is one record of the store."}`
	for _, bad := range []struct{ resolutions, says string }{
		{`[` + edited + `,{"finding":"questions-f1","how":"contested","quote":"Rows go in SQLite"}]`, "evidence"},
		{`[{"finding":"comprehension-f1","how":"contested","evidence":"the spec says so"},{"finding":"questions-f1","how":"contested","evidence":"Rows go in SQLite (see Decisions)."}]`, "comprehension gap"},
		{`[` + edited + `,{"finding":"questions-f1","how":"declined"}]`, "minor"},
	} {
		f := newRefineFixture(t)
		spec := f.authorWrote("# Spec\n\nRows go in SQLite (see Decisions).\n")
		f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["questions","comprehension"]`})
		if err := f.critiqueAs(f.critic("questions"), `[{"id":"f1","severity":"blocking","title":"Which database?"},{"id":"f2","severity":"minor","title":"Say the version"}]`, ""); err == nil {
			t.Fatal("the round was decided with a lens still at work")
		}
		if err := f.critiqueAs(f.critic("comprehension"), `[{"id":"f1","severity":"blocking","title":"What is a row?"}]`, refineParaphrase); err != nil {
			t.Fatal(err)
		}
		message := f.agents.prompts["author-1"][0]
		for _, rule := range []string{"contested", "declined", "evidence", "comprehension gap", "only to satisfy"} {
			if !strings.Contains(message, rule) {
				t.Fatalf("the author was not told the rule %q: %q", rule, message)
			}
		}
		_ = os.WriteFile(spec, []byte("# Spec\n\nA row is one record of the store. Rows go in SQLite (see Decisions).\n"), 0o600)
		refuses(t, f.answer(bad.resolutions), bad.says)
	}
}

// End to end: a contested finding and a declined minor one in round 1;
// round 2's critic gets the diff and the earlier findings with the contest,
// and is told to judge the changes; the contest is in the findings output
// and at the gate, with its evidence.
func TestAContestedAndADeclinedFindingCarryIntoRoundTwo(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n\nRows go in SQLite.\n\n## Decisions\n\n- SQLite, not Postgres: one file.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "max_rounds": "2"})
	if err := f.critique(`[{"id":"f1","severity":"blocking","title":"Why SQLite?"},{"id":"f2","severity":"blocking","title":"How many rows?"},{"id":"f3","severity":"minor","title":"Say the version"}]`); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(spec, []byte("# Spec\n\nRows go in SQLite, at most a million.\n\n## Decisions\n\n- SQLite, not Postgres: one file.\n"), 0o600)
	if err := f.answer(`[{"finding":"f1","how":"contested","evidence":"The Decisions section says: SQLite, not Postgres: one file.","quote":"SQLite, not Postgres: one file."},{"finding":"f2","how":"edited","quote":"at most a million"},{"finding":"f3","how":"declined"}]`); err != nil {
		t.Fatal(err)
	}
	second := f.critic("questions")
	diff, err := os.ReadFile(filepath.Join(second.opts.WorkingDir, "changes.diff"))
	if err != nil || !strings.Contains(string(diff), "-Rows go in SQLite.") || !strings.Contains(string(diff), "+Rows go in SQLite, at most a million.") {
		t.Fatalf("changes.diff = %q, %v", diff, err)
	}
	earlier, _ := os.ReadFile(filepath.Join(second.opts.WorkingDir, "earlier-findings.md"))
	for _, want := range []string{"Why SQLite?", "contested", "The Decisions section says", "How many rows?", "at most a million"} {
		if !strings.Contains(string(earlier), want) {
			t.Fatalf("earlier-findings.md has no %q: %s", want, earlier)
		}
	}
	if !second.opts.Blind || !strings.Contains(second.opts.LaunchPrompt, "changes.diff") || !strings.Contains(second.opts.LaunchPrompt, "unchanged text") {
		t.Fatalf("round 2's critic: blind %v, told %q", second.opts.Blind, second.opts.LaunchPrompt)
	}
	if strings.Contains(f.agents.critics()[0].opts.LaunchPrompt, "changes.diff") {
		t.Fatal("round 1's critic was told of a diff")
	}
	// The critic does not accept the contest: the gate shows it.
	if err := f.critique(`[{"id":"f1","severity":"blocking","title":"Why SQLite?","detail":"One file is not a reason at this size"}]`); err != nil {
		t.Fatal(err)
	}
	open := readOpen(t, f)
	if !strings.Contains(open, "Contested") || !strings.Contains(open, "The Decisions section says") {
		t.Fatalf("the gate does not show the contest: %q", open)
	}
	if _, err := f.svc.StepAction(context.Background(), f.runID, "decide", GateChoiceAction("Accept as it stands"), ""); err != nil {
		t.Fatal(err)
	}
	logged, _ := json.Marshal(f.outputs()["findings"])
	for _, want := range []string{`"how":"contested"`, `"evidence":"The Decisions section says`, `"how":"declined"`} {
		if !strings.Contains(string(logged), want) {
			t.Fatalf("findings has no %s: %s", want, logged)
		}
	}
}

func TestRefineLensesAreReadFromAListOrText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value any
		want  []string
	}{
		{nil, []string{"questions"}},
		{"", []string{"questions"}},
		{[]any{"zoom_out", "style"}, []string{"zoom_out", "style"}},
		{"comprehension, readiness", []string{"comprehension", "readiness"}},
	} {
		got, err := refineLenses(tc.value)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%v: %v, %v; want %v", tc.value, got, err, tc.want)
		}
	}
}

// Each critic completes in a process of its own, so two lenses finishing
// together update the refinement from independent RefineSteps: neither may
// lose the other's findings, nor leave state.json unreadable.
func TestLensesCompletingTogetherFromSeparateProcessesKeepBothFindings(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["questions","style"]`})
	attempt := f.waiting("critique")
	for _, lens := range []string{"questions", "style"} {
		_ = os.WriteFile(filepath.Join(f.critic(lens).opts.WorkingDir, "findings.json"), []byte(`[{"id":"f1","severity":"minor","title":"x"}]`), 0o600)
	}
	ctx := context.Background()
	for i := 0; i < 30; i++ {
		// Each process builds its own steps on the shared data folder.
		one := &refineCritique{NewRefineSteps(f.agents, f.dataDir, "", nil)}
		two := &refineCritique{NewRefineSteps(f.agents, f.dataDir, "", nil)}
		state, err := one.r.stateOfAttempt(attempt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := one.r.update(state.ID, func(s *refineState) error {
			round := s.roundOf(attempt.ID)
			round.LensFindings, round.Findings, round.State = nil, nil, ""
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		errs := make(chan error, 2)
		for lens, steps := range map[string]*refineCritique{"questions": one, "style": two} {
			go func() {
				_, err := steps.CheckCompletion(ctx, attempt, map[string]any{"lens": lens})
				errs <- err
			}()
		}
		accepted := 0
		for range 2 {
			var refused *WorkflowCompletionRefused
			switch err := <-errs; {
			case err == nil:
			case errors.As(err, &refused) && refused.Accepted:
				accepted++
			default:
				t.Fatalf("iteration %d: %v", i, err)
			}
		}
		state, err = one.r.load(state.ID)
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if round := state.roundOf(attempt.ID); accepted != 1 || len(round.LensFindings) != 2 || round.State != "clean" {
			t.Fatalf("iteration %d: accepted %d, round %+v", i, accepted, round)
		}
	}
}

// Several lenses' critics start on one critique attempt, and the store
// lets one execution only name an attempt: the first lens's critic is the
// step's agent, and every critic still completes its part through its
// environment.
func TestSeveralLensesStartOnOneAttemptWithItsExecutionLinkedOnce(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.agents.executions = true
	spec := f.authorWrote("# Spec\n\n## Overview\n\nStore rows.\n\n---\n\n## Implementation\n\nEdit store.go.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "lenses": `["questions","style"]`})
	attempt := f.waiting("critique")
	critics := f.agents.critics()
	if len(critics) != 2 {
		t.Fatalf("critics = %d, want 2", len(critics))
	}
	if critics[0].opts.WorkflowAttemptID != attempt.ID || critics[1].opts.WorkflowAttemptID != "" {
		t.Fatalf("attempt links = %q, %q; want only the first lens's critic on %s", critics[0].opts.WorkflowAttemptID, critics[1].opts.WorkflowAttemptID, attempt.ID)
	}
	for _, critic := range critics {
		if runID, attemptID, stepID := spawnWorkflowStep(critic.opts); runID != f.runID || attemptID != attempt.ID || stepID == "" {
			t.Fatalf("critic %s names run %q attempt %q step %q", critic.opts.Slot, runID, attemptID, stepID)
		}
	}
	if err := f.critiqueAs(f.critic("style"), `[]`, ""); err == nil {
		t.Fatal("the round was decided with a lens still at work")
	}
	if err := f.critiqueAs(f.critic("questions"), `[]`, ""); err != nil {
		t.Fatal(err)
	}
}
