package workflow

import "strings"

// ReviewLoopWorkflowName is the built-in workflow every caller runs a review
// loop through (spec LEG-559 § review-loop; LEG-587): the review loop steps
// strung together with a repeat loop, called with workflow.run. The name is
// reserved: a file may not take it (copy the built-in under another name to
// change it), and a definition of that name never replaces the built-in.
const ReviewLoopWorkflowName = "review-loop"

// reservedWorkflowNames are the built-ins a file may not name itself.
var reservedWorkflowNames = map[string]bool{ReviewLoopWorkflowName: true, RefineWorkflowName: true}

// builtInSourcePrefix marks a definition Legato itself carries.
const builtInSourcePrefix = "builtin:"

// reviewLoopYAML is the built-in review-loop: open, a repeat loop of a pass
// then, when clean, a confirm or, with changes, a wait for the author, and,
// with ready, mark the approved stack ready (LEG-588; a push since the
// approval runs another pass first, LEG-729), until approved, closed or
// stuck; then, with steward, the steward (LEG-590): a
// repeat loop that watches the approved pull requests and reviews them
// again after each push or dispute, until they merge, close, go idle or the
// operator ends it; then close. With brief (review brief 2/3), each
// approval writes a review brief, and with human_gate ready a gate waits
// until the operator works through it.
const reviewLoopYAML = `schema_version: 2
name: review-loop
title: Review loop
tags: [reviews]
run_title: Review loop on ${{ workflow.inputs.repo }}
# The browser extension's sidebar offers it on a pull request only: its
# pr_number has a default, so a repository page would offer it as ready.
page: {kinds: [github.pr]}
description: >-
  Review open pull requests in passes, each posted as GitHub reviews from
  Legato's reviewer App, until a clean pass is confirmed at GitHub's heads
  (approved), the pull requests close, or the operator ends a stuck loop.
  Call it with workflow.run; its outputs say how it ended.
inputs:
  repo:
    type: string
    required: true
    description: GitHub repository (owner/name)
  pr_number:
    type: integer
    default: 0
    description: The pull request to review, with its stack (scope); or give prs
  prs:
    type: json
    description: The pull requests to review, bottom of the stack first, at most 20; or give pr_number
  scope:
    type: string
    default: ""
    description: "With pr_number: stack (the default) for every open pull request of its stack, pr for that pull request alone"
  agent_author:
    type: boolean
    default: false
    description: Have the agent of the board task each pull request belongs to fix and answer the findings
  reviewer:
    type: string
    default: ""
    description: Agent tool that reviews, or tool:tier; this Legato's setting when empty
  skill:
    type: string
    default: ""
    description: The review skill the reviewer is told to use; this Legato's setting when empty
  preset:
    type: string
    default: ""
    description: The review preset the loop runs, frozen when it opens; this Legato's review_passes.preset when empty
  max_passes:
    type: integer
    default: 0
    description: Passes before the loop goes stuck; 0 for this Legato's setting
  max_reentries:
    type: integer
    default: 0
    description: Times a stewarded pull request may go back to review after approval; 0 for this Legato's setting, which it may only lower
  ready:
    type: boolean
    default: false
    description: Once the stack is approved, mark its draft pull requests ready for review, bottom first; with agent_author, they are drafts until then
  steward:
    type: boolean
    default: false
    description: "After approval, look after the pull requests until they merge: send the author agent what GitHub reports, and review again after each push; needs agent_author"
  brief:
    type: string
    default: ""
    description: "true or false: after approval, a briefer lists only what needs you; empty for this Legato's review_passes.brief"
  human_gate:
    type: string
    default: ""
    description: "What the brief holds back: none (it informs), ready (wait until you work through it before the stack is marked ready) or merge (shown before the merge wait); empty for ready with a brief, none without"
outputs:
  outcome: {type: string, value: "${{ steps.close.outputs.outcome }}", description: "approved, closed, stuck, merged, idle or ended"}
  loop_id: {type: string, value: "${{ steps.close.outputs.loop_id }}", description: The review loop's ID}
  passes: {type: integer, value: "${{ steps.close.outputs.passes }}", description: The passes posted}
  clean_pass: {type: integer, value: "${{ steps.close.outputs.clean_pass }}", description: "The clean pass that approved the loop, or 0"}
  confirmed_at: {type: string, value: "${{ steps.close.outputs.confirmed_at }}", description: "When GitHub's heads were confirmed at the clean pass, or empty"}
  findings: {type: json, value: "${{ steps.close.outputs.findings }}", description: "total, blocking, nits and open"}
  prs: {type: json, value: "${{ steps.close.outputs.prs }}", description: "Each pull request: number, url, state, draft, author_task, approved, head_sha and review_url"}
  approval_withheld: {type: boolean, value: "${{ steps.close.outputs.approval_withheld }}", description: "true when a pull request whose author is outside the repository got a COMMENT instead of an APPROVE"}
  summary_path: {type: string, value: "${{ steps.close.outputs.summary_path }}", description: A Markdown summary of every pass}
  linked_task: {type: string, value: "${{ steps.close.outputs.linked_task }}", description: "The board task the pull requests belong to, or empty"}
  ready: {type: boolean, value: "${{ steps.review.outputs.last.ready ?? false }}", description: "true when the stack was marked ready"}
  brief_id: {type: string, value: "${{ steps.close.outputs.brief_id }}", description: "The loop's newest review brief, or empty"}
steps:
  - id: open
    title: Open the review loop
    type: github.pr.review.open
    with:
      repo: ${{ workflow.inputs.repo }}
      pr_number: ${{ workflow.inputs.pr_number }}
      prs: ${{ workflow.inputs.prs }}
      scope: ${{ workflow.inputs.scope }}
      agent_author: ${{ workflow.inputs.agent_author }}
      reviewer: ${{ workflow.inputs.reviewer }}
      skill: ${{ workflow.inputs.skill }}
      preset: ${{ workflow.inputs.preset }}
      max_passes: ${{ workflow.inputs.max_passes }}
      max_reentries: ${{ workflow.inputs.max_reentries }}
      ready: ${{ workflow.inputs.ready }}
      steward: ${{ workflow.inputs.steward }}
      brief: ${{ workflow.inputs.brief }}
      human_gate: ${{ workflow.inputs.human_gate }}
  - id: review
    title: Review in passes
    # A failed step fails review-loop, so the caller's workflow.run step
    # fails and its on_failure decides; Retry resumes this loop.
    # merged: the pull requests merged while the author fixed (LEG-787).
    loop: {repeat: true, max: 100, until: {field: loop.last.state, in: [approved, closed, merged, stuck]}, on_failure: fail}
    outputs:
      # moved, from the gate or ready, is none of until's: a push since the
      # approval runs another pass (LEG-729).
      state: {type: string, value: "${{ steps.ready.outputs.state ?? steps.gate.outputs.state ?? steps.confirm.outputs.state ?? steps.author.outputs.state ?? steps.pass.outputs.state }}"}
      ready: {type: boolean, value: "${{ steps.ready.outputs.ready ?? false }}"}
    steps:
      - id: pass
        title: Review pass
        type: github.pr.review.pass
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: confirm
        title: Confirm at GitHub's heads
        if: {field: steps.pass.outputs.verdict, equals: clean}
        type: github.pr.review.confirm
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: author
        title: Author fixes
        if: {field: steps.pass.outputs.verdict, equals: changes}
        type: github.pr.review.wait
        with: {loop: "${{ steps.open.outputs.loop_id }}", mode: author}
      - id: brief
        title: Write the review brief
        if: {all: [{field: steps.open.outputs.brief, equals: true}, {field: steps.confirm.outputs.state, equals: approved}]}
        type: github.pr.review.brief
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: gate
        title: Work through the brief
        if: {all: [{field: steps.open.outputs.human_gate, equals: ready}, {field: steps.brief.outputs.nothing_needed, equals: false}]}
        type: github.pr.review.wait
        with: {loop: "${{ steps.open.outputs.loop_id }}", mode: brief}
      - id: ready
        title: Mark the stack ready
        # Not when the gate gave anything but approved: a flagged item or a
        # push goes back for a pass first, and a closed loop has nothing
        # to mark ready.
        if: {all: [{field: workflow.inputs.ready, equals: true}, {field: steps.confirm.outputs.state, equals: approved}, {any: [{field: steps.gate.outputs.state, empty: true}, {field: steps.gate.outputs.state, equals: approved}]}]}
        # A pull request that will not be marked ready waits for the
        # operator: Retry, Skip or Stop.
        on_failure: pause
        type: github.pr.ready
        with: {loop: "${{ steps.open.outputs.loop_id }}", on_moved: review}
  - id: steward
    title: Look after the pull requests
    if: {all: [{field: workflow.inputs.steward, equals: true}, {field: steps.review.outputs.last.state, equals: approved}]}
    # The record counts re-entries against max_reentries; max is only a
    # runaway cap.
    loop: {repeat: true, max: 100, until: {field: loop.last.woke, in: [merged, closed, idle, ended]}, on_failure: fail}
    outputs:
      woke: {type: string, value: "${{ steps.watch.outputs.woke }}"}
    steps:
      - id: watch
        title: Watch
        type: github.pr.review.wait
        with: {loop: "${{ steps.open.outputs.loop_id }}", mode: watch}
      - id: pass
        title: Review pass
        if: {field: steps.watch.outputs.woke, in: [pushed, disputed]}
        type: github.pr.review.pass
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: confirm
        title: Confirm at GitHub's heads
        if: {field: steps.pass.outputs.verdict, equals: clean}
        type: github.pr.review.confirm
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: brief
        title: Write the review brief again
        if: {all: [{field: steps.open.outputs.brief, equals: true}, {field: steps.confirm.outputs.state, equals: approved}]}
        type: github.pr.review.brief
        with: {loop: "${{ steps.open.outputs.loop_id }}"}
      - id: gate
        title: Work through what changed
        if: {all: [{field: steps.open.outputs.human_gate, equals: ready}, {field: steps.brief.outputs.nothing_needed, equals: false}]}
        type: github.pr.review.wait
        with: {loop: "${{ steps.open.outputs.loop_id }}", mode: brief}
      - id: ready
        title: Mark the stack ready
        # Not after a flagged brief item sent the loop back to its author
        # (the gate gives ready), or a push to review (moved): the next
        # watch reviews it first.
        if: {all: [{field: workflow.inputs.ready, equals: true}, {field: steps.confirm.outputs.state, equals: approved}, {any: [{field: steps.gate.outputs.state, empty: true}, {field: steps.gate.outputs.state, equals: approved}]}]}
        on_failure: pause
        type: github.pr.ready
        with: {loop: "${{ steps.open.outputs.loop_id }}", on_moved: review}
  - id: close
    title: Close the review loop
    type: github.pr.review.close
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
`

