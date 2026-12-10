import { describe, expect, it } from "vitest"
import { ChangeSet, EditorState, type Transaction, type TransactionSpec } from "@codemirror/state"
import { collab, getClientID, getSyncedVersion } from "@codemirror/collab"
import type { RoomOut } from "../../../lib/knowledgeRooms"
import { LastEdit, RoomSync } from "../roomSync"

// An editor without a view: the state, and what the sync dispatches.
function editor(text: string, version = 0, clientID = "tab-a", refusals: string[] = []) {
  let state = EditorState.create({ doc: text, extensions: [collab({ startVersion: version, clientID })] })
  const sent: unknown[] = []
  const socket = { open: true }
  const authors: { kind: string; from: number; to: number }[] = []
  const sync = new RoomSync({
    send: msg => {
      if (socket.open) sent.push(msg)
      return socket.open
    },
    getState: () => state,
    onRefused: error => refusals.push(error),
    dispatch: (spec: TransactionSpec | Transaction) => { state = "startState" in spec ? spec.state : state.update(spec).state },
    onRemote: (kind, ranges) => ranges.forEach(r => authors.push({ kind, ...r })),
  })
  return {
    sync, sent, authors, socket,
    get state() { return state },
    type(from: number, to: number, insert: string) { state = state.update({ changes: { from, to, insert } }).state; sync.flush() },
  }
}

function update(version: number, clientID: string, changes: ChangeSet, author_kind = "operator"): RoomOut {
  return { type: "updates", updates: [{ version, client_id: clientID, author_kind, changes: changes.toJSON() }] }
}

describe("RoomSync", () => {
  it("pushes a local edit at the version it was made on, one push at a time", () => {
    const e = editor("Hello\n")
    e.type(5, 5, "!")
    expect(e.sent).toEqual([{ type: "push", version: 0, updates: [{ client_id: "tab-a", changes: [5, [0, "!"], 1] }] }])
    e.type(6, 6, "?")
    expect(e.sent).toHaveLength(1)
  })

  it("confirms its own update when the room sends it back, then pushes what waited", () => {
    const e = editor("Hello\n")
    e.type(5, 5, "!")
    e.type(6, 6, "?")
    const first = ChangeSet.fromJSON([5, [0, "!"], 1])
    e.sync.handle({ type: "pushed", accepted: true, version: 1 })
    e.sync.handle(update(1, getClientID(e.state), first))
    expect(getSyncedVersion(e.state)).toBe(1)
    expect(e.state.doc.toString()).toBe("Hello!?\n")
    expect(e.sent[1]).toEqual({ type: "push", version: 1, updates: [{ client_id: "tab-a", changes: [6, [0, "?"], 1] }] })
  })

  it("applies another writer's update and says where it landed and who made it", () => {
    const e = editor("Hello\n")
    e.sync.handle(update(1, "legato-agent", ChangeSet.fromJSON([[0, "Oh, "], 6]), "agent"))
    expect(e.state.doc.toString()).toBe("Oh, Hello\n")
    expect(e.authors).toEqual([{ kind: "agent", from: 0, to: 4 }])
  })

  it("rebases a turned-away push over the updates it lacked and pushes it again", () => {
    const e = editor("Hello\n")
    e.type(5, 5, "!")
    e.sync.handle({ type: "pushed", accepted: false, version: 1 })
    expect(e.sent[1]).toEqual({ type: "pull", version: 0 })
    e.sync.handle(update(1, "tab-b", ChangeSet.fromJSON([[0, "Oh, "], 6])))
    expect(e.state.doc.toString()).toBe("Oh, Hello!\n")
    expect(e.sent[2]).toEqual({ type: "push", version: 1, updates: [{ client_id: "tab-a", changes: [9, [0, "!"], 1] }] })
  })

  it("skips updates it has and pulls when one is missing", () => {
    const e = editor("Hello\n", 2)
    e.sync.handle(update(2, "tab-b", ChangeSet.fromJSON([[5], 1])))
    expect(e.state.doc.toString()).toBe("Hello\n")
    e.sync.handle(update(4, "tab-b", ChangeSet.fromJSON([[0, "x"], 6])))
    expect(e.state.doc.toString()).toBe("Hello\n")
    expect(e.sent).toEqual([{ type: "pull", version: 2 }])
  })
})

describe("RoomSync when things go wrong", () => {
  it("does not wait on a push the socket could not send, and pushes once it can", () => {
    const e = editor("Hello\n")
    e.socket.open = false
    e.type(5, 5, "!")
    expect(e.sent).toHaveLength(0)
    e.socket.open = true
    e.sync.reset()
    e.sync.flush()
    expect(e.sent).toEqual([{ type: "push", version: 0, updates: [{ client_id: "tab-a", changes: [5, [0, "!"], 1] }] }])
  })

  it("forgets a push whose answer went with a socket that dropped", () => {
    const e = editor("Hello\n")
    e.type(5, 5, "!")
    e.sync.reset()
    e.sync.flush()
    expect(e.sent).toHaveLength(2)
  })

  it("does not send a refused push again until the editor changes it, and says why", () => {
    const refusals: string[] = []
    const e = editor("Hello\n", 0, "tab-a", refusals)
    e.type(5, 5, "!")
    e.sync.handle({ type: "error", error: "page_too_large" })
    e.sync.handle({ type: "pushed", accepted: false, version: 0 })
    expect(e.sent).toHaveLength(1)
    expect(refusals).toEqual(["page_too_large"])
    e.type(6, 6, "?")
    expect(e.sent).toHaveLength(2)
    e.sync.handle({ type: "pushed", accepted: true, version: 1 })
    expect(refusals).toEqual(["page_too_large", ""])
  })

  it("pushes again after one whose updates came first", () => {

    const f = editor("Hello\n")
    f.type(5, 5, "!")
    f.type(6, 6, "?")
    f.sync.handle(update(1, "tab-a", ChangeSet.fromJSON([5, [0, "!"], 1])))
    f.sync.handle({ type: "pushed", accepted: true, version: 1 })
    expect(f.sent[1]).toEqual({ type: "push", version: 1, updates: [{ client_id: "tab-a", changes: [6, [0, "?"], 1] }] })
  })
})

describe("LastEdit", () => {
  it("takes back the agent's edit alone, after the operator typed before it", () => {
    let state = EditorState.create({ doc: "Goals: ship.\n" })
    const last = new LastEdit()
    const agent = state.update({ changes: { from: 11, insert: " by Friday" } })
    state = agent.state
    last.take(agent)
    const typed = state.update({ changes: { from: 0, insert: "## " } })
    state = typed.state
    last.map(typed.changes)
    const undo = last.undo()
    expect(undo).not.toBeNull()
    expect(state.update({ changes: undo! }).state.doc.toString()).toBe("## Goals: ship.\n")
    expect(last.undo()).toBeNull()
  })
})
