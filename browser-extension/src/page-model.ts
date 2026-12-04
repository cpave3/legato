// What the sidebar shows of Legato's answer for a page (GET /api/page):
// the workflows grouped, a workflow's launch form, a run's state and the
// toolbar badge. Pure: the sidebar and the service worker render and act.
import { runState, runSummary, stepSegments, type Segment, type Tone } from "../../web/src/lib/workflowView"
import type { PageFill, PageView, PageWorkflow, WorkflowArtifact, WorkflowInput, WorkflowRun, WorkflowRunView } from "./legato"

export type { Segment, Tone }

/** The workflows a page offers, as the sidebar lists them. */
export type WorkflowGroups = { favorites: PageWorkflow[]; ready: PageWorkflow[]; needs: PageWorkflow[]; other: PageWorkflow[] }

function matches(workflow: PageWorkflow, filter: string): boolean {
  const words = filter.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const text = `${workflow.title} ${workflow.name} ${workflow.description ?? ""}`.toLowerCase()
  return words.every((word) => text.includes(word))
}

// Favourites first, in the operator's order; then those that fit, those
// that use more of the page first; then the rest by title.
export function groupWorkflows(view: PageView, filter = ""): WorkflowGroups {
  const shown = view.workflows.filter((workflow) => matches(workflow, filter))
  const favorite = new Set(view.favorites)
  const byUse = (a: PageWorkflow, b: PageWorkflow): number => b.fills.length - a.fills.length || a.title.localeCompare(b.title)
  const rest = shown.filter((workflow) => !favorite.has(workflow.name))
  return {
    favorites: view.favorites.map((name) => shown.find((workflow) => workflow.name === name)).filter((workflow): workflow is PageWorkflow => Boolean(workflow)),
    ready: rest.filter((workflow) => workflow.fit === "ready").sort(byUse),
    needs: rest.filter((workflow) => workflow.fit === "needs").sort(byUse),
    other: rest.filter((workflow) => workflow.fit === "other").sort((a, b) => a.title.localeCompare(b.title)),
  }
}

const OPEN = new Set(["pending", "running", "waiting"])

/** A run that has not ended. */
export function isOpenRun(run: WorkflowRun): boolean {
  return OPEN.has(run.status)
}

/** The run of a workflow still going on the page, which its row opens. */
export function openRunOf(view: PageView, workflow: string): WorkflowRun | undefined {
  return view.runs.find((run) => run.workflow_name === workflow && isOpenRun(run))
}

export type RunShown = { tone: Tone; label: string; segments: Segment[]; now: string }

/** A run in the shape the web UI's workflow helpers read. */
export function runLike(run: WorkflowRun) {
  const steps = (run.steps ?? []).map((step) => ({ step_id: step.step_id ?? "", title: step.title ?? "", status: step.status, trigger: (step as { trigger?: string }).trigger }))
  return { ...run, waiting_at: run.waiting_at as "gate" | "manual" | "paused" | "" | undefined, steps }
}

/** A run as its row and its view show it: the web UI's words and tones. */
export function showRun(run: WorkflowRun): RunShown {
  const like = runLike(run)
  const steps = like.steps
  const state = runState(like)
  return { ...state, segments: stepSegments(like, steps), now: runSummary(like).text }
}

/** Runs split for the sidebar: open ones always, then the finished. */
export function splitRuns(runs: WorkflowRun[]): { open: WorkflowRun[]; finished: WorkflowRun[] } {
  return { open: runs.filter(isOpenRun), finished: runs.filter((run) => !isOpenRun(run)) }
}

export type GivenInput = PageFill & { note?: string }
export type FormInput = { name: string; input: WorkflowInput; required: boolean }

/** A launch form: the page's values, what it asks, and what folds away. */
export type LaunchForm = { given: GivenInput[]; asked: FormInput[]; optional: FormInput[] }

export function launchForm(workflow: PageWorkflow, view: PageView): LaunchForm {
  const given = workflow.fills.map((fill) => {
    const value = view.values.find((candidate) => candidate.value === fill.value && (candidate.name === fill.input || candidate.type === workflow.inputs[fill.input]?.type))
    return { ...fill, note: value?.note }
  })
  const filled = new Set(workflow.fills.map((fill) => fill.input))
  const asks = new Set(workflow.asks)
  const names = Object.keys(workflow.inputs).filter((name) => !filled.has(name)).sort()
  const field = (name: string): FormInput => ({ name, input: workflow.inputs[name], required: asks.has(name) })
  // Choices are decisions, so they show beside the required inputs.
  return {
    given,
    asked: names.filter((name) => asks.has(name) || (workflow.inputs[name].choices?.length ?? 0) > 0).map(field),
    optional: names.filter((name) => !asks.has(name) && !(workflow.inputs[name].choices?.length)).map(field),
  }
}

