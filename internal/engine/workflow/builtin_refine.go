package workflow

// RefineWorkflowName is the built-in workflow every caller refines an
// artifact through (LEG-762): the refine steps strung together with a
// repeat loop, called with workflow.run. Its name is reserved, as
// review-loop's is.
const RefineWorkflowName = "refine"

// refineYAML is the built-in refine: open, draft when the author is new,
// then rounds of a critique and, with blocking findings, the author's
// answer in the artifact, until clean, max_rounds or stuck; then, with
// findings still open, a gate for the operator; then close.
const refineYAML = `schema_version: 2
name: refine
title: Refine an artifact
tags: [agents]
run_title: Refine ${{ workflow.inputs.artifact }}
description: >-
  Refine an artifact, such as a spec, in rounds with a critic until it
  raises no blocking finding. A goldfish critic sees only the artifact and
  asks what is unclear; an informed critic judges it against its brief.
  Each lens is a critic of its own, in a named agent slot, a fresh agent
  each round. A new author drafts to a spec template (EGM's by default).
  The author answers every blocking finding in the artifact itself, or
  contests it with evidence. Call it with workflow.run; its outputs say how
  it ended.
inputs:
  task:
    type: task
    required: true
    description: The card the critic, and a new author, run on
  artifact:
    type: string
    default: ""
    description: "The artifact's path, which its author edits; empty with author new (it writes artifact.md)"
  brief:
    type: string
    default: ""
    description: "What the artifact is for: text, or a file's path. Needed with author new or an informed critic; a goldfish never sees it"
  critic:
    type: string
    default: goldfish
    description: "goldfish (sees only the artifact) or informed (judges it against the brief and its context)"
  author:
    type: string
    default: new
    description: "new: an agent drafts the artifact from the brief; or the task whose agent wrote it, which answers the critic"
  author_slot:
    type: string
    default: main
    description: The slot of the author's agent on its task
  critic_slot:
    type: string
    default: ""
    description: "The card's named slot the critic runs in; empty for goldfish or critic, by mode"
  critic_agent:
    type: string
    default: ""
    description: The critic's agent tool; the usage profile chooses when empty
  critic_tier:
    type: string
    default: ""
    description: The critic's tier
  author_agent:
    type: string
    default: ""
    description: With author new, the agent tool that drafts
  author_tier:
    type: string
    default: ""
    description: With author new, its tier
  repo:
    type: string
    default: ""
    description: GitHub repository (owner/name) the artifact is about
  repo_access:
    type: boolean
    default: false
    description: Let a goldfish read repo, read-only
  max_rounds:
    type: integer
    default: 3
    description: Critiques before the refinement stops with its open findings, at most 20
  keep_author:
    type: boolean
    default: false
    description: With author new, leave its agent running once the refinement is clean
  template:
    type: string
    default: egm
    description: "The spec template a new author drafts to, and an existing author's artifact follows: egm (the Elephant-Goldfish Model's design doc, adapted), none, or a template file's absolute path"
  lenses:
    type: json
    default: [questions]
    description: "The critics of each round, each a blind critic of its own run together: questions (what the reader would have to ask), comprehension (paraphrases, then finds gaps), zoom_out (simplicity, YAGNI, altitude), style (brevity and calibrated claims), readiness (the Implementation section)"
  plan_name:
    type: string
    default: ""
    description: "The plan on the card each round's text is published to; the artifact's base name when empty"
  publish_plan:
    type: boolean
    default: true
    description: "Publish each round's text as a revision of a plan on the card, with the critic's findings as comments"
outputs:
  outcome: {type: string, value: "${{ steps.close.outputs.outcome }}", description: "clean, max_rounds or stuck"}
  rounds: {type: integer, value: "${{ steps.close.outputs.rounds }}", description: The critiques}
  artifact: {type: string, value: "${{ steps.close.outputs.artifact }}", description: "The artifact's path"}
  findings: {type: json, value: "${{ steps.close.outputs.findings }}", description: "Every finding of every round, with how it was resolved"}
  open_findings: {type: json, value: "${{ steps.close.outputs.open_findings }}", description: The blocking findings still open}
  log_path: {type: string, value: "${{ steps.close.outputs.log_path }}", description: "A Markdown log of each finding and how it was resolved"}
  paraphrase: {type: string, value: "${{ steps.close.outputs.paraphrase }}", description: "The comprehension lens's latest paraphrase of the artifact; empty without that lens"}
  plan_id: {type: string, value: "${{ steps.open.outputs.plan_id }}", description: "The plan on the card each round's text is published to, with the critic's findings as comments; empty when none is"}
steps:
  - id: open
    title: Open the refinement
    type: refine.open
    with:
      task: ${{ workflow.inputs.task }}
      artifact: ${{ workflow.inputs.artifact }}
      brief: ${{ workflow.inputs.brief }}
      critic: ${{ workflow.inputs.critic }}
      author: ${{ workflow.inputs.author }}
      author_slot: ${{ workflow.inputs.author_slot }}
      critic_slot: ${{ workflow.inputs.critic_slot }}
      critic_agent: ${{ workflow.inputs.critic_agent }}
      critic_tier: ${{ workflow.inputs.critic_tier }}
      author_agent: ${{ workflow.inputs.author_agent }}
      author_tier: ${{ workflow.inputs.author_tier }}
      repo: ${{ workflow.inputs.repo }}
      repo_access: ${{ workflow.inputs.repo_access }}
      max_rounds: ${{ workflow.inputs.max_rounds }}
      keep_author: ${{ workflow.inputs.keep_author }}
      template: ${{ workflow.inputs.template }}
      lenses: ${{ workflow.inputs.lenses }}
      plan_name: ${{ workflow.inputs.plan_name }}
      publish_plan: ${{ workflow.inputs.publish_plan }}
  - id: draft
    title: Draft the artifact
    if: {field: steps.open.outputs.new_author, equals: true}
    type: refine.draft
    with: {refine: "${{ steps.open.outputs.refine_id }}"}
  - id: rounds
    title: Refine in rounds
    # A failed step fails refine, so the caller's workflow.run step fails
    # and its on_failure decides; Retry resumes this loop.
    loop: {repeat: true, max: 20, until: {field: loop.last.state, in: [clean, max_rounds, stuck]}, on_failure: fail}
    outputs:
      state: {type: string, value: "${{ steps.answer.outputs.state ?? steps.critique.outputs.state }}"}
      open: {type: string, value: "${{ steps.answer.outputs.open ?? steps.critique.outputs.open }}"}
    steps:
      - id: critique
        title: Critique
        type: refine.critique
        with: {refine: "${{ steps.open.outputs.refine_id }}", round: "${{ loop.index }}"}
        outputs:
          lens: {type: string, description: "The lens of the critic that completes: each completes its part, and the last decides the round"}
      - id: answer
        title: Answer in the artifact
        if: {field: steps.critique.outputs.state, equals: changes}
        type: refine.answer
        with: {refine: "${{ steps.open.outputs.refine_id }}", round: "${{ loop.index }}"}
        outputs:
          resolutions: {type: json, description: "How each finding was resolved: finding, how (edited, out_of_scope, contested with evidence, or declined for a minor one) and quote, text now in the artifact"}
  - id: decide
    title: Decide on the open findings
    if: {field: steps.rounds.outputs.last.state, in: [max_rounds, stuck]}
    type: gate
    with:
      title: The critic's blocking findings are still open
      body: ${{ steps.rounds.outputs.last.open }}
      options: [Accept as it stands, Stop]
      plan: ${{ steps.open.outputs.plan_id }}
      verdicts: {approve: Accept as it stands, reject: Stop}
  - id: close
    title: Close the refinement
    type: refine.close
    with: {refine: "${{ steps.open.outputs.refine_id }}"}
`

// BuiltInRefine is the built-in refine, parsed anew each call.
func BuiltInRefine() *Definition { return parseBuiltIn(RefineWorkflowName, refineYAML) }

// RefineYAML is the built-in refine's file, for an operator who copies it
// under another name to change it.
func RefineYAML() string { return refineYAML }
