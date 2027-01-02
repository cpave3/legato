import { describe, expect, it } from "vitest"
import { conversationBlocker, hookRunsByBlock } from "../conversationBlocks"
import {
  createNativeSyncState, prependOlderMessages, reconcileNativeSnapshot, reduceNativeEvent, unsettledCalls,
  type NativeConversationItem, type NativeSnapshot, type NativeSnapshotToolCall, type NativeSnapshotWindow, type NativeSyncState,
} from "../nativeAgentSync"

const said = (role: string, content: string) => ({ role, content })
const did = (text: string, calls = 1) => ({ role: "assistant", content: [{ type: "text", text }, ...Array.from({ length: calls }, () => ({ type: "tool-call" }))] })
const call = (callId: string, more: Partial<NativeSnapshotToolCall> = {}): NativeSnapshotToolCall => ({ callId, name: "bash", args: {}, result: { stdout: callId }, ...more })

function part(window: Partial<NativeSnapshotWindow>, messages: NativeSnapshot["messages"], toolCalls: NativeSnapshotToolCall[] = [], more: Partial<NativeSnapshot> = {}): NativeSnapshot {
  return { id: "s", status: "idle", messages, toolCalls, pendingPermissions: [], pendingQuestions: [], window: { start: 0, total: 0, ...window }, ...more }
}
const drawn = (state: NativeSyncState) => state.items.map((item) => item.tool?.key ?? item.permission?.requestId ?? item.text)
const open = (snapshot: NativeSnapshot) => reconcileNativeSnapshot(snapshot, createNativeSyncState(), [])

describe("a conversation read in windows", () => {
  const newest = () => open(part({ start: 10, before: "10:h", after: "11:h" }, [said("user", "m10"), did("m11")], [call("c11")]))

  it("goes on from what it holds, with what arrived live replaced by the window", () => {
    let state = newest()
    state = reduceNativeEvent(state, { eventId: "e1", type: "assistant_text_done", id: "live", text: "m12" })
    const next = reconcileNativeSnapshot(part({ start: 11, continues: true, before: "11:h", after: "12:h" }, [did("m11"), said("assistant", "m12"), said("user", "m13")], [call("c11")]), state, [])

    expect(drawn(next)).toEqual(["m10", "m11", "c11", "m12", "m13"])
    // Nothing before the window is lost, and the place to load from stands.
    expect(next.history).toEqual({ before: "10:h", after: "12:h" })
    expect(next.items[0]).toBe(state.items[0])
    // A row drawn already keeps its key, and so its height and what is open.
    expect(next.items.slice(0, 4).map((item) => item.key)).toEqual(state.items.slice(0, 4).map((item) => item.key))
  })

  it("starts over when the window does not go on from it", () => {
    const next = reconcileNativeSnapshot(part({ start: 2, before: "2:x", after: "2:x" }, [said("user", "after a clear")]), newest(), [])
    expect(drawn(next)).toEqual(["after a clear"])
    expect(next.history).toEqual({ before: "2:x", after: "2:x" })
  })

  it("puts older messages before those it holds, down to the beginning", () => {
    let state = prependOlderMessages(newest(), part({ start: 8, before: "8:h" }, [said("user", "m8"), did("m9")], [call("c9")]))
    expect(drawn(state)).toEqual(["m8", "m9", "c9", "m10", "m11", "c11"])
    expect(state.history?.before).toBe("8:h")
    state = prependOlderMessages(state, part({ start: 0 }, [said("user", "launch prompt"), said("user", "m1")]))
    expect(drawn(state).slice(0, 2)).toEqual(["m1", "m8"])
    expect(state.history?.before).toBeUndefined()
    // Their results, when one arrives late, find them.
    expect(reduceNativeEvent(state, { eventId: "e", type: "tool_call_start", callId: "c9", name: "bash" }).items).toHaveLength(state.items.length)
  })

  it("shows a subagent that runs from before the window, and brings earlier calls up to date", () => {
    const running = call("spawn", { name: "spawn_agent", result: undefined, subagent: { subagentId: "a", status: "running", purpose: "Look" } })
    let state = open(part({ start: 10, before: "10:h", after: "10:h", earlierCalls: [running] }, [said("user", "m10")]))
    expect(drawn(state)).toEqual(["spawn", "m10"])
    expect(unsettledCalls(state)).toEqual(["spawn"])

    const finished = { ...running, result: { output: "done" }, subagent: { subagentId: "a", status: "finished" as const, purpose: "Look" } }
    state = reconcileNativeSnapshot(part({ start: 10, continues: true, after: "11:h", earlierCalls: [finished] }, [said("user", "m10"), said("user", "m11")]), state, [])
    expect(drawn(state)).toEqual(["spawn", "m10", "m11"])
    expect(state.items[0].tool?.subagent?.status).toBe("finished")
    expect(unsettledCalls(state)).toEqual([])

    // Its own place loads later: it is not shown twice.
    state = prependOlderMessages(state, part({ start: 9, before: "9:h" }, [did("m9")], [finished]))
    expect(drawn(state)).toEqual(["m9", "spawn", "m10", "m11"])
  })

  it("keeps settled approvals in place and drops one no longer open", () => {
    let state = newest()
    for (const requestId of ["settled", "gone"]) {
      state = reduceNativeEvent(state, { eventId: requestId, type: "permission_request", requestId, tool: "bash", target: "host", command: "x" })
    }
    state = reduceNativeEvent(state, { eventId: "r", type: "permission_resolved", requestId: "settled", decision: "allow" })
    const goOn = (from: NativeSyncState, start: number, ...texts: string[]) =>
      reconcileNativeSnapshot(part({ start, continues: true, after: `${start + texts.length - 1}:h` }, texts.map((text) => said("user", text))), from, [])
    state = goOn(state, 12, "m12", "m13")
    expect(drawn(state)).toEqual(["m10", "m11", "c11", "settled", "m12", "m13"])
    expect(drawn(goOn(state, 13, "m13", "m14"))).toEqual(["m10", "m11", "c11", "settled", "m12", "m13", "m14"])
  })

  it("does not draw again what a replay tells of from before the window", () => {
    const events = [
      { eventId: "1", type: "user_message", content: "long ago" },
      { eventId: "2", type: "tool_call_start", callId: "old", name: "bash" },
      { eventId: "3", type: "tool_call_start", callId: "c11", name: "bash" },
      { eventId: "4", type: "user_message", content: "new" },
    ]
    const state = reconcileNativeSnapshot(part({ start: 10, before: "10:h", after: "11:h" }, [said("user", "m10"), did("m11")], [call("c11")]), createNativeSyncState(), events)
    expect(drawn(state)).toEqual(["m10", "m11", "c11", "new"])
    expect(state.cursor).toBe("4")
  })

  it("keeps the whole of a call it saw live when the window carries only its beginning", () => {
    let state = open(part({ after: "0:h" }, []))
    state = reduceNativeEvent(state, { eventId: "1", type: "tool_call_start", callId: "c", name: "bash", args: { command: "x" } })
    state = reduceNativeEvent(state, { eventId: "2", type: "tool_call_result", callId: "c", result: { stdout: "all of it" } })
    state = reconcileNativeSnapshot(part({ continues: true, after: "0:h" }, [did("t"), did("u")], [call("c", { trimmed: true, result: { stdout: "all…" } }), call("d", { trimmed: true })]), state, [])
    expect(state.items.flatMap((item) => item.tool ? [[item.tool.result?.stdout, Boolean(item.tool.trimmed)]] : [])).toEqual([["all of it", false], ["d", true]])
  })

  it("places no hook run whose place is not loaded", () => {
    const { items } = open(part({ start: 10, before: "10:h" }, [did("m10"), said("user", "m11")], [call("c10", { startedAt: Date.parse("2026-01-01T10:00:00Z") })]))
    const run = (at: string) => ({ hook: "h", event: "stop", outcome: "block", duration_ms: 1, turn: 1, at })
    const runs = [run("2026-01-01T11:00:00Z"), run("2026-01-01T09:00:00Z")]
    const blocks = conversationBlocker()(items)
    expect([...hookRunsByBlock(items, blocks, runs, true).values()].flat()).toEqual([runs[0]])
    expect([...hookRunsByBlock(items, blocks, runs, false).values()].flat()).toHaveLength(2)
  })
})

