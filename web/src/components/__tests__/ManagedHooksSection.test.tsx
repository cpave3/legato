import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ManagedHooksSection } from "../ManagedHooksSection"
import type { AgentManagedHooksView } from "../../lib/agentManagedHooks"

const { fetchAgentManagedHooks } = vi.hoisted(() => ({ fetchAgentManagedHooks: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: vi.fn(() => null) }))
vi.mock("../../lib/agentManagedHooks", async (original) => ({ ...(await original<object>()), fetchAgentManagedHooks }))

const view = (overrides: Partial<AgentManagedHooksView> = {}): AgentManagedHooksView => ({
  task_id: "T-1", execution_id: "ex-1", recorded: true,
  hooks: [
    { name: "codeeval", events: ["stop"], on: true, off: [], chosen_off: [] },
    { name: "lint", events: ["stop"], on: false, off: ["off:workflow"], chosen_off: [] },
    { name: "guard", events: ["pre_tool"], on: false, off: ["off:unsupported-tool", "off:spawn"], chosen_off: ["spawn"] },
  ],
  runs: [
    { hook: "codeeval", event: "stop", outcome: "pass", duration_ms: 2100, turn: 2, at: "2026-11-29T10:06:00Z" },
    { hook: "codeeval", event: "stop", outcome: "block", duration_ms: 2400, turn: 1, feedback: "complexity 14 in Parse", at: "2026-11-29T10:01:00Z" },
    { hook: "", event: "canary", outcome: "canary", duration_ms: 0, turn: 0, at: "2026-11-29T10:00:00Z" },
  ],
  ...overrides,
})

beforeEach(() => fetchAgentManagedHooks.mockReset())
afterEach(cleanup)

describe("ManagedHooksSection", () => {
  it("lists the hooks the agent has, those off with why, and its runs", async () => {
    fetchAgentManagedHooks.mockResolvedValue(view())
    render(<ManagedHooksSection taskId="T-1" />)
    const codeeval = await screen.findByRole("listitem", { name: "codeeval" })
    expect(codeeval.textContent).toContain("On")
    expect(screen.getByRole("listitem", { name: "lint" }).textContent).toContain("a workflow started the agent")
    expect(screen.getByRole("listitem", { name: "guard" }).textContent).toContain("the agent's tool cannot run it · unticked when the agent started")
    const runs = screen.getByRole("list", { name: "Recent runs" })
    expect(runs.textContent).toContain("codeeval passed")
    expect(runs.textContent).toContain("codeeval blocked the stop · complexity 14 in Parse")
    expect(runs.textContent).toContain("managed hooks are live")
    expect(fetchAgentManagedHooks).toHaveBeenCalledWith("", "T-1")
  })

  it("says none were recorded for an agent from before managed hooks", async () => {
    fetchAgentManagedHooks.mockResolvedValue(view({ recorded: false, hooks: [], runs: [] }))
    render(<ManagedHooksSection taskId="T-1" />)
    expect(await screen.findByText("None were recorded for this agent.")).toBeTruthy()
  })
})

describe("ManagedHooksSection live", () => {
  it("reads again when managed_hook_runs names the agent", async () => {
    let handler: ((message: { type: string; task_id?: string }) => void) | undefined
    const { useWebSocket } = await import("../../hooks/useWebSocket")
    vi.mocked(useWebSocket).mockReturnValue({ subscribe: (h: typeof handler) => { handler = h; return () => {} } } as never)
    fetchAgentManagedHooks.mockResolvedValueOnce(view({ runs: [] })).mockResolvedValueOnce(view())
    render(<ManagedHooksSection taskId="T-1" />)
    await screen.findByRole("listitem", { name: "codeeval" })
    expect(screen.queryByRole("list", { name: "Recent runs" })).toBeNull()
    handler?.({ type: "managed_hook_runs", task_id: "T-2" })
    handler?.({ type: "managed_hook_runs", task_id: "T-1" })
    expect(await screen.findByRole("list", { name: "Recent runs" })).toBeTruthy()
    expect(fetchAgentManagedHooks).toHaveBeenCalledTimes(2)
  })
})
