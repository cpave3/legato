package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// EvalsTagged keeps the evals with the tag ("" keeps every one).
func EvalsTagged(loaded []workflowengine.LoadedEval, tag string) []workflowengine.LoadedEval {
	if tag == "" {
		return loaded
	}
	var out []workflowengine.LoadedEval
	for _, l := range loaded {
		if l.Eval != nil && slices.Contains(l.Eval.Tags, tag) {
			out = append(out, l)
		}
	}
	return out
}

// EvalListText is legato eval list's text: a line for each eval, with its
// kind, subject, variants and tags, and whether it loads.
func EvalListText(loaded []workflowengine.LoadedEval) string {
	if len(loaded) == 0 {
		return "No evals. Put <name>.eval.yaml files in an evals folder beside your workflows.\n"
	}
	var b strings.Builder
	for _, l := range loaded {
		s := service.SummarizeEval(l)
		fmt.Fprintf(&b, "%s  %s\n", s.Name, evalState(s))
		if l.Eval != nil {
			kind := s.Kind
			if s.Mode != "" {
				kind += " · " + s.Mode
			}
			fmt.Fprintf(&b, "  %s of %s", kind, subjectText(s))
			if len(s.Variants) > 0 {
				fmt.Fprintf(&b, "; variants %s", strings.Join(s.Variants, ", "))
			}
			if len(s.Tags) > 0 {
				fmt.Fprintf(&b, "; tags %s", strings.Join(s.Tags, ", "))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func evalState(s service.EvalSummary) string {
	parts := []string{}
	if n := len(s.Errors); n > 0 {
		parts = append(parts, plural(n, "error"))
	}
	if n := len(s.Warnings); n > 0 {
		parts = append(parts, plural(n, "warning"))
	}
	if len(parts) == 0 {
		return "ok"
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func subjectText(s service.EvalSummary) string {
	subject := s.Subject.Workflow
	if s.Subject.Inline {
		subject = "its own steps"
	}
	if s.Subject.Step != "" {
		subject += " (step " + s.Subject.Step + ")"
	}
	return subject
}

// EvalDiagnosticsText is each diagnostic of an eval as file:line:column:
// severity: message.
func EvalDiagnosticsText(l workflowengine.LoadedEval) string {
	var b strings.Builder
	for _, d := range l.Diagnostics {
		fmt.Fprintf(&b, "%s:%d:%d: %s: %s\n", l.Path, d.Line, d.Column, d.Severity, d.Message)
	}
	return b.String()
}

// EvalValidateText is legato eval validate's text: each eval's
// diagnostics, or that it is valid.
func EvalValidateText(loaded []workflowengine.LoadedEval) string {
	var b strings.Builder
	for _, l := range loaded {
		b.WriteString(EvalDiagnosticsText(l))
		if l.Valid {
			fmt.Fprintf(&b, "%s: valid\n", l.Name)
		} else {
			fmt.Fprintf(&b, "%s: invalid\n", l.Name)
		}
	}
	return b.String()
}

// EvalShowText is legato eval show's text: the eval's file, kind,
// subject, variants, scorers, references, budget, cases and schedule, its
// digest and its diagnostics.
func EvalShowText(l workflowengine.LoadedEval) string {
	var b strings.Builder
	s := service.SummarizeEval(l)
	fmt.Fprintf(&b, "%s  %s\n", s.Name, evalState(s))
	fmt.Fprintf(&b, "  file: %s\n", l.Path)
	for _, shadowed := range l.Shadows {
		fmt.Fprintf(&b, "  replaces: %s\n", shadowed)
	}
	e := l.Eval
	if e == nil {
		b.WriteString(EvalDiagnosticsText(l))
		return b.String()
	}
	kind := e.Kind
	if e.Mode != "" {
		kind += " · " + e.Mode
	}
	fmt.Fprintf(&b, "  kind: %s\n  subject: %s\n", kind, subjectText(s))
	if len(e.Steps) > 0 {
		fmt.Fprintf(&b, "  variant steps: %s\n", strings.Join(e.Steps, ", "))
	}
	if len(e.Tags) > 0 {
		fmt.Fprintf(&b, "  tags: %s\n", strings.Join(e.Tags, ", "))
	}
	if len(e.Variants) > 0 {
		b.WriteString("  variants:\n")
		for _, v := range e.Variants {
			fmt.Fprintf(&b, "    %s: %s\n", v.Name, variantText(v))
		}
	}
	b.WriteString("  scorers:\n")
	for _, scorer := range e.Scorers {
		fmt.Fprintf(&b, "    %s: %s at %s, %s\n", scorer.Name, scorer.Kind, scorer.At, scorer.Type)
	}
	for _, name := range sortedNames(e.References) {
		ref := e.References[name]
		what := "file " + ref.File
		switch {
		case ref.Engram != "":
			what = "engram " + ref.Engram
			if len(ref.Tags) > 0 {
				what += " (" + strings.Join(ref.Tags, ", ") + ")"
			}
		case ref.Command != "":
			what = "command " + ref.Command
		}
		fmt.Fprintf(&b, "  reference %s: %s\n", name, what)
	}
	if budget := e.Budget; budget != nil {
		fmt.Fprintf(&b, "  budget: %s\n", budgetText(budget))
	}
	for _, c := range e.Cases {
		fixture := "files " + c.Fixture.Files
		if c.Fixture.Repo != "" {
			fixture = c.Fixture.Repo + "@" + c.Fixture.Ref
		}
		fmt.Fprintf(&b, "  case %s: %s\n", c.Name, fixture)
	}
	if e.Kind == workflowengine.EvalPure {
		repeats := e.Repeats
		if repeats == 0 {
			repeats = 1
		}
		fmt.Fprintf(&b, "  repeats: %d\n", repeats)
	}
	if e.Staged() {
		b.WriteString(EvalStagesText(e))
	}
	if s.Schedule != "" {
		fmt.Fprintf(&b, "  schedule: %s\n", s.Schedule)
	}
	if l.Digest != "" {
		fmt.Fprintf(&b, "  digest: %s\n", l.Digest)
	}
	b.WriteString(EvalDiagnosticsText(l))
	return b.String()
}

// EvalStagesText lists a staged eval's stages in order: each one's cases,
// variants (with what it lays over them) and repeats, and the gate that
// decides which variants run in it.
func EvalStagesText(e *workflowengine.Eval) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  stages (the baseline %s always goes on):\n", cmp.Or(e.BaselineVariant(), "(none)"))
	for _, stage := range e.Stages {
		cases := "every case"
		if len(stage.Cases) > 0 {
			cases = strings.Join(stage.Cases, ", ")
		}
		fmt.Fprintf(&b, "    %s: %s × %d variants × %d repeats", stage.Name, cases, max(len(e.Variants), 1), e.StageRepeats(stage))
		if v := stage.Variant; v != nil {
			var over []string
			for _, field := range []struct{ name, value string }{{"agent", v.Agent}, {"tier", v.Tier}, {"model", v.Model}, {"account", v.Account}} {
				if field.value != "" {
					over = append(over, field.name+" "+field.value)
				}
			}
			fmt.Fprintf(&b, ", each variant on %s", strings.Join(over, ", "))
		}
		b.WriteString("\n")
		if len(stage.Gate) > 0 {
			rules := make([]string, 0, len(stage.Gate))
			for _, rule := range stage.Gate {
				rules = append(rules, rule.String())
			}
			fmt.Fprintf(&b, "      after %s, the variants with %s\n", stage.After, strings.Join(rules, " and "))
		}
	}
	return b.String()
}

func variantText(v workflowengine.Variant) string {
	switch {
	case v.IsBaseline():
		return "baseline (no change)"
	case v.Profile != "":
		return "profile " + v.Profile
	}
	text := v.Agent + " · " + v.Tier
	if v.Account != "" {
		text += " · account " + v.Account
	}
	return text
}

func budgetText(b *workflowengine.EvalBudget) string {
	var parts []string
	add := func(n int, what string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, what))
		}
	}
	add(b.TrialsPerDay, "trials a day")
	add(b.TokensPerDay, "tokens a day")
	add(b.TokensPerWeek, "tokens a week")
	add(b.ScorerTokensPerDay, "judge tokens a day")
	parts = append(parts, fmt.Sprintf("meter ceiling %d%%", b.Ceiling()))
	return strings.Join(parts, ", ")
}

func sortedNames[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// EvalTrialsText lists an eval's trials for `legato eval show`: the note on
// its shadows' start, then each trial with its mode, variant, state,
// reason and run. readable is false when the database could not be read
// (as inside a sandbox).
func EvalTrialsText(trials []store.EvalTrial, readable bool, shadowNote string) string {
	var b strings.Builder
	if shadowNote != "" {
		fmt.Fprintf(&b, "  shadows: %s\n", shadowNote)
	}
	switch {
	case !readable:
		b.WriteString("  trials: not readable here\n")
		return b.String()
	case len(trials) == 0:
		b.WriteString("  trials: none\n")
		return b.String()
	}
	b.WriteString("  trials:\n")
	for _, t := range trials {
		line := fmt.Sprintf("    %s  %s %s  %s", t.ID, t.Mode, t.VariantName, t.Status)
		if t.CaseName != "" {
			line = fmt.Sprintf("    %s  %s %s · %s #%d  %s", t.ID, t.Mode, t.CaseName, t.VariantName, t.Repeat, t.Status)
		}
		if t.Reason != "" {
			line += " (" + t.Reason + ")"
		}
		if t.RunID != nil {
			line += "  run " + *t.RunID
		}
		if t.PrimaryRunID != "" {
			line += "  shadow of " + t.PrimaryRunID
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// EvalBudgetText is what legato eval show says of an eval's budget (LEG-920):
// each cap it sets against what was spent, and the meter ceiling.
func EvalBudgetText(budget *workflowengine.EvalBudget, use service.EvalBudgetUse) string {
	var caps []string
	if budget != nil {
		if budget.TrialsPerDay > 0 {
			caps = append(caps, fmt.Sprintf("%d of %d trials today", use.TrialsToday, budget.TrialsPerDay))
		}
		if budget.TokensPerDay > 0 {
			caps = append(caps, fmt.Sprintf("%d of %d tokens today", use.TokensToday, budget.TokensPerDay))
		}
		if budget.TokensPerWeek > 0 {
			caps = append(caps, fmt.Sprintf("%d of %d tokens in the last 7 days", use.TokensWeek, budget.TokensPerWeek))
		}
		if budget.ScorerTokensPerDay > 0 {
			caps = append(caps, fmt.Sprintf("%d of %d judge tokens today", use.ScorerTokensToday, budget.ScorerTokensPerDay))
		}
	}
	text := fmt.Sprintf("none (%d trials, %d tokens today)", use.TrialsToday, use.TokensToday)
	if len(caps) > 0 {
		text = strings.Join(caps, ", ")
	}
	return fmt.Sprintf("  budget: %s; meter_ceiling %d%%\n", text, budget.Ceiling())
}

// EvalRunText is what legato eval run says of the cells it made (LEG-927):
// each eval's, in the order they start.
func EvalRunText(runs []service.EvalPureRun) string {
	var b strings.Builder
	for _, run := range runs {
		switch len(run.Cells) {
		case 0:
			fmt.Fprintf(&b, "%s: no new cells (due %s already has them)\n", run.Eval, run.DueAt)
			continue
		case 1:
			fmt.Fprintf(&b, "%s: 1 cell, pending\n", run.Eval)
		default:
			fmt.Fprintf(&b, "%s: %d cells, pending\n", run.Eval, len(run.Cells))
		}
		if stage := run.Cells[0].Stage; stage != "" {
			fmt.Fprintf(&b, "  stage %s: each later stage starts once the one before it has ended and been scored, with the variants its gate lets on\n", stage)
		}
		if run.Cells[0].OverBudget {
			b.WriteString("  over budget: the eval's own token and trial caps do not hold them\n")
		}
		for _, c := range run.Cells {
			variant := c.VariantName
			if variant == "" {
				variant = "(no variant)"
			}
			fmt.Fprintf(&b, "  %s  %s · %s #%d\n", c.ID, c.CaseName, variant, c.Repeat)
		}
	}
	b.WriteString("Legato starts them one per eval, evals.max_concurrent in all; legato eval show <eval> lists where each stands.\n")
	return b.String()
}

// EvalCancelText is `legato eval cancel`'s answer: the trials skipped, the
// running ones whose run was cancelled, and the named ones already ended.
func EvalCancelText(result service.EvalCancelResult) string {
	if len(result.Skipped)+len(result.Cancelled)+len(result.Left) == 0 {
		return result.Eval + ": no trial was pending or running\n"
	}
	var b strings.Builder
	cancelSection(&b, result.Eval, result.Skipped, "skipped as cancelled, never to start", trialLine)
	cancelSection(&b, result.Eval, result.Cancelled, "running, its run cancelled and the trial unscored as cancelled", trialLine)
	cancelSection(&b, result.Eval, result.Left, "already ended, unchanged", func(t store.EvalTrial) string {
		return fmt.Sprintf("%s  %s %s", t.ID, t.Status, t.Reason)
	})
	return b.String()
}

// cancelSection writes one kind of trial a cancel touched, if any.
func cancelSection(b *strings.Builder, eval string, trials []store.EvalTrial, what string, line func(store.EvalTrial) string) {
	if len(trials) == 0 {
		return
	}
	fmt.Fprintf(b, "%s: %s %s\n", eval, trialCount(len(trials)), what)
	for _, t := range trials {
		fmt.Fprintf(b, "  %s\n", line(t))
	}
}

// trialLine is a trial as a cancel lists it: its case and repeat (or
// mode), and its variant.
func trialLine(t store.EvalTrial) string {
	variant := cmp.Or(t.VariantName, "(no variant)")
	what := t.Mode
	if t.CaseName != "" {
		what = fmt.Sprintf("%s #%d", t.CaseName, t.Repeat)
	}
	return fmt.Sprintf("%s  %s · %s", t.ID, what, variant)
}

func trialCount(n int) string {
	if n == 1 {
		return "1 trial"
	}
	return fmt.Sprintf("%d trials", n)
}

// EvalReleaseText is what `legato eval release` did: the trials released,
// queued again over budget, and those named that had already started.
func EvalReleaseText(result service.EvalReleaseResult) string {
	if len(result.Released)+len(result.Left) == 0 {
		return result.Eval + ": no trial was held by a budget\n"
	}
	var b strings.Builder
	cancelSection(&b, result.Eval, result.Released, "released: queued again, the eval's own caps lifted", trialLine)
	cancelSection(&b, result.Eval, result.Left, "not held by a budget's caps (started, ended, waiting its turn or held by a meter), unchanged", func(t store.EvalTrial) string {
		return fmt.Sprintf("%s  %s %s", t.ID, t.Status, t.Reason)
	})
	return b.String()
}
