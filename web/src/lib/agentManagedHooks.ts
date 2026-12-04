import { apiFetch } from "./api"
import { ok } from "./responseBody"

// An agent's managed hooks, as its spawn decided them, and their recent runs:
// GET /api/agents/{task_id}/managed-hooks (docs/ai/managed-hooks.md § Runs).
// Kept current by managed_hook_runs over the WebSocket.

export interface AgentManagedHook {
  name: string
  events: string[]
  on: boolean
  // Every reason it is off (off:global, ...); empty when on.
  off: string[]
  // Who chose it off: spawn, step, handoff.
  chosen_off: string[]
}

export interface AgentManagedHookRun {
  // Empty for the canary.
  hook: string
  event: string
  // pass, block, failed, timeout, capped, canary, unreported.
  outcome: string
  duration_ms: number
  turn: number
  stop_id?: string
  feedback?: string
  at: string
}

export interface AgentManagedHooksView {
  task_id: string
  execution_id: string
  // False for an agent from before managed hooks, or started while the
  // folder held none.
  recorded: boolean
  hooks: AgentManagedHook[]
  // Newest first.
  runs: AgentManagedHookRun[]
}

export async function fetchAgentManagedHooks(baseUrl: string, taskId: string): Promise<AgentManagedHooksView> {
  const body = await (await ok(await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(taskId)}/managed-hooks`))).json()
  return {
    task_id: typeof body?.task_id === "string" ? body.task_id : taskId,
    execution_id: typeof body?.execution_id === "string" ? body.execution_id : "",
    recorded: Boolean(body?.recorded),
    hooks: Array.isArray(body?.hooks) ? body.hooks : [],
    runs: Array.isArray(body?.runs) ? body.runs : [],
  }
}

const offWords: Record<string, string> = {
  "off:global": "turned off in Settings",
  "off:repository": "off for this repository",
  "off:workflow-step": "off for this workflow step",
  "off:workflow": "off for this workflow",
  "off:spawn": "unticked when the agent started",
  "off:handoff": "the main turned it off",
  "off:read-only": "the agent is read-only",
  "off:reviewer": "the agent is a reviewer",
  "off:reeve": "the agent is the Reeve",
  "off:find-out": "a find-out handoff",
  "off:unsupported-tool": "the agent's tool cannot run it",
  "off:yields-to": "the repository runs the same check",
  "off:missing-resource": "a resource it needs is missing",
  "off:missing-dependency": "something it requires is missing",
  "off:invalid": "its HOOK.yaml has an error",
}

// Why a hook is off, each reason in words, joined with " · ".
export function offReasonsInWords(off: string[]): string {
  return off.map((reason) => offWords[reason] ?? reason).join(" · ")
}

// Whether a run is a row in the agent's conversation: every one that did
// not pass. A pass and the canary are only in the Hooks section.
export function isHookRunRow(run: AgentManagedHookRun): boolean {
  return ["block", "failed", "timeout", "capped", "unreported"].includes(run.outcome)
}

// One line for a run. It never says the work passed: a cap and an
// unreported stop let the agent stop unchecked.
export function hookRunLine(run: AgentManagedHookRun): string {
  const name = run.hook || "managed hooks"
  const withFeedback = (text: string) => run.feedback ? `${text} · ${run.feedback.split("\n")[0]}` : text
  switch (run.outcome) {
    case "block": return withFeedback(`${name} blocked the stop`)
    case "failed": return withFeedback(`${name} failed`)
    case "timeout": return withFeedback(`${name} ran out of time`)
    case "capped": return `${name} gave up: the stop went through unchecked`
    case "unreported": return `${name} never answered: the stop went through unchecked`
    case "pass": return `${name} passed`
    case "canary": return "managed hooks are live"
  }
  return `${name} · ${run.outcome}`
}

interface TimedItem {
  key?: string
  role?: string
  tool?: { startedAt?: number; durationMs?: number }
}

// Where each row run goes in a conversation whose items carry no times of
// their own but their tool calls': the map's key is the index of the item
// a run follows (-1 for before them all). A run goes before the first tool
// call that started after it, and before the user turn in front of that
// call, since a blocked stop's report reaches the agent as a user turn. A
// run with no time goes at the end. Runs are given newest first (as the
// route lists them); under each index they are kept oldest first, and the
// map's keys are in order.
export function placeHookRuns(items: TimedItem[], runs: AgentManagedHookRun[]): Map<number, AgentManagedHookRun[]> {
  const times = items.map((item) => {
    const started = item.tool?.startedAt
    return typeof started === "number" ? started + (item.tool?.durationMs ?? 0) : undefined
  })
  const placed = new Map<number, AgentManagedHookRun[]>()
  const oldestFirst = [...runs].sort((a, b) => (Date.parse(a.at) || 0) - (Date.parse(b.at) || 0))
  for (const run of oldestFirst) {
    if (!isHookRunRow(run)) continue
    const at = Date.parse(run.at)
    let index = items.length - 1
    if (!Number.isNaN(at)) {
      let next = times.findIndex((time) => time !== undefined && time > at)
      if (next === -1) next = items.length
      let timedBefore = -1
      for (let i = next - 1; i >= 0; i--) {
        if (times[i] !== undefined) { timedBefore = i; break }
      }
      index = next - 1
      for (let i = timedBefore + 1; i < next; i++) {
        if (items[i].role === "user") { index = i - 1; break }
      }
    }
    placed.set(index, [...(placed.get(index) ?? []), run])
  }
  return new Map([...placed.entries()].sort(([a], [b]) => a - b))
}

// What a working agent's held stop waits on ("checking codeeval"), "" when
// none is held.
export function hookGateText(agent: { activity?: string; hook_gate?: string }): string {
  return agent.activity === "working" && agent.hook_gate ? agent.hook_gate : ""
}
