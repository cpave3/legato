// How the workflow screens say what a run is doing: its state in the board's
// five tones, where it is among its steps, and a sentence about it.

export type Tone = "live" | "needs" | "done" | "error" | "idle"
export type Segment = Tone | "ok" | "empty"

export interface RunLike {
  status: string
  needs_attention?: boolean
  // It needed the operator when last known.
  attention_last_known?: boolean
  // What the step it is at waits at: that step's own status, which does not
  // say whether the run needs the operator.
  waiting_at?: "gate" | "manual" | "paused" | ""
}
export interface StepLike { step_id: string; title: string; status: string; trigger?: string }

const finished = new Set(["succeeded", "skipped"])

export function runState(run: RunLike): { tone: Tone; label: string } {
  switch (run.status) {
    case "succeeded": return { tone: "done", label: "Done" }
    case "failed": return { tone: "error", label: "Failed" }
    case "cancelled": return { tone: "idle", label: "Cancelled" }
    // A gate's Stop, or Stop at a step paused after a failure.
    case "stopped": return { tone: "idle", label: "Stopped" }
    // Legato stopped with its agent: the interrupted agents' item asks
    // the operator to resume it, so the run itself does not need you.
    case "suspended": return { tone: "idle", label: "Suspended" }
  }
  if (run.needs_attention) return run.attention_last_known ? { tone: "idle", label: "May need you" } : { tone: "needs", label: "Needs you" }
  if (run.waiting_at) return { tone: "idle", label: waitingLabels[run.waiting_at] ?? "Waiting" }
  return { tone: "live", label: "Running" }
}

// What a run no decision is of is at, such as one tied to no card.
const waitingLabels: Partial<Record<string, string>> = { gate: "Waiting at a gate", manual: "Waiting at a manual step", paused: "Paused" }

// runWaits says a run waits at a step for someone to act, and that the state
// engine has no decision of it.
export function runWaits(run: RunLike): boolean {
  return Boolean(run.waiting_at) && !run.needs_attention && ["running", "waiting"].includes(run.status)
}

function currentIndex(steps: StepLike[]): number {
  return steps.findIndex(step => !finished.has(step.status))
}

// The step a run is on: the first that has not finished.
export function currentStep<T extends StepLike>(steps: T[]): T | undefined {
  return steps[currentIndex(steps)]
}

// The glyph and tone of one step in a run's list of steps. A pending step
// has no tone of its own.
export function stepMark(step: StepLike, run: RunLike): { glyph: string; tone: Tone | null } {
  switch (step.status) {
    case "succeeded": return { glyph: "✓", tone: "done" }
    case "skipped": return { glyph: "–", tone: null }
    case "failed": return { glyph: "✕", tone: "error" }
    case "cancelled": return { glyph: "–", tone: "idle" }
    case "pending": return { glyph: "○", tone: null }
    case "suspended": return { glyph: "‖", tone: "idle" }
  }
  // Whether the step it is at needs the operator is the run's to say.
  if (run.needs_attention) return run.attention_last_known ? { glyph: "◇", tone: "idle" } : { glyph: "◆", tone: "needs" }
  // Failed under on_failure: pause, waiting for Retry, Skip or Stop.
  if (step.status === "paused") return { glyph: "‖", tone: "error" }
  return run.waiting_at ? { glyph: "◇", tone: "idle" } : { glyph: "●", tone: "live" }
}

// One segment per step: finished steps "ok", the step the run is on in the
// run's tone, the steps after it "empty". A done run is all "done".
export function stepSegments(run: RunLike, steps: StepLike[]): Segment[] {
  const { tone } = runState(run)
  if (tone === "done") return steps.map(() => "done")
  const current = currentIndex(steps)
  return steps.map((_, index) => current === -1 || index < current ? "ok" : index === current ? tone : "empty")
}

