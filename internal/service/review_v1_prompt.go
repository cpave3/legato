package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// legato-v1's Prompt sections (LEG-1068): today's reviewer brief, one
// section each, in the order legatoV1Stages gives. Each reads only its
// ReviewPromptInput; brief gathers that input.

// v1PromptSection is a Prompt section that cannot fail.
type v1PromptSection func(in ReviewPromptInput) string

func (f v1PromptSection) Section(_ context.Context, in ReviewPromptInput) (string, error) {
	return f(in), nil
}

// v1Header names the pass and the repository.
func v1Header(in ReviewPromptInput) string {
	return fmt.Sprintf("# Review pass %d of %s\n\n", in.Pass, in.Loop.Repo)
}

// v1Role says what the reviewer reviews: everything, or what changed
// since the baseline; on a widened pass, everything and why; and that it
// only looks.
func v1Role(in ReviewPromptInput) string {
	var b strings.Builder
	b.WriteString("You are the reviewer of " + in.Subject + ". ")
	if widened(in) {
		b.WriteString("This is a later pass, but Legato widened it to review in full: " + in.Widening.Reason + ". Review the whole stack, every pull request in full, each against its own base")
		if len(in.Earlier.Open) > 0 {
			b.WriteString(", and rule on the earlier blocking findings listed below")
		}
		b.WriteString(". ")
	} else if in.Baseline.Pass == 0 {
		b.WriteString("Review the whole stack, every pull request in full, each against its own base. ")
	} else {
		fmt.Fprintf(&b, "This is a later pass: review what changed since pass %d, and rule on the earlier blocking findings listed below. Earlier passes reviewed the rest; do not review it again. ", in.Baseline.Pass)
	}
	b.WriteString("You may only look: do not change, commit or push anything, and do not post to GitHub. Legato posts your review.\n\n")
	return b.String()
}

// v1Checkout says what the reviewer may run in its checkout, and that the
// fenced text is data.
func v1Checkout(in ReviewPromptInput) string {
	if in.Overlay {
		return "You can build and run the tests: what you write in the checkout is thrown away when you end.\n\n" + fencedIsData
	}
	return "The checkout is read-only: builds and tests that write to the tree will fail. Review by reading, and run only what writes elsewhere.\n\n" + fencedIsData
}

// v1PullRequests lists the pull requests at their pinned heads.
func v1PullRequests(in ReviewPromptInput) string {
	var b strings.Builder
	b.WriteString("## Pull requests\n\n")
	for _, pr := range in.Layers {
		fork := ""
		if pr.HeadRepo != "" && !strings.EqualFold(pr.HeadRepo, in.Loop.Repo) {
			fork = " (in " + pr.HeadRepo + ")"
		}
		fmt.Fprintf(&b, "### #%d\n\n<pr-title>%s</pr-title>\n\n- branch `%s`%s, base `%s`\n- pinned head `%s` (also at `%s`)\n", pr.Number, fenced(pr.Title, "pr-title"), pr.Branch, fork, pr.Base, pr.HeadSHA, pinRef(in.Loop.TaskID, in.Pass, pr.Number))
		if pr.LocalBranch != "" {
			fmt.Fprintf(&b, "- Your checkout is on `%s` at `%s`.\n", pr.LocalBranch, pr.HeadSHA)
		}
		b.WriteString("\n")
		if body := strings.TrimSpace(pr.Body); body != "" {
			b.WriteString("<pr-description>\n" + fenced(body, "pr-description") + "\n</pr-description>\n\n")
		}
	}
	return b.String()
}

// v1Task gives the task: a run's card when it has one (a run's loop is
// kept on the run's own task, whose description says only which run it
// is: the card is the work), else the loop's own task. Its title and text
// are the requirements the pass read (LEG-1119), with what changed since
// the author was given them; a pass from before reads the card's copy.
func v1Task(in ReviewPromptInput) string {
	var b strings.Builder
	b.WriteString("## The task\n\n")
	title, description := "", ""
	if in.Task != nil {
		title, description = in.Task.Title, taskDescriptionMD(in.Task.Provider, in.Task.RemoteDescriptionMD, in.Task.DescriptionMD)
	}
	if in.Card != nil {
		fmt.Fprintf(&b, "Card %s, reviewed by workflow run %s (its task %s, %s).\n\n", cardKey(in.Card), in.Run, in.Loop.TaskID, title)
		title, description = in.Card.Title, taskDescriptionMD(in.Card.Provider, in.Card.RemoteDescriptionMD, in.Card.DescriptionMD)
	}
	if in.Requirements != nil {
		title, description = in.Requirements.Title, in.Requirements.Text
	}
	b.WriteString("<task-details>\n" + fenced("# "+title+"\n\n"+strings.TrimSpace(description), "task-details") + "\n</task-details>\n\n")
	requirementsBrief(&b, in)
	return b.String()
}

