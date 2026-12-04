import { act, renderHook, waitFor } from "@testing-library/react"
import { expect, it, vi } from "vitest"
import type { WSMessage } from "../../../lib/agentWire"
import { useAgentFeed } from "../useAgentFeed"

const { apiFetch, listeners } = vi.hoisted(() => ({ apiFetch: vi.fn(), listeners: new Set<(message: unknown) => void>() }))
vi.mock("../../../lib/api", () => ({ apiFetch }))
vi.mock("../../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
const socket = { subscribe: (listener: (message: unknown) => void) => { listeners.add(listener); return () => listeners.delete(listener) } }
vi.mock("../../../hooks/useWebSocket", () => ({ useWebSocket: () => socket }))

const onMessage = () => {}

it("keeps the list of the read that asked last, whichever answers last", async () => {
  const answers: ((id: string) => void)[] = []
  apiFetch.mockImplementation(() => new Promise((resolve) => answers.push((id) => resolve({ ok: true, status: 200, json: () => Promise.resolve([{ task_id: id }]) }))))
  const { result } = renderHook(() => useAgentFeed(null, onMessage))
  const shown = () => result.current.agents.map((agent) => agent.task_id)
  act(() => listeners.forEach((listener) => listener({ type: "work_items_changed" } as WSMessage)))
  await waitFor(() => expect(answers).toHaveLength(2))
  await act(async () => answers[1]("new"))
  expect(shown()).toEqual(["new"])
  await act(async () => answers[0]("old"))
  expect(shown()).toEqual(["new"])
})

it("keeps the list it has when a read is refused, rather than taking the refusal for agents", async () => {
  apiFetch.mockResolvedValueOnce({ ok: true, status: 200, json: () => Promise.resolve([{ task_id: "T-1" }]) })
  const { result } = renderHook(() => useAgentFeed(null, onMessage))
  await waitFor(() => expect(result.current.agents.map((agent) => agent.task_id)).toEqual(["T-1"]))

  apiFetch.mockResolvedValueOnce({ ok: false, status: 500, json: () => Promise.resolve({ error: "database is locked" }) })
  await act(async () => { await result.current.fetchAgents() })

  expect(result.current.agents.map((agent) => agent.task_id)).toEqual(["T-1"])
})
