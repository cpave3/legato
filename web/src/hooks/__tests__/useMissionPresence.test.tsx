import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { useMissionPresence } from "../useMissionPresence"

const ws = vi.hoisted(() => ({ connected: true, connectionGeneration: 1, send: vi.fn(() => true) }))
vi.mock("../useWebSocket", () => ({ useWebSocket: () => ws }))

let focused = true
beforeEach(() => {
  focused = true
  Object.assign(ws, { connected: true, connectionGeneration: 1 })
  ws.send.mockClear()
  vi.spyOn(document, "hasFocus").mockImplementation(() => focused)
})
afterEach(() => vi.restoreAllMocks())

const said = () => ws.send.mock.calls.map(([msg]: unknown[]) => (msg as { type: string; kind: string }).kind)
const focus = (on: boolean) => act(() => {
  focused = on
  window.dispatchEvent(new Event(on ? "focus" : "blur"))
})

it("says it on Mission Control and on one work item, and when the page is left", () => {
  const { rerender } = renderHook(({ path }) => useMissionPresence(path), { initialProps: { path: "/board" } })
  expect(said()).toEqual([])
  rerender({ path: "/mission" })
  rerender({ path: "/mission/t1" })
  expect(said()).toEqual(["mission"])
  rerender({ path: "/missionary" })
  expect(said()).toEqual(["mission", ""])
})

it("says it only with the page in front", () => {
  renderHook(() => useMissionPresence("/mission"))
  focus(false)
  expect(said()).toEqual(["mission", ""])
  focus(true)
  expect(said()).toEqual(["mission", "", "mission"])
})

it("says it again on a new connection", () => {
  const { rerender } = renderHook(() => useMissionPresence("/mission"))
  Object.assign(ws, { connected: false })
  rerender()
  ws.send.mockClear()
  Object.assign(ws, { connected: true, connectionGeneration: 2 })
  rerender()
  expect(said()).toEqual(["mission"])
})

it("says it again while it holds, so a connection that died is forgotten", () => {
  vi.useFakeTimers()
  try {
    const { unmount } = renderHook(() => useMissionPresence("/mission"))
    vi.advanceTimersByTime(30_000)
    expect(said()).toEqual(["mission", "mission", "mission"])
    unmount()
    vi.advanceTimersByTime(60_000)
    expect(said()).toEqual(["mission", "mission", "mission", ""])
  } finally {
    vi.useRealTimers()
  }
})