// v1SinceLastPass gives, on a pass with a baseline, the heads the baseline
// pinned for a diff since, the open comments as context, and the earlier
// blocking findings to rule on; on a widened pass, reviewed in full, the
// comments and the findings only.
func v1SinceLastPass(in ReviewPromptInput) string {
	since := in.Baseline.Pass
	if widened(in) {
		var b strings.Builder
		v1Comments(&b, in.Earlier)
		v1OpenFindings(&b, in.Earlier)
		return strings.TrimPrefix(b.String(), "\n")
	}
	if since == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Since the last pass\n\nThe last pass reviewed these heads; compare with `git range-diff` or `git diff` against them:\n\n")
	for _, pr := range in.Earlier.Heads {
		fmt.Fprintf(&b, "- #%d at `%s` (`%s`)\n", pr.Number, pr.HeadSHA, pinRef(in.Loop.TaskID, since, pr.Number))
	}
	changedSinceBrief(&b, in)
	v1Comments(&b, in.Earlier)
	v1OpenFindings(&b, in.Earlier)
	return b.String()
}

// changedSinceBrief lists, when the Baseline module gave a changed set
// (the fingerprints module, LEG-1097), the files that changed since the
// baseline pass by name, per pull request, and says the reviewer may
// still read anything. Nothing for legato-v1, which gives none.
func changedSinceBrief(b *strings.Builder, in ReviewPromptInput) {
	if in.Baseline.Changed == nil {
		return
	}
	since := in.Baseline.Pass
	if !slices.ContainsFunc(in.Layers, func(pr store.HandoffReviewPR) bool {
		return slices.ContainsFunc(in.Baseline.Changed, func(c ReviewChangedFiles) bool { return c.PR == pr.Number })
	}) {
		fmt.Fprintf(b, "\n### Files changed since pass %d\n\nLegato could not compare the files of any pull request with pass %d's: one pass or the other recorded no fingerprints of them. Use the diff since the heads above.\n", since, since)
		return
	}
	fmt.Fprintf(b, "\n### Files changed since pass %d\n\nLegato compared each file's patch against its base with pass %d's. These changed: `new` when the pull request did not change the file then, `changed` when its patch differs, `gone` when it no longer changes it. A file not listed has the patch it had at pass %d; only its base may have moved. You may still read anything, and a blocking finding anywhere in a listed file is on what changed.\n\n", since, since, since)
	for _, pr := range in.Layers {
		i := slices.IndexFunc(in.Baseline.Changed, func(c ReviewChangedFiles) bool { return c.PR == pr.Number })
		if i < 0 {
			fmt.Fprintf(b, "- #%d: Legato could not compare its files; use the diff since the head above.\n", pr.Number)
			continue
		}
		files := in.Baseline.Changed[i].Files
		if len(files) == 0 {
			fmt.Fprintf(b, "- #%d: none\n", pr.Number)
			continue
		}
		named := make([]string, len(files))
		for j, f := range files {
			named[j] = fmt.Sprintf("`%s` (%s)", f.Path, f.Reason)
		}
		fmt.Fprintf(b, "- #%d: %s\n", pr.Number, strings.Join(named, ", "))
	}
}

// v1Comments lists the open comments from people and bots, for context.
func v1Comments(b *strings.Builder, e ReviewEarlier) {
	if len(e.Comments) == 0 {
		return
	}
	b.WriteString("\n## Comments from people and bots\n\nThe author settles these itself; give them no ruling. They are context:\n\n")
	for _, c := range e.Comments {
		fmt.Fprintf(b, "- #%d\n  <comment>%s\n%s</comment>\n", c.PR, fenced(c.Title, "comment"), fenced(c.Body, "comment"))
		if c.Answer != "" {
			fmt.Fprintf(b, "  <author-answer>%s</author-answer>\n", fenced(c.Answer+": "+c.AnswerNote, "author-answer"))
		}
	}
}

// v1OpenFindings lists the earlier blocking findings to rule on.
func v1OpenFindings(b *strings.Builder, e ReviewEarlier) {
	if len(e.Open) == 0 {
		return
	}
	b.WriteString("\n## Earlier blocking findings to rule on\n\n")
	for _, f := range e.Open {
		where := ""
		if f.Path != "" {
			where = fmt.Sprintf(" at `%s:%d`", f.Path, f.Line)
		}
		fmt.Fprintf(b, "- `%s` on #%d%s: %s\n", f.ID, f.PR, where, f.Title)
		if f.Answer != "" {
			fmt.Fprintf(b, "  <author-answer>%s</author-answer>\n", fenced(f.Answer, "author-answer"))
		}
	}
	b.WriteString("\n")
}

// v1Rebase tells, on a later pass (with a baseline, or widened), what the
// push since the approval did to each layer that moved (rebaseBrief).
func v1Rebase(in ReviewPromptInput) string {
	if in.Baseline.Pass == 0 && !widened(in) {
		return ""
	}
	var b strings.Builder
	rebaseBrief(&b, in.Rebases)
	return b.String()
}