export function stepPosition(run: RunLike, steps: StepLike[]): { number: number; total: number; title: string } | null {
  if (run.status === "succeeded") return null
  const current = currentIndex(steps)
  if (current === -1) return null
  return { number: current + 1, total: steps.length, title: steps[current].title }
}

export interface RunSummaryInput extends RunLike {
  attention_reason?: string
  output_warning?: string
  error?: string
  started_at?: string
  completed_at?: string
  steps?: StepLike[] | null
}

// What the service's attention reasons say to the operator: a heading for the
// run page's "Now" panel and a sentence for the runs list. The step is the one
// the run is on.
const agentReasons: Partial<Record<string, string>> = {
  "agent idle before step completion": "The agent went idle before finishing",
  "agent waiting for input": "The agent is waiting for an answer",
  "agent error before step completion": "The agent hit an error",
  "agent session ended before step completion": "The agent ended before finishing",
}
const manualPrefix = "manual action required: "

export function attentionCopy(reason: string, step: string): { heading: string; sentence: string } {
  if (reason.startsWith(manualPrefix)) {
    const title = reason.slice(manualPrefix.length) || step
    return { heading: `${title} waits for you`, sentence: `“${title}” waits for you to run it` }
  }
  const heading = agentReasons[reason]
  if (!heading) return { heading: reason || "Needs you", sentence: reason || "Needs you" }
  const sentence = reason === "agent waiting for input" ? `${heading} in “${step}”`
    : reason === "agent error before step completion" ? `The agent hit an error before finishing “${step}”`
    : `${heading} “${step}”`
  return { heading, sentence }
}

// The sentence under a run's title: what it is doing, what waits for the
// operator, why it failed, or how long it took. tone colours the sentence
// when it is about something the operator should act on.
export function runSummary(run: RunSummaryInput): { text: string; tone?: Tone } {
  const steps = run.steps ?? []
  const current = steps[currentIndex(steps)]
  switch (run.status) {
    case "succeeded": {
      const took = run.started_at && run.completed_at ? elapsed(run.started_at, run.completed_at) : ""
      const done = took ? `Took ${took}` : "Done"
      // An agent step that finished with no output, said quietly (LEG-532).
      return { text: run.output_warning ? `${done} · ${run.output_warning}` : done }
    }
    case "failed": {
      const failed = steps.find(step => step.status === "failed")
      const error = run.error || "Failed"
      return { text: failed ? `${failed.title}: ${error}` : error, tone: "error" }
    }
    case "cancelled":
      return { text: run.error || "Cancelled" }
    case "stopped":
      return { text: run.error || "Stopped" }
    case "suspended": {
      const suspended = steps.find(step => step.status === "suspended") ?? current
      return { text: `“${suspended?.title ?? "The step"}” is suspended: Legato stopped while its agent was working. Resume it to go on.` }
    }
  }
  if (run.needs_attention) return { text: attentionCopy(run.attention_reason ?? "", current?.title ?? "").sentence, tone: run.attention_last_known ? undefined : "needs" }
  if (!current) return { text: "" }
  if (current.status === "waiting_agent") return { text: `An agent is working on “${current.title}”` }
  // A step that waits on its own service, such as a review loop.
  if (current.status === "waiting") return { text: `“${current.title}” is waiting` }
  if (current.status === "waiting_manual" && current.trigger === "agent_ended") return { text: `“${current.title}” starts when the agent ends` }
  if (current.status === "waiting_manual") return { text: `“${current.title}” waits to be started` }
  if (current.status === "paused") return { text: `“${current.title}” is paused on a failure` }
  return { text: `Running “${current.title}”` }
}

function parseObject(raw: string | undefined): Record<string, unknown> | null {
  try {
    const value: unknown = JSON.parse(raw ?? "")
    return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : null
  } catch { // codeeval-ignore lost-errors/error-to-success: a run field that is not JSON holds no object, which null says
    return null
  }
}

