import type { DiffHunk, DiffLine, FileDiff } from "./review"

// The diff between two texts by line, as DiffView draws one: what a plan's
// revision changed from another (LEG-766). A longest-common-subsequence
// diff, exact and small enough for a document of a few thousand lines;
// past maxCells the texts are shown as one replaced block.

const maxCells = 4_000_000

/** lineDiff is the lines of before and after, each kept, removed or added. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = splitLines(before)
  const b = splitLines(after)
  // The common head and tail need no table.
  let head = 0
  while (head < a.length && head < b.length && a[head] === b[head]) head++
  let tail = 0
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++
  const midA = a.slice(head, a.length - tail)
  const midB = b.slice(head, b.length - tail)

  const lines: DiffLine[] = []
  let oldNo = 0, newNo = 0
  const keep = (text: string) => lines.push({ kind: "ctx", old_no: ++oldNo, new_no: ++newNo, text })
  const remove = (text: string) => lines.push({ kind: "del", old_no: ++oldNo, new_no: 0, text })
  const add = (text: string) => lines.push({ kind: "add", old_no: 0, new_no: ++newNo, text })

  a.slice(0, head).forEach(keep)
  for (const [kind, text] of diffMiddle(midA, midB)) {
    if (kind === "ctx") keep(text)
    else if (kind === "del") remove(text)
    else add(text)
  }
  a.slice(a.length - tail).forEach(keep)
  return lines
}

type LineEdit = ["ctx" | "del" | "add", string]

// diffMiddle is the edits from a to b by their longest common subsequence;
// past maxCells, all of a removed and all of b added.
function diffMiddle(a: string[], b: string[]): LineEdit[] {
  const edits: LineEdit[] = []
  if (a.length * b.length > maxCells) return [...a.map(text => ["del", text] as LineEdit), ...b.map(text => ["add", text] as LineEdit)]
  const lengths = commonLengths(a, b)
  const width = b.length + 1
  let i = 0, j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) { edits.push(["ctx", a[i]]); i++; j++ }
    else if (lengths[(i + 1) * width + j] >= lengths[i * width + j + 1]) edits.push(["del", a[i++]])
    else edits.push(["add", b[j++]])
  }
  a.slice(i).forEach(text => edits.push(["del", text]))
  b.slice(j).forEach(text => edits.push(["add", text]))
  return edits
}

// commonLengths[i * (b.length + 1) + j] is the longest common run of a[i:]
// and b[j:].
function commonLengths(a: string[], b: string[]): Uint32Array {
  const width = b.length + 1
  const lengths = new Uint32Array((a.length + 1) * width)
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lengths[i * width + j] = a[i] === b[j]
        ? lengths[(i + 1) * width + j + 1] + 1
        : Math.max(lengths[(i + 1) * width + j], lengths[i * width + j + 1])
    }
  }
  return lengths
}

function splitLines(text: string): string[] {
  if (text === "") return []
  const lines = text.split("\n")
  if (lines[lines.length - 1] === "") lines.pop()
  return lines
}

/** textFileDiff is the diff of two texts as one file of hunks, each change
 * with `context` unchanged lines around it; no hunks when they are equal. */
export function textFileDiff(path: string, before: string, after: string, context = 3): FileDiff {
  const lines = lineDiff(before, after)
  // Each change's lines with their context, ranges that touch merged.
  const ranges: [number, number][] = []
  lines.forEach((line, index) => {
    if (line.kind === "ctx") return
    const from = Math.max(0, index - context), to = Math.min(lines.length - 1, index + context)
    const last = ranges[ranges.length - 1]
    if (last && from <= last[1] + 1) last[1] = Math.max(last[1], to)
    else ranges.push([from, to])
  })
  const hunks: DiffHunk[] = ranges.map(([from, to]) => {
    const part = lines.slice(from, to + 1)
    // Where the hunk starts in each text: the line numbers before it, plus one.
    const oldStart = lines.slice(0, from).filter(line => line.kind !== "add").length + 1
    const newStart = lines.slice(0, from).filter(line => line.kind !== "del").length + 1
    const header = `@@ -${oldStart},${part.filter(line => line.kind !== "add").length} +${newStart},${part.filter(line => line.kind !== "del").length} @@`
    return { header, anchor: header, lines: part }
  })
  return { old_path: path, new_path: path, status: "modified", hunks }
}
