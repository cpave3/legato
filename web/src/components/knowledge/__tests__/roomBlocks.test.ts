import { describe, expect, it } from "vitest"
import { ChangeSet, EditorSelection, EditorState } from "@codemirror/state"
import { collab, getSyncedVersion, receiveUpdates } from "@codemirror/collab"
import { findBlocks, renderedBlocks, roomBlocks } from "../roomBlocks"

const TABLE = "| a | b |\n|---|:-:|\n| 1 | 2 |"
const MERMAID = "```mermaid\ngraph TD\n  A --> B\n```"

function state(doc: string, anchor = 0, head = anchor) {
  return EditorState.create({
    doc,
    selection: EditorSelection.single(anchor, head),
    extensions: [collab({ startVersion: 0, clientID: "tab-a" }), roomBlocks],
  })
}

describe("findBlocks", () => {
  it("finds top-level tables and closed mermaid fences, and nothing else", () => {
    const doc = `intro\n\n${TABLE}\n\n${MERMAID}\n\n\`\`\`go\nfunc main() {}\n\`\`\`\n\n\`\`\`mermaid\ngraph LR\n  open`
    const tableFrom = doc.indexOf("| a")
    const mermaidFrom = doc.indexOf("```mermaid")
    expect(findBlocks(state(doc))).toEqual([
      { kind: "table", from: tableFrom, to: tableFrom + TABLE.length, source: TABLE },
      { kind: "mermaid", from: mermaidFrom, to: mermaidFrom + MERMAID.length, source: "graph TD\n  A --> B" },
    ])
  })

  it("leaves tables inside lists and quotes as text", () => {
    const doc = `- item\n\n  ${TABLE.split("\n").join("\n  ")}\n\n> ${TABLE.split("\n").join("\n> ")}\n`
    expect(findBlocks(state(doc))).toEqual([])
  })

  it("finds a fence named Mermaid in any case, with or without more after the name", () => {
    expect(findBlocks(state("```Mermaid\ngraph TD\n```")).map(b => b.kind)).toEqual(["mermaid"])
    expect(findBlocks(state("```mermaid title=\"Flow\"\ngraph TD\n```")).map(b => b.kind)).toEqual(["mermaid"])
    expect(findBlocks(state("```mermaidish\ngraph TD\n```"))).toEqual([])
  })

  it("leaves an indented table or fence as text, since a drawn block covers whole lines", () => {
    expect(findBlocks(state(`intro\n\n  ${TABLE.split("\n").join("\n  ")}\n\n ${MERMAID.split("\n").join("\n ")}`))).toEqual([])
  })
})

describe("renderedBlocks", () => {
  const doc = `intro\n\n${TABLE}\n\n${MERMAID}\n\nend`
  const table = { from: doc.indexOf("| a"), to: doc.indexOf("| a") + TABLE.length }
  const fence = { from: doc.indexOf("```"), to: doc.indexOf("```") + MERMAID.length }

  it("draws every block the selection is outside", () => {
    expect(renderedBlocks(state(doc, 0)).map(b => b.kind)).toEqual(["table", "mermaid"])
  })

  it("shows a block's source while the selection touches it", () => {
    expect(renderedBlocks(state(doc, table.from)).map(b => b.kind)).toEqual(["mermaid"])
    expect(renderedBlocks(state(doc, table.to)).map(b => b.kind)).toEqual(["mermaid"])
    expect(renderedBlocks(state(doc, fence.from + 3)).map(b => b.kind)).toEqual(["table"])
    expect(renderedBlocks(state(doc, 0, fence.from + 1)).map(b => b.kind)).toEqual([])
  })

  it("follows the selection as it moves", () => {
    const inside = state(doc, table.from + 2)
    expect(renderedBlocks(inside).map(b => b.kind)).toEqual(["mermaid"])
    const out = inside.update({ selection: { anchor: doc.length } }).state
    expect(renderedBlocks(out).map(b => b.kind)).toEqual(["table", "mermaid"])
  })

  it("draws a merged change inside a drawn block with the merged source", () => {
    const s = state(doc, 0)
    const at = doc.indexOf("A --> B") + "A --> B".length
    const remote = ChangeSet.of({ from: at, insert: "\n  B --> C" }, doc.length)
    const merged = receiveUpdates(s, [{ changes: remote, clientID: "obsidian" }]).state
    expect(getSyncedVersion(merged)).toBe(1)
    expect(merged.doc.toString()).toBe(doc.replace("A --> B", "A --> B\n  B --> C"))
    expect(renderedBlocks(merged).find(b => b.kind === "mermaid")?.source).toBe("graph TD\n  A --> B\n  B --> C")
  })

  it("keeps a block being edited as source when a change merges before it", () => {
    let s = state(doc, table.from + 2)
    s = s.update({ changes: { from: table.from + 2, insert: "x" }, selection: { anchor: table.from + 3 } }).state
    const remote = ChangeSet.of({ from: 0, insert: "Lead line\n" }, doc.length)
    const merged = receiveUpdates(s, [{ changes: remote, clientID: "obsidian" }]).state
    expect(merged.doc.toString()).toBe("Lead line\n" + doc.slice(0, table.from + 2) + "x" + doc.slice(table.from + 2))
    expect(merged.selection.main.head).toBe(table.from + 3 + "Lead line\n".length)
    expect(renderedBlocks(merged).map(b => b.kind)).toEqual(["mermaid"])
  })

  it("shows a block as text once a change breaks it", () => {
    const s = state(doc, 0)
    const closing = doc.lastIndexOf("```")
    const broken = s.update({ changes: { from: closing, to: closing + 3 } }).state
    expect(renderedBlocks(broken).map(b => b.kind)).toEqual(["table"])
  })
})
