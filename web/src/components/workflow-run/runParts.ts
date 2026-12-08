// What a run page reads from a run's records: pure, so each part of the
// page reads them the same way.
import { accountLabel } from "../../lib/agentKind"
import type { AgentSubject } from "../../lib/subjectAgent"
import type { WorkflowArtifact, WorkflowAttempt, WorkflowRunView, WorkflowStepRun } from "../../lib/workflow"
import { isTopStep, stepPathOf } from "../../lib/workflowRunTree"
import { ago, currentStep, elapsed, stepPosition, type StepLike } from "../../lib/workflowView"

export function parseJSON(raw: string | undefined): unknown {
  // codeeval-ignore lost-errors/error-to-success: a value that is not JSON is shown as the text it is
  try { return JSON.parse(raw ?? "") } catch { return raw }
}

export function objectEntries(raw: string): [string, unknown][] {
  const value = parseJSON(raw)
  return value && typeof value === "object" && !Array.isArray(value) ? Object.entries(value as Record<string, unknown>) : []
}

export function stepTrigger(step: WorkflowStepRun): string | undefined {
  // A step says start; one a run kept before schema version 2 says trigger.
  const definition = parseJSON(step.definition_json)
  if (!definition || typeof definition !== "object") return undefined
  const { start, trigger } = definition as { start?: unknown; trigger?: unknown }
  const value = start ?? trigger
  return value === undefined ? undefined : String(value)
}

export function asStepLike(step: WorkflowStepRun): StepLike {
  return { step_id: step.step_id, title: step.title, status: step.status, trigger: stepTrigger(step) }
}

export function definitionTitle(view: WorkflowRunView): string {
  const definition = parseJSON(view.run.definition_json)
  return definition && typeof definition === "object" && "title" in definition ? String((definition as { title: unknown }).title) : ""
}

// sameStep says a record is of a step. A step is known by its path: a
// loop's passes have steps of one ID.
export function sameStep(item: { step_id: string; path?: string }, step: WorkflowStepRun): boolean {
  return stepPathOf(item) === stepPathOf(step)
}

// stepAt is the step the run is at with a status: in a loop, its pass's.
export function stepAt(view: WorkflowRunView, status: string): WorkflowStepRun | undefined {
  const steps = view.steps ?? []
  return steps.find(step => stepPathOf(step) === view.run.current_step_id && step.status === status) ?? steps.find(step => step.status === status)
}

// currentRunStep is the step the run is on.
export function currentRunStep(view: WorkflowRunView): WorkflowStepRun | undefined {
  const steps = view.steps ?? []
  return steps.find(step => stepPathOf(step) === view.run.current_step_id) ?? currentStep(steps.filter(isTopStep))
}

// attemptAgent is the agent an attempt's session is: an interview's attempt
// keeps the run's task, so the agent's own ID comes first.
export function attemptAgent(attempt: WorkflowAttempt): string {
  return attempt.agent_id || attempt.task_id || ""
}

// runAgentSubject is the agent a run's page leads back to (LEG-799): the
// agent of the latest attempt of the step the run is on, when that attempt
// ran one, then the run's own task, then its card.
export function runAgentSubject(view: WorkflowRunView): AgentSubject {
  const step = currentRunStep(view)
  const latest = step && (view.attempts ?? [])
    .filter(attempt => sameStep(attempt, step))
    .reduce<WorkflowAttempt | undefined>((last, attempt) => !last || attempt.attempt_number > last.attempt_number ? attempt : last, undefined)
  return {
    agentId: latest?.agent_session_id ? attemptAgent(latest) || undefined : undefined,
    taskId: view.run.task_id,
    fallbackTaskId: view.run.related_task_id,
  }
}

// attemptLabel is what ran an attempt: its agent tool (or executor), tier
// and account.
export function attemptLabel(attempt: WorkflowAttempt): string {
  const tier = attempt.tier ? ` (${attempt.tier})` : ""
  const account = attempt.account ? ` · ${accountLabel(attempt.account)}` : ""
  return `${attempt.agent_kind || attempt.executor_type}${tier}${account}`
}

// stepOutputs are a step's outputs, less those an artifact of it shows.
export function stepOutputs(step: WorkflowStepRun, artifacts: WorkflowArtifact[]): [string, unknown][] {
  return objectEntries(step.outputs_json).filter(([key]) => !artifacts.some(artifact => artifact.output_key === key))
}

export function stepDuration(step: WorkflowStepRun, now: number): string {
  if (!step.started_at) return ""
  return elapsed(step.started_at, step.completed_at ?? now)
}

export const runLink = (id: string) => `/workflows/runs/${encodeURIComponent(id)}`

// allRuns is the way back from a run's page to the runs.
export const allRuns = { to: "/workflows?tab=runs", label: "All runs" }

export function formatBytes(size: number): string {
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / 1024 / 1024).toFixed(1)} MB`
}

export function clock(time?: string): string {
  return time ? time.replace("T", " ").replace(/(:\d\d)(\.\d+)?Z?$/, "$1") : ""
}

// runWhen says when a run finished, ended or started.
export function runWhen(run: WorkflowRunView["run"], now: number): string {
  const since = (time: string) => { const value = ago(time, now); return value === "now" ? "just now" : `${value} ago` }
  if (run.completed_at) return `${run.status === "succeeded" ? "finished" : "ended"} ${since(run.completed_at)}`
  return run.created_at ? `started ${since(run.created_at)}` : ""
}

// runWhere says where a run is: how many steps it took once it succeeded,
// else the step it is at.
export function runWhere(run: WorkflowRunView["run"], steps: StepLike[]): string {
  if (run.status === "succeeded") {
    const took = run.started_at && run.completed_at ? ` · took ${elapsed(run.started_at, run.completed_at)}` : ""
    return `${steps.length} ${steps.length === 1 ? "step" : "steps"}${took}`
  }
  const position = stepPosition(run, steps)
  if (!position) return ""
  return `${run.status === "failed" ? "at step" : "Step"} ${position.number} of ${position.total} · ${position.title}`
}
