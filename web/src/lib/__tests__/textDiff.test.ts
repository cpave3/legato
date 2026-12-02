import { describe, expect, it } from "vitest"
import { lineDiff, textFileDiff } from "../textDiff"

describe("lineDiff", () => {
  it("keeps, removes and adds lines, numbering each in its text", () => {
    const lines = lineDiff("# Spec\nStore the rows.\nEnd\n", "# Spec\nStore the rows in SQLite.\nNo replication.\nEnd\n")
    expect(lines.map(line => `${line.kind} ${line.old_no} ${line.new_no} ${line.text}`)).toEqual([
      "ctx 1 1 # Spec",
      "del 2 0 Store the rows.",
      "add 0 2 Store the rows in SQLite.",
      "add 0 3 No replication.",
      "ctx 3 4 End",
    ])
  })

  it("finds nothing between equal texts", () => {
    expect(lineDiff("a\nb\n", "a\nb\n").every(line => line.kind === "ctx")).toBe(true)
    expect(textFileDiff("spec.md", "a\nb\n", "a\nb\n").hunks).toEqual([])
  })
})

describe("textFileDiff", () => {
  it("gives each change far from the others a hunk of its own, with its context", () => {
    const before = Array.from({ length: 20 }, (_, i) => `line ${i + 1}`).join("\n")
    const after = before.replace("line 2\n", "line two\n").replace("line 18\n", "line eighteen\n")
    const diff = textFileDiff("spec.md", before, after, 2)
    expect(diff.hunks.map(hunk => hunk.header)).toEqual(["@@ -1,4 +1,4 @@", "@@ -16,5 +16,5 @@"])
    expect(diff.hunks[0].lines.map(line => line.kind)).toEqual(["ctx", "del", "add", "ctx", "ctx"])
  })

  it("merges changes whose context touches", () => {
    const diff = textFileDiff("spec.md", "a\nb\nc\nd\ne\n", "A\nb\nc\nd\nE\n", 2)
    expect(diff.hunks).toHaveLength(1)
  })
})
