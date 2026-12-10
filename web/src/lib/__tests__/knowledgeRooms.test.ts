import { describe, expect, it } from "vitest"
import { ChangeSet, EditorState, type Transaction, type TransactionSpec } from "@codemirror/state"
import { collab, getClientID, getSyncedVersion } from "@codemirror/collab"
import { RoomSync, roomPagePath, roomSocketUrl, saveWords, type RoomOut } from "../knowledgeRooms"

// An editor without a view: the state, and what the sync dispatches.
function editor(text: string, version = 0, clientID = "tab-a") {
  let state = EditorState.create({ doc: text, extensions: [collab({ startVersion: version, clientID })] })
  const sent: unknown[] = []
  const authors: { kind: string; from: number; to: number }[] = []
  const sync = new RoomSync({
    send: msg => sent.push(msg),
    getState: () => state,
    dispatch: (spec: TransactionSpec | Transaction) => { state = "startState" in spec ? spec.state : state.update(spec).state },
    onRemote: (kind, ranges) => ranges.forEach(r => authors.push({ kind, ...r })),
  })
  return {
    sync, sent, authors,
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

describe("room addresses", () => {
  it("keeps a page's folders as the route's path, escapes each name and drops .md", () => {
    expect(roomPagePath("projects/Legato/PRD: rooms.md")).toBe("/knowledge/room/projects/Legato/PRD%3A%20rooms")
  })

  it("opens a room's socket on the server's host with the token and the version", () => {
    expect(roomSocketUrl("https://legato.local:3000", "kr-1", 7, "tok")).toBe("wss://legato.local:3000/api/knowledge/rooms/kr-1/socket?version=7&token=tok")
  })
})

describe("saveWords", () => {
  const now = Date.parse("2026-12-10T09:05:00Z")
  const saved = { saved: true, saved_version: 3, saved_at: "2026-12-10T09:04:58Z" }
  it("says when the page was saved, and that it saves while edits are pending", () => {
    expect(saveWords(saved, "live", now)).toEqual({ text: "Saved just now", tone: "done" })
    expect(saveWords({ ...saved, saved_at: "2026-12-10T09:02:00Z" }, "live", now).text).toBe("Saved 3m ago")
    expect(saveWords({ ...saved, saved: false }, "live", now)).toEqual({ text: "Saving…", tone: "notice" })
  })
  it("puts a failed save and a lost connection first", () => {
    expect(saveWords({ ...saved, save_error: "knowledge_unavailable" }, "live", now)).toEqual({ text: "Not saved", tone: "error" })
    expect(saveWords({ ...saved, save_error: "x" }, "reconnecting", now).text).toBe("Reconnecting…")
    expect(saveWords(saved, "closed", now).text).toBe("Room closed")
  })
})
