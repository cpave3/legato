import { renderHook, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { useAgentManagedHooks } from "../useAgentManagedHooks"

const { fetchAgentManagedHooks } = vi.hoisted(() => ({ fetchAgentManagedHooks: vi.fn() }))
vi.mock("../../lib/agentManagedHooks", async (original) => ({ ...(await original<object>()), fetchAgentManagedHooks }))

afterEach(() => fetchAgentManagedHooks.mockReset())

const view = (outcomes: string[]) => ({ task_id: "T-1", execution_id: "ex-1", recorded: true, hooks: [],
  runs: outcomes.map((outcome) => ({ hook: "codeeval", event: "stop", outcome, duration_ms: 0, turn: 1, at: "2026-11-29T10:00:00Z" })) })

// A run pushed while the page was offline is read once it reconnects
// (review f-539c9c9c).
describe("useAgentManagedHooks", () => {
  it("reads again when the WebSocket reconnects", async () => {
    fetchAgentManagedHooks.mockResolvedValueOnce(view([])).mockResolvedValueOnce(view(["block"]))
    const subscribe = () => () => {}
    const { result, rerender } = renderHook(({ generation }) => useAgentManagedHooks("T-1", "", subscribe, undefined, generation), { initialProps: { generation: 1 } })
    await waitFor(() => expect(result.current.view?.runs).toEqual([]))
    rerender({ generation: 1 })
    expect(fetchAgentManagedHooks).toHaveBeenCalledTimes(1)
    rerender({ generation: 2 })
    await waitFor(() => expect(result.current.view?.runs.map((run) => run.outcome)).toEqual(["block"]))
  })
})
