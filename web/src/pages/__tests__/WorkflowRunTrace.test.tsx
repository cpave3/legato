import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient, queryKeys } from "../../lib/query"
import type { WorkflowRunView } from "../../lib/workflow"
import { mockReactFlow } from "../../test/reactFlow"
import { WorkflowRunPage } from "../WorkflowRunPage"

// LEG-910: each step attempt's trace on the run page, every signal with its
// coverage in words, never a 0 for what is not known.
mockReactFlow()

const { fetchRun, fetchTrace } = vi.hoisted(() => ({ fetchRun: vi.fn(), fetchTrace: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/workflow", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/workflow")>()), fetchWorkflowRun: fetchRun }))
// The run's eval scores (LEG-915): none here, so the Scores card stays out of the way.
vi.mock("../../lib/evalScores", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalScores")>()), fetchRunScores: async () => ({ run_id: "wr-1", scores: [] }) }))
vi.mock("../../lib/evalTrace", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalTrace")>()), fetchRunTrace: fetchTrace }))

const run = { id: "wr-1", workflow_name: "plan-task", workflow_title: "Plan jgek1vt3", definition_source: "/w/plan-task.yaml", definition_digest: "d", definition_json: JSON.stringify({ title: "Plan a task" }), inputs_json: "{}", related_task_id: "jgek1vt3", status: "succeeded", created_at: "2026-12-07T10:00:00Z", started_at: "2026-12-07T10:00:00Z", completed_at: "2026-12-07T10:10:00Z" }
const stepRun = (step_id: string, step_order: number, title: string, executor_type: string, extra = {}) => ({ run_id: "wr-1", step_id, step_order, title, executor_type, definition_json: "{}", resolved_inputs_json: "{}", outputs_json: "{}", status: "succeeded", latest_attempt: 1, started_at: "2026-12-07T10:00:00Z", completed_at: "2026-12-07T10:05:00Z", ...extra })
const attempt = (id: string, n: number, status: string) => ({ id, run_id: "wr-1", step_id: "plan", attempt_number: n, executor_type: "agent.run", agent_kind: "codex", status, started_at: "2026-12-07T10:00:00Z" })

const known = <T,>(value: T) => ({ value, coverage: { state: "captured" } })
const partial = <T,>(value: T, reason: string) => ({ value, coverage: { state: "partial", reason } })
const gone = (state: string, reason = "") => ({ value: null, coverage: { state, reason } })
const na = gone("not_applicable", "no_agent")

const sums = (extra = {}) => ({
  wall_ms: known(125_000), working_ms: known(90_000), waiting_ms: known(30_000), error_ms: known(0),
  tokens: known({ input: 10_000, output: 2_000, cache_read: 400, cache_write: 0, total: 12_400, requests: 9, models: [{ model: "gpt-5.2", input: 10_000, output: 2_000, cache_read: 400, cache_write: 0, total: 12_400, requests: 9, cost_usd: 0.42 }] }),
  cost_usd: known(0.42),
  tool_calls: gone("not_captured", "no_capability"),
  heals: partial(0, "card_level"), nudges: partial(2, "card_level"), stalls: partial(1, "card_level"),
  hook_blocks: gone("not_applicable", "no_managed_hooks"), permission_prompts: gone("not_captured", "stream_not_followed"),
  broker_refusals: known(0), plans: known(1),
  ...extra,
})
const agentAttempt = (id: string, number: number, status: string, extra = {}) => ({ id, number, status, started_at: "2026-12-07T10:00:00Z", ended_at: "2026-12-07T10:02:05Z", execution_id: `ex-${number}`, ...sums(), agent_tool: known("codex"), tool_version: known("0.9.1"), tier: known(""), models: known(["gpt-5.2"]), ...extra })
const trace = {
  run_id: "wr-1", workflow: "plan-task", digest: "d", status: "succeeded", card_id: "jgek1vt3",
  steps: [
    { path: "read", step_id: "read", title: "Read the task", executor_type: "task.context", status: "succeeded", retries: known(0), total: sums(),
      attempts: [{ id: "a-read", number: 1, status: "succeeded", started_at: "2026-12-07T10:00:00Z", ended_at: "2026-12-07T10:00:03Z", wall_ms: known(3_000), working_ms: na, waiting_ms: na, error_ms: na, tokens: na, cost_usd: na, tool_calls: na, heals: na, nudges: na, stalls: na, hook_blocks: na, permission_prompts: na, broker_refusals: na, plans: na, agent_tool: na, tool_version: na, tier: na, models: na }] },
    { path: "plan", step_id: "plan", title: "Write the plan", executor_type: "agent.run", status: "succeeded", retries: known(1), total: sums(),
      attempts: [
        agentAttempt("a-1", 1, "failed", { tokens: gone("pruned"), cost_usd: gone("pruned"), models: gone("pruned") }),
        agentAttempt("a-2", 2, "succeeded", { session: {
          requested_window: 32768, observed_window: 32768, capacity: 524288, reserve: 10240,
          turns: 2, reopens: 1, first_verified_ms: null, verified: false,
          compactions: [{ duration_ms: 12, before: { tokens: 123, source: "estimate" }, after: null, next_input: { tokens: 99, source: "provider" } }],
        }, tool_calls: partial({ total: 14, errors: 2, by_name: { bash: 9, "legato/report_stage": 5 } }, "ring_overflow") }),
      ] },
  ],
}

function show(view: unknown) {
  fetchRun.mockResolvedValue(view)
  const client = createQueryClient()
  client.setQueryData(queryKeys.workflowRun("", "wr-1"), view as WorkflowRunView)
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
}
const listView = { run, steps: [stepRun("read", 0, "Read the task", "task.context"), stepRun("plan", 1, "Write the plan", "agent.run", { latest_attempt: 2 })], attempts: [attempt("a-1", 1, "failed"), attempt("a-2", 2, "succeeded")], artifacts: [] }
const openStep = (name: RegExp) => fireEvent.click(within(screen.getByRole("list", { name: "Steps" })).getByRole("button", { name }))
// signal is the text a trace attempt gives one signal, by its label.
const signal = (attempt: HTMLElement, label: string) => within(attempt).getByText(label, { selector: "dt" }).nextElementSibling?.textContent ?? ""

describe("a run's trace on its page", () => {
  beforeEach(() => { cleanup(); fetchRun.mockReset(); fetchTrace.mockReset() })
  afterEach(() => { vi.unstubAllGlobals() })

  it("shows each attempt of a retried step, the latest first, with what it did", async () => {
    fetchTrace.mockResolvedValue(trace)
    show(listView)
    openStep(/Write the plan/)
    const region = await screen.findByRole("region", { name: "Trace" })
    expect(region.textContent).toContain("1 retry")
    const attempts = within(region).getAllByRole("article")
    expect(attempts.map(a => within(a).getByRole("heading").textContent)).toEqual(["Attempt 2 · succeeded", "Attempt 1 · failed"])
    const latest = attempts[0]
    expect(signal(latest, "Context window")).toContain("32768 observed")
    expect(signal(latest, "Compaction 1")).toContain("123 estimate → unavailable")
    expect(signal(latest, "Compaction 1")).toContain("99 provider")
    expect(signal(latest, "Verification")).toContain("Failed")
    expect(signal(latest, "Wall")).toBe("2m 05s")
    expect(signal(latest, "Working")).toBe("1m 30s")
    expect(signal(latest, "Error")).toBe("0s")
    expect(signal(latest, "Tokens")).toContain("12,400")
    expect(signal(latest, "Tokens")).toContain("9 requests")
    expect(signal(latest, "Cost")).toBe("$0.42")
    expect(signal(latest, "Agent tool")).toBe("codex 0.9.1")
    expect(signal(latest, "Tier")).toBe("base")
    expect(signal(latest, "Models")).toBe("gpt-5.2")
    expect(signal(latest, "Plans")).toBe("1")
    expect(signal(latest, "Broker refusals")).toBe("0")
  })

  it("shows stalls, heals and nudges as the card's, and a partial signal with why", async () => {
    fetchTrace.mockResolvedValue(trace)
    show(listView)
    openStep(/Write the plan/)
    const [latest] = within(await screen.findByRole("region", { name: "Trace" })).getAllByRole("article")
    expect(signal(latest, "Stalls")).toBe("1Partial: counted for the whole card")
    expect(signal(latest, "Nudges")).toBe("2Partial: counted for the whole card")
    expect(signal(latest, "Tool calls")).toContain("14, 2 failed")
    expect(signal(latest, "Tool calls")).toContain("legato/report_stage 5")
    expect(signal(latest, "Tool calls")).toContain("Partial: some calls were dropped")
  })

  it("says a signal is not captured, pruned or not applicable, and never shows it as 0", async () => {
    fetchTrace.mockResolvedValue(trace)
    show(listView)
    openStep(/Write the plan/)
    const [latest, first] = within(await screen.findByRole("region", { name: "Trace" })).getAllByRole("article")
    expect(signal(latest, "Permission prompts")).toBe("Not captured: no live stream of this agent was followed")
    expect(signal(latest, "Hook blocks")).toBe("Not applicable: the agent was given no managed hooks")
    expect(signal(first, "Tool calls")).toBe("Not captured: this agent tool does not report its tool calls")
    expect(signal(first, "Tokens")).toBe("Pruned: gone with its retention")
    expect(signal(first, "Cost")).toBe("Pruned: gone with its retention")
    for (const label of ["Tokens", "Cost", "Tool calls", "Permission prompts", "Hook blocks"]) expect(signal(first, label)).not.toMatch(/^\$?0/)
  })

  it("gathers what does not apply to a step with no agent into one line", async () => {
    fetchTrace.mockResolvedValue(trace)
    show(listView)
    openStep(/Read the task/)
    const [only] = within(await screen.findByRole("region", { name: "Trace" })).getAllByRole("article")
    expect(signal(only, "Wall")).toBe("3s")
    expect(only.textContent).toContain("Not applicable: this step ran no agent")
    expect(within(only).queryByText("Tokens", { selector: "dt" })).toBeNull()
  })

  it("says when the trace cannot be read", async () => {
    fetchTrace.mockRejectedValue(new Error("traces are unavailable"))
    show(listView)
    openStep(/Write the plan/)
    expect((await screen.findByRole("alert")).textContent).toBe("Could not load the trace: traces are unavailable")
  })

  it("shows the trace in a step's details beside the graph", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("min-width"), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
    fetchTrace.mockResolvedValue(trace)
    const graph = { version: 1, nodes: [{ id: "step:read", kind: "step", step: { id: "read", title: "Read the task", type: "task.context", start: "automatic", key: {}, definition: {} } }, { id: "step:plan", kind: "step", step: { id: "plan", title: "Write the plan", type: "agent.run", start: "automatic", key: {}, definition: {} } }], edges: [{ id: "order:step:read>step:plan", kind: "order", source: "step:read", target: "step:plan" }] }
    show({ ...listView, graph })
    fireEvent.click(await screen.findByRole("button", { name: /Step: Write the plan/ }))
    const panel = await screen.findByRole("complementary", { name: "Write the plan" })
    const attempts = within(await within(panel).findByRole("region", { name: "Trace" })).getAllByRole("article")
    expect(attempts.map(a => within(a).getByRole("heading").textContent)).toEqual(["Attempt 2 · succeeded", "Attempt 1 · failed"])
  })
})