/** The form's values as the operator left them, by input name. */
export type FormValues = Record<string, string>

/** The required inputs the form still lacks. */
export function missingInputs(workflow: PageWorkflow, values: FormValues): string[] {
  return workflow.asks.filter((name) => !(values[name] ?? "").trim())
}

/** The inputs a start sends: the page's values unless changed, what was
 * typed, and optional inputs only when given. */
export function startInputs(workflow: PageWorkflow, values: FormValues): Record<string, string> {
  const inputs: Record<string, string> = {}
  for (const fill of workflow.fills) inputs[fill.input] = values[fill.input] ?? fill.value
  for (const [name, value] of Object.entries(values)) {
    if (!(name in workflow.inputs) || name in inputs) continue
    if (value.trim() !== "") inputs[name] = value.trim()
  }
  return inputs
}

/** The ticket a start imports first: a task the page fills that is not on
 * the board, unless the operator named another. */
export function importBeforeStart(workflow: PageWorkflow, view: PageView, values: FormValues): { provider: string; key: string } | null {
  if (!view.ticket) return null
  const pending = workflow.fills.find((fill) => fill.pending && (values[fill.input] ?? fill.value) === fill.value)
  return pending ? view.ticket : null
}

/** Why a start was refused at once, with Legato's link (a review loop that
 * holds the pull request), as the web UI's start dialog reads it. */
export function refusalOf(view: WorkflowRunView): { error: string; link?: string } | null {
  if (view.run.status !== "failed") return null
  const refused = view.steps?.find((step) => step.status === "failed")
  return { error: refused?.error || view.run.error || "The workflow could not start", link: refused?.error_link || undefined }
}

/** The agent a run's conversation is with: the newest attempt whose agent
 * may still answer. It is the attempt's own agent, which may be another
 * card's than the run's task (an agent started on workflow.inputs.task). */
export function liveAgentOf(view: WorkflowRunView | undefined): string | undefined {
  if (!view || !isOpenRun(view.run)) return undefined
  // agent_id is set only for an attempt with an agent session; every
  // attempt has a task_id, a step with no agent (a merge wait) too.
  return [...(view.attempts ?? [])].reverse().find((attempt) => !attempt.ended_at && attempt.agent_id)?.agent_id
}

/** What makes two answers the same page: its kind and its name. A move
 * within it (Files changed, an anchor) keeps the open run and its draft. */
export function pageIdentity(view: PageView | undefined): string {
  return view ? `${view.kind.id}|${view.id}` : ""
}

/** The Markdown a run wrote for the operator to read: the output named
 * review, else the newest Markdown artifact. */
export function readableArtifact(artifacts: WorkflowArtifact[] | null | undefined): WorkflowArtifact | null {
  const markdown = (artifacts ?? []).filter((artifact) => artifact.media_type === "text/markdown")
  return markdown.find((artifact) => artifact.output_key === "review")
    ?? [...markdown].sort((a, b) => b.created_at.localeCompare(a.created_at))[0]
    ?? null
}

/** The Markdown to read for a run's Review, when it is not the one shown:
 * a later review output, or newer Markdown, replaces what was read first. */
export function artifactToRead(artifacts: WorkflowArtifact[] | null | undefined, shownId: string | undefined): WorkflowArtifact | null {
  const artifact = readableArtifact(artifacts)
  return artifact && artifact.id !== shownId ? artifact : null
}

/** The toolbar badge for a page: amber, the runs that need the operator;
 * else green, the runs going; else none. */
export function badgeOf(view: PageView | null): { text: string; tone: "needs" | "live" | null; title: string } {
  if (!view) return { text: "", tone: null, title: "Legato" }
  const open = view.runs.filter(isOpenRun)
  const needs = open.filter((run) => showRun(run).tone === "needs").length
  if (needs > 0) return { text: String(needs), tone: "needs", title: `Legato · ${needs === 1 ? "1 run needs" : `${needs} runs need`} you on ${view.id}` }
  const live = open.filter((run) => showRun(run).tone === "live").length
  if (live > 0) return { text: String(live), tone: "live", title: `Legato · ${live === 1 ? "1 run" : `${live} runs`} going on ${view.id}` }
  return { text: "", tone: null, title: "Legato" }
}

/** The favourites of a kind with one workflow added or taken away. */
export function toggledFavorites(favorites: string[], workflow: string): string[] {
  return favorites.includes(workflow) ? favorites.filter((name) => name !== workflow) : [...favorites, workflow]
}
