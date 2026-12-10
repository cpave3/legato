// RoomSync, the editor's half of a knowledge room's collab protocol
// (LEG-1048). It lives beside the room editor so CodeMirror stays in the
// editor's lazy chunk.

import { ChangeSet, type ChangeDesc, type EditorState, type Transaction, type TransactionSpec } from "@codemirror/state"
import { getSyncedVersion, receiveUpdates, sendableUpdates } from "@codemirror/collab"
import type { RoomIn, RoomOut, RoomUpdate } from "../../lib/knowledgeRooms"

export interface RoomSyncOptions {
  // send sends a message to the room and says whether it went: a socket
  // that is not open sends nothing.
  send: (msg: RoomIn) => boolean
  getState: () => EditorState
  dispatch: (tr: TransactionSpec | Transaction) => void
  // onRemote is told where another writer's update landed in the new text.
  onRemote?: (kind: string, ranges: { from: number; to: number }[], author?: string, tr?: Transaction) => void
}

// RoomSync keeps an editor's collab state in step with its room: it pushes
// local edits one push at a time, applies the room's updates in order
// (confirming its own, rebasing what it has not sent over the others), and
// pulls when it finds a gap or a push is turned away.
export class RoomSync {
  private inFlight = false
  // awaiting is the version the room took our last push at: until the
  // editor has it, those updates stay sendable but are not sent again.
  private awaiting = -1
  // receiving is true while the room's updates are being applied: the
  // editor's own changes are pushed once they all are.
  private receiving = false

  private readonly opts: RoomSyncOptions

  constructor(opts: RoomSyncOptions) {
    this.opts = opts
  }

  // flush pushes what the editor has not sent, when nothing is on its way.
  // A push the socket could not send is not waited on.
  flush(): void {
    if (this.inFlight || this.receiving) return
    const state = this.opts.getState()
    const version = getSyncedVersion(state)
    if (this.awaiting > version) return
    this.awaiting = -1
    const updates = sendableUpdates(state)
    if (updates.length === 0) return
    this.inFlight = this.opts.send({ type: "push", version, updates: updates.map(u => ({ client_id: u.clientID, changes: u.changes.toJSON() })) })
  }

  // reset forgets a push on its way, for a socket that connected again: its
  // answer, if any, went with the old one.
  reset(): void {
    this.inFlight = false
    this.awaiting = -1
  }

  handle(msg: RoomOut): void {
    switch (msg.type) {
      case "pushed": {
        this.inFlight = false
        const synced = getSyncedVersion(this.opts.getState())
        if (msg.accepted) {
          this.awaiting = msg.version
        } else if (msg.version > synced) {
          // The room has updates this editor lacks: take them, then push.
          this.opts.send({ type: "pull", version: synced })
          return
        }
        this.flush()
        return
      }
      case "error":
        // The room refused a push; its pushed answer follows. Nothing waits.
        this.inFlight = false
        return
      case "updates":
        this.receiving = true
        try {
          this.receive(msg.updates)
        } finally {
          this.receiving = false
        }
        this.flush()
        return
    }
  }

  private receive(updates: RoomUpdate[]): void {
    for (const u of updates) {
      const state = this.opts.getState()
      const version = getSyncedVersion(state)
      if (u.version <= version) continue
      if (u.version !== version + 1) {
        this.opts.send({ type: "pull", version })
        return
      }
      const changes = ChangeSet.fromJSON(u.changes)
      const tr = receiveUpdates(state, [{ changes, clientID: u.client_id }])
      this.opts.dispatch(tr)
      if (tr.docChanged && this.opts.onRemote) {
        const ranges: { from: number; to: number }[] = []
        tr.changes.iterChangedRanges((_fromA, _toA, fromB, toB) => ranges.push({ from: fromB, to: toB }))
        this.opts.onRemote(u.author_kind, ranges, u.author, tr)
      }
    }
  }
}

// LastEdit keeps the inverse of the agent's newest edit, mapped over every
// change made after it, so Undo takes back that edit alone, wherever the
// text has moved since.
export class LastEdit {
  private inverse: ChangeSet | null = null

  take(tr: Transaction): void {
    this.inverse = tr.changes.invert(tr.startState.doc)
  }

  map(changes: ChangeDesc | ChangeSet): void {
    if (this.inverse) this.inverse = this.inverse.map(changes as ChangeSet)
  }

  // undo gives the change that takes the edit back, once, and forgets it.
  undo(): ChangeSet | null {
    const inverse = this.inverse
    this.inverse = null
    return inverse && !inverse.empty ? inverse : null
  }

  forget(): void {
    this.inverse = null
  }

  get held(): boolean {
    return this.inverse !== null
  }
}