// BuiltInReviewLoop is the built-in review-loop, parsed anew each call.
func BuiltInReviewLoop() *Definition { return parseBuiltIn(ReviewLoopWorkflowName, reviewLoopYAML) }

// parseBuiltIn parses one of Legato's own workflows; one that does not parse
// is a bug in Legato, which its tests catch.
func parseBuiltIn(name, text string) *Definition {
	definition, err := Parse(builtInSourcePrefix+name, []byte(text))
	if err != nil {
		panic("built-in " + name + " workflow is invalid: " + err.Error())
	}
	return definition
}

// reservedNameProblem refuses a file that takes a built-in's reserved name.
func (d *Definition) reservedNameProblem() error {
	if !reservedWorkflowNames[strings.TrimSpace(d.Name)] || strings.HasPrefix(d.Source, builtInSourcePrefix) {
		return nil
	}
	return &reservedNameError{name: d.Name}
}

type reservedNameError struct{ name string }

func (e *reservedNameError) Error() string {
	return e.name + " is Legato's built-in workflow: a file may not take its name. Copy it under another name to change it"
}

// reserved says whether a built-in's name is reserved, so that no definition
// of that name replaces it.
func reserved(name string) bool { return reservedWorkflowNames[name] }

// ReservedWorkflowName says whether a file may not take name: a reserved
// built-in's (review-loop). A copy of it takes a name of its own.
func ReservedWorkflowName(name string) bool { return reserved(strings.TrimSpace(name)) }