function taskName(value: unknown): string {
  if (!value || typeof value !== "object") return typeof value === "string" ? value : ""
  const task = value as { id?: unknown; title?: unknown }
  const id = typeof task.id === "string" ? task.id : ""
  return typeof task.title === "string" && task.title ? `${id} “${task.title}”` : id
}

// agentFrom is the step an agent: {from: <step>} names, or "".
function agentFrom(value: unknown): string {
  const from = value && typeof value === "object" ? (value as { from?: unknown }).from : undefined
  return typeof from === "string" ? from : ""
}

// What a step will do, said before the operator runs it by hand. Null for a
// step whose executor it does not know how to describe.
export function stepIntent(step: { executor_type: string; resolved_inputs_json: string }): string | null {
  const inputs = parseObject(step.resolved_inputs_json)
  if (!inputs) return null
  const task = taskName(inputs.task)
  switch (step.executor_type) {
    case "task.move": return task && typeof inputs.column === "string" ? `Moves ${task} to ${inputs.column}.` : null
    case "task.note": return task ? `Adds a note to ${task}.` : null
    case "agent.stop": return task ? `Stops the agent of ${task}.` : agentFrom(inputs.agent) ? `Stops the agent of step ${agentFrom(inputs.agent)}.` : null
    case "agent.compact": return task ? `Compacts the agent of ${task} once its turn ends.` : null
    case "chimera.session.remove": return task ? `Removes the Chimera session of ${task}.` : null
    case "worktree.remove": return typeof inputs.expected_path === "string" && inputs.expected_path ? `Removes the worktree at ${inputs.expected_path}.` : null
  }
  return null
}

export function triggerText(on: Record<string, unknown> | null | undefined): string | null {
  const entered = on?.["task.entered_column"] as { column?: unknown; confirm?: unknown; handed_off?: unknown } | undefined
  if (!entered || typeof entered.column !== "string") return null
  // On a worker, a trigger skips cards handed off from a main unless it
  // opts in with handed_off.
  const handedOff = entered.handed_off ? ", cards handed off from a main included" : ""
  return `${entered.confirm ? "Asks to start" : "Starts"} when a task enters ${entered.column}${handedOff}`
}

// dueTimeText is a due time as it reads in its own zone: "2026-11-23 09:00".
export function dueTimeText(rfc3339: string): string {
  const match = /^(\d{4}-\d{2}-\d{2})T(\d{2}:\d{2})/.exec(rfc3339)
  return match ? `${match[1]} ${match[2]}` : rfc3339
}

// triggerLabel names one of a definition's triggers for its switch.
export function triggerLabel(kind: string, on: Record<string, unknown> | null | undefined, description?: string): string {
  const trigger = on?.[kind] as Record<string, unknown> | undefined
  if (description) return description
  switch (kind) {
    case "schedule": return typeof trigger?.cron === "string" ? `On cron ${trigger.cron}` : "On a schedule"
    case "task.entered_column": return `When a task enters ${typeof trigger?.column === "string" ? trigger.column : "a column"}`
  }
  return kind
}

export function sourceLabel(source: string): string {
  if (source.startsWith("builtin:")) return "built in"
  return source.split(/[\\/]/).pop() || source
}

// What a workflow asks for when it is run: "a task", or the names of its
// inputs, required ones first, four at most.
export function inputsLabel(inputs: Record<string, { type: string; required?: boolean }> | null | undefined): string {
  const entries = Object.entries(inputs ?? {})
  if (entries.length === 1 && entries[0][1].type === "task") return "a task"
  const ordered = [...entries.filter(([, input]) => input.required), ...entries.filter(([, input]) => !input.required)]
  const names = ordered.map(([name, input]) => input.type === "task" ? "a task" : name.replaceAll("_", " "))
  return names.length > 4 ? `${names.slice(0, 4).join(", ")}…` : names.join(", ")
}