// v1Place is how a finding gives its place, in every pass's steps.
const v1Place = "Give each the pull request's number, a one-line title, a body, a `failure_scenario` when it is blocking, and a place (path, line, optional start_line, side RIGHT for the head or LEFT for a deleted line) when it is about particular lines."

// v1WhatToDo gives the steps: review with the skill, turn problems into
// findings, rule on earlier ones on a later pass, and call submit_review.
func v1WhatToDo(in ReviewPromptInput) string {
	if widened(in) {
		return v1WidenedPassSteps(in.Settings, len(in.Earlier.Open) > 0)
	}
	if in.Baseline.Pass == 0 {
		return v1FirstPassSteps(in.Settings)
	}
	return v1LaterPassSteps(in.Settings, in.Baseline.Pass)
}

func v1FirstPassSteps(settings ReviewPassSettings) string {
	var b strings.Builder
	b.WriteString("## What to do\n\n")
	if settings.Skill != "" {
		fmt.Fprintf(&b, "1. Review these pull requests with the %s skill.\n", reviewSkillName(settings))
	} else {
		b.WriteString("1. Review these pull requests.\n")
	}
	b.WriteString("2. Turn each problem into a finding: `blocking` when it meets the bar above, `nit` otherwise. " + v1Place + "\n")
	b.WriteString("3. Call the `submit_review` tool from the legato MCP server with your summary and findings. If it lists problems, fix them and call it again.\n")
	return b.String()
}

func v1LaterPassSteps(settings ReviewPassSettings, since int) string {
	var b strings.Builder
	b.WriteString("## What to do\n\n")
	fmt.Fprintf(&b, "1. Read what changed since pass %d: the diff from the heads listed above to the pinned heads.", since)
	if settings.Skill != "" {
		fmt.Fprintf(&b, " If you use the %s skill, point it at that diff only.", reviewSkillName(settings))
	}
	b.WriteString("\n")
	b.WriteString("2. " + v1Rule + "\n")
	fmt.Fprintf(&b, "3. Turn each new problem into a finding. A new `blocking` finding must meet the bar above and be on what changed since pass %d in the pull request's own diff: its place on a line that changed since then and that the pull request changes against its base. After a rebase, lines that came from the base changed too, but they are not the pull request's. A problem elsewhere is a `nit`, a follow-up for another change, unless it is critical: then give `critical` with why it cannot wait. Legato refuses a new blocking finding that is neither. "+v1Place+"\n", since)
	b.WriteString("4. Call the `submit_review` tool from the legato MCP server with your summary, findings and rulings. If it lists problems, fix them and call it again.\n")
	return b.String()
}

// v1Rule is how the reviewer rules on the earlier blocking findings.
const v1Rule = "Rule on every earlier blocking finding listed above, each with a reason: `resolved` when it was fixed (say how) or you accept the author's answer (say why), `open` when it was not (say why). Legato refuses a ruling with no reason. Accept an answer that a finding is below the bar, or is a follow-up outside this task, when that is so."

// widened says a later pass was widened to review in full (LEG-1082):
// its effective baseline is none (reviewedSince). legato-v1 has no
// Widening modules, so its passes never are.
func widened(in ReviewPromptInput) bool { return in.Widening.Full && in.Baseline.Pass == 0 }

// v1WidenedPassSteps are a widened pass's steps: a first pass's review in
// full, with rulings on the earlier blocking findings still open.
func v1WidenedPassSteps(settings ReviewPassSettings, open bool) string {
	var b strings.Builder
	b.WriteString("## What to do\n\n")
	n := 1
	step := func(text string) {
		fmt.Fprintf(&b, "%d. %s\n", n, text)
		n++
	}
	if settings.Skill != "" {
		step(fmt.Sprintf("Review these pull requests in full with the %s skill.", reviewSkillName(settings)))
	} else {
		step("Review these pull requests in full.")
	}
	if open {
		step(v1Rule)
	}
	step("Turn each problem into a finding: `blocking` when it meets the bar above, `nit` otherwise. " + v1Place)
	if open {
		step("Call the `submit_review` tool from the legato MCP server with your summary, findings and rulings. If it lists problems, fix them and call it again.")
	} else {
		step("Call the `submit_review` tool from the legato MCP server with your summary and findings. If it lists problems, fix them and call it again.")
	}
	return b.String()
}

// v1BlockingBar is what makes a finding blocking.
func v1BlockingBar(ReviewPromptInput) string { return blockingBar }

// v1UnableSection is the way out when the reviewer cannot review.
func v1UnableSection(ReviewPromptInput) string { return v1Unable }

// v1Unable is the way out when the reviewer cannot review.
const v1Unable = "\nIf you cannot review (the code does not build for reasons outside it, the pull requests are not what the task is), call `submit_review` with `unable` and the reason. Then end your turn.\n"