describe("grouping a conversation into blocks", () => {
  const step = (key: string, startsWindow?: boolean): NativeConversationItem => ({ key, role: "tool", text: "", startsWindow, tool: { key, toolName: "bash", args: {} } })

  it("gives back the blocks that did not change", () => {
    const blocksOf = conversationBlocker()
    const items: NativeConversationItem[] = [{ key: "a", role: "user", text: "a" }, step("b"), { key: "c", role: "assistant", text: "c" }, step("d")]
    const first = blocksOf(items)
    const second = blocksOf([...items, step("e")])
    expect(second.slice(0, 3).every((block, index) => block === first[index])).toBe(true)
    expect(second[3]).toMatchObject({ kind: "steps", key: "d", rows: [{ key: "d" }, { key: "e" }] })
  })

  it("does not join steps across the start of a window, so loading older ones moves no row", () => {
    expect(conversationBlocker()([step("a"), step("b", true), step("c")]).map((block) => block.key)).toEqual(["a", "b"])
  })
})

describe("a very long conversation", () => {
  // Every third call was approved: each approval is kept across a refresh.
  function conversation(size: number) {
    const messages = Array.from({ length: size / 2 }, (_, index) => did(`message ${index}`))
    const toolCalls = messages.map((_, index) => call(`c${index}`))
    const snapshot: NativeSnapshot = { id: "s", status: "idle", messages, toolCalls, pendingPermissions: [] }
    const state = open(snapshot)
    const items = state.items.flatMap((item, index): NativeConversationItem[] => index % 3 ? [item] : [item, {
      key: `p${index}`, role: "system", text: "", permission: { requestId: `p${index}`, tool: "bash", target: "host", command: "x", status: "allowed" },
    }])
    return { snapshot, state: { ...state, items } }
  }
  function fastest(run: () => unknown): number {
    return Math.min(...Array.from({ length: 4 }, () => {
      const from = performance.now()
      run()
      return performance.now() - from
    }))
  }

  it("is reconciled and grouped in time that grows with its length, not its square", () => {
    const time = (size: number) => {
      const { snapshot, state } = conversation(size)
      return fastest(() => conversationBlocker()(reconcileNativeSnapshot(snapshot, state, []).items))
    }
    const small = time(6_250)
    const large = time(50_000)
    console.info(`reconcile and group: 6,250 items ${small.toFixed(1)}ms, 50,000 items ${large.toFixed(1)}ms`)
    // Eight times the items: about 8 times the time, where the square is 64.
    expect(large / small).toBeLessThan(30)
  })
})