// Legato's timestamps come as RFC 3339 or as SQLite's "YYYY-MM-DD HH:MM:SS",
// both in UTC.
export function parseTime(value: string): number {
  return Date.parse(/([zZ]|[+-]\d\d:?\d\d)$/.test(value) ? value : `${value.replace(" ", "T")}Z`)
}

export function formatSeconds(total: number): string {
  const seconds = Math.max(0, Math.round(total))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return seconds % 60 ? `${minutes}m ${seconds % 60}s` : `${minutes}m`
  const hours = Math.floor(minutes / 60)
  return minutes % 60 ? `${hours}h ${minutes % 60}m` : `${hours}h`
}

export function elapsed(start: string, end: string | number): string {
  const until = typeof end === "number" ? end : parseTime(end)
  return formatSeconds((until - parseTime(start)) / 1000)
}

export function ago(time: string, now: number = Date.now()): string {
  const seconds = (now - parseTime(time)) / 1000
  if (seconds < 60) return "now"
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h`
  return `${Math.floor(hours / 24)}d`
}

// The line beside a run's title: the task it is for, else the prompt it was
// given.
export function runSubject(run: { related_task_title?: string; inputs_json: string; definition_json?: string }): string {
  if (run.related_task_title) return run.related_task_title
  if (secretInputNames(run.definition_json).has("prompt")) return ""
  const prompt = parseObject(run.inputs_json)?.prompt
  return typeof prompt === "string" ? prompt.split("\n")[0] : ""
}

// The values agents reported for a run, for "Produced" on a finished run. A
// file output is shown as its artifact, and the outputs of Legato's own steps
// (a note's ID, a task's context) stay with their steps.
export function producedValues(steps: { title: string; executor_type: string; outputs_json: string }[]): { step: string; key: string; value: string }[] {
  return steps.filter(step => step.executor_type === "agent.run").flatMap(step => {
    const outputs = parseObject(step.outputs_json) ?? {}
    return Object.entries(outputs).flatMap(([key, value]) => {
      if (value && typeof value === "object" && !Array.isArray(value) && "artifact_id" in value) return []
      return [{ step: step.title, key, value: typeof value === "string" ? value : JSON.stringify(value) }]
    })
  })
}

// The inputs a run's definition marks secret, whose values are never shown.
export function secretInputNames(definitionJSON: string | undefined): Set<string> {
  const inputs = parseObject(definitionJSON)?.inputs
  if (!inputs || typeof inputs !== "object") return new Set()
  return new Set(Object.entries(inputs as Record<string, { secret?: unknown }>).filter(([, input]) => input?.secret === true).map(([name]) => name))
}

// One input's value as a line of text: a task as its ID and title, a
// repository as its name, anything else as it is.
export function inputText(value: unknown): string {
  if (typeof value === "string") return value
  if (value && typeof value === "object" && !Array.isArray(value)) {
    const record = value as Record<string, unknown>
    if (typeof record.id === "string" && typeof record.title === "string") return `${record.id} ${record.title}`.trim()
    if (typeof record.name === "string" && typeof record.repo === "string") return `${record.name} (${record.repo})`
  }
  return JSON.stringify(value)
}

// fileWorkflowName is the workflow name a file's own name suggests, for a
// file that could not be parsed and so has no name of its own.
export function fileWorkflowName(path: string): string {
  return (path.split("/").pop() ?? path).replace(/(\.workflow)?\.ya?ml$/, "")
}

// triggersState is what a workflow's own triggers (not Run by hand) are
// doing here, for a page's header: "2 triggers on", "1 on · 1 paused",
// "Run by hand only".
export function triggersState(on: boolean[]): string {
  if (on.length === 0) return "Run by hand only"
  const count = on.filter(Boolean).length
  const noun = (n: number) => `${n} ${n === 1 ? "trigger" : "triggers"}`
  if (count === on.length) return `${noun(count)} on`
  if (count === 0) return `${noun(on.length)} paused`
  return `${count} on · ${on.length - count} paused`
}
