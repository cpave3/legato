import type { RelatedRun, RelatedWorkItem } from "./task-activity"
import { UNDER_WAY } from "./relatedWork"
import { elapsed, parseTime, runState, runSummary, stepPosition, stepSegments, type Segment, type Tone } from "./workflowView"

// How Related work draws a task's workflow runs (LEG-793): each top-level run
// with the runs its steps started, and theirs, as one tree. Only the run at
// the end of the line the work is on says what it is doing.

export interface RunNode {
  item: RelatedWorkItem
  run: RelatedRun
  // The runs it started, oldest first.
  children: RunNode[]
}

const underWay = (run: RelatedRun) => UNDER_WAY.has(run.status)
const byAge = (a: RunNode, b: RunNode) => parseTime(a.run.created_at) - parseTime(b.run.created_at)

// runForest puts each run under the run that started it. A run whose caller
// is not listed is a tree of its own. The trees keep the order the items came
// in; the work that is not a run is the rest.
export function runForest(items: RelatedWorkItem[]): { trees: RunNode[]; rest: RelatedWorkItem[] } {
  const nodes = new Map<string, RunNode>()
  const rest: RelatedWorkItem[] = []
  for (const item of items) {
    if (item.kind === "workflow_run" && item.run) nodes.set(item.run.id, { item, run: item.run, children: [] })
    else rest.push(item)
  }
  const trees: RunNode[] = []
  for (const node of nodes.values()) {
    const parent = node.run.parent_run_id ? nodes.get(node.run.parent_run_id) : undefined
    if (parent) parent.children.push(node)
    else trees.push(node)
  }
  for (const node of nodes.values()) node.children.sort(byAge)
  return { trees, rest }
}

// activeChild is the run a run waits on: the newest under way, else, while the
// run itself is under way, the one its current step started (a child that
// failed with the step paused on it).
function activeChild(node: RunNode): RunNode | undefined {
  const going = node.children.filter((child) => underWay(child.run))
  if (going.length) return going[going.length - 1]
  if (!underWay(node.run)) return undefined
  const started = node.children.filter((child) => child.run.parent_step_path && child.run.parent_step_path === node.run.current_step_id)
  return started[started.length - 1]
}

// activeLine is the line the work is on, from the top run to the run at its
// end.
export function activeLine(root: RunNode): RunNode[] {
  const line = [root]
  for (let next = activeChild(root); next; next = activeChild(next)) line.push(next)
  return line
}

function* walk(node: RunNode): Generator<RunNode> {
  yield node
  for (const child of node.children) yield* walk(child)
}

export function treeUnderWay(root: RunNode): boolean {
  for (const node of walk(root)) if (underWay(node.run)) return true
  return false
}

// needingRun is the run in a tree that needs the operator for sure, if one
// does.
export function needingRun(root: RunNode): RunNode | undefined {
  for (const node of walk(root)) if (underWay(node.run) && node.run.needs_attention && !node.run.attention_last_known) return node
  return undefined
}

// treeState is the one state a piece of work shows: Needs you when a run in it
// needs the operator, else that of the run at the end of its line; the top
// run's once nothing is under way.
export function treeState(root: RunNode): { tone: Tone; label: string } {
  if (!treeUnderWay(root)) return runState(root.run)
  if (needingRun(root)) return { tone: "needs", label: "Needs you" }
  const line = activeLine(root)
  return runState(line[line.length - 1].run)
}

const rank: Record<Tone, number> = { needs: 0, error: 1, live: 2, idle: 3, done: 4 }

// treesInOrder puts what needs the operator first, then what failed, then
// what runs, then what waits, each newest first as given.
export function treesInOrder(trees: RunNode[]): RunNode[] {
  return trees.map((tree, index) => ({ tree, index, rank: rank[treeState(tree).tone] }))
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map(({ tree }) => tree)
}

export function treeRunCount(root: RunNode): number {
  return [...walk(root)].length
}

// relatedTally is what the Related button counts: a run and the runs it
// started once, as the panel lists them; and whether any work is under way.
export function relatedTally(items: RelatedWorkItem[]): { count: number; live: boolean } {
  const { trees, rest } = runForest(items)
  return { count: trees.length + rest.length, live: trees.some(treeUnderWay) || rest.some((item) => UNDER_WAY.has(item.status)) }
}

// ---------- Rows ----------

// What sits on the line where a run's row meets it: a ring for a run that
// waits on the run it started, else the run's state.
export type Marker = "ring" | "live" | "needs" | "error" | "paused" | "done" | "idle" | "more"

interface RowPlace {
  depth: number
  // For each column left of the row's own: whether a pipe runs through it,
  // because the run of that column has children still to come.
  guides: boolean[]
  // The row is its caller's last child: an └, else a ├.
  last: boolean
  // Lines hang from it.
  kids: boolean
}

export type TreeRow =
  | (RowPlace & { kind: "run"; node: RunNode; marker: Marker; position: string; waits: boolean })
  | (RowPlace & { kind: "fold"; key: string; label: string; marker: Marker })
  | { kind: "now"; node: RunNode; depth: number; guides: boolean[]; kids: boolean; text: string; tone?: Tone; segments?: Segment[]; at?: string }

type View =
  | { kind: "run"; node: RunNode; children: View[] }
  | { kind: "fold"; key: string; label: string; marker: Marker; children: View[] }

const finished = (run: RelatedRun) => run.status === "succeeded" || run.status === "skipped"

// view is a run with what its children show: two or more finished runs fold
// into one line, until opened.
function view(node: RunNode, opened: Set<string>, swap: Map<RunNode, View>): View {
  const done = node.children.filter((child) => finished(child.run) && child.children.length === 0)
  const fold = done.length >= 2 && !opened.has(`${node.run.id}/finished`)
  const children: View[] = []
  if (fold) children.push({ kind: "fold", key: `${node.run.id}/finished`, label: `${done.length} finished runs`, marker: "done", children: [] })
  for (const child of node.children) {
    if (fold && done.includes(child)) continue
    children.push(swap.get(child) ?? view(child, opened, swap))
  }
  return { kind: "run", node, children }
}

// A line more than four runs deep keeps its first run inside and its last
// two, and folds the rest into "N runs between", until opened.
function deepFold(root: RunNode, opened: Set<string>): Map<RunNode, View> {
  const swap = new Map<RunNode, View>()
  const line = activeLine(root)
  const key = `${root.run.id}/between`
  if (line.length <= 4 || opened.has(key)) return swap
  const hidden = line.slice(2, line.length - 2)
  const label = `${hidden.length} ${hidden.length === 1 ? "run" : "runs"} between`
  swap.set(hidden[0], { kind: "fold", key, label, marker: "more", children: [view(line[line.length - 2], opened, new Map())] })
  return swap
}

function markerOf(run: RelatedRun, waits: boolean): Marker {
  if (run.waiting_at === "paused") return "paused"
  if (waits) return "ring"
  const { tone } = runState(run)
  return tone === "live" || tone === "needs" || tone === "error" || tone === "done" ? tone : "idle"
}

// position is where a run is among its steps, or how long it took.
function position(run: RelatedRun): string {
  if (finished(run)) return run.started_at && run.completed_at ? elapsed(run.started_at, run.completed_at) : ""
  const at = stepPosition(run, run.steps ?? [])
  return at ? `${at.number}/${at.total}` : ""
}

// nowText is what a run says it is doing, with its steps when withBar.
function nowText(run: RelatedRun, withBar: boolean): { text: string; tone?: Tone; segments?: Segment[]; at?: string } {
  const summary = runSummary(run)
  const steps = run.steps ?? []
  if (!withBar || !steps.length) return { text: summary.text, tone: summary.tone }
  const at = stepPosition(run, steps)
  return { text: summary.text, tone: summary.tone, segments: stepSegments(run, steps), at: at ? `${at.number} of ${at.total}` : `${steps.length} of ${steps.length}` }
}

// treeRows lays a tree out as rows, as a file tree is drawn. In a tree under
// way the run at the end of the line says what it is doing under its row; in
// a finished one (finished: true) a run that failed says why.
export function treeRows(root: RunNode, opened: Set<string>, options: { finished?: boolean } = {}): TreeRow[] {
  const line = new Set(activeLine(root))
  const end = [...line][line.size - 1]
  const rows: TreeRow[] = []
  const says = (node: RunNode, depth: number) => options.finished ? depth > 0 && node.run.status === "failed" : node === end
  const visit = (v: View, depth: number, guides: boolean[], last: boolean) => {
    const kids = v.children.length > 0
    if (v.kind === "fold") {
      rows.push({ kind: "fold", key: v.key, label: v.label, marker: v.marker, depth, guides, last, kids })
    } else if (depth > 0) {
      const waits = line.has(v.node) && v.node !== end
      rows.push({ kind: "run", node: v.node, marker: markerOf(v.node.run, waits), position: position(v.node.run), waits, depth, guides, last, kids })
    }
    if (v.kind === "run" && says(v.node, depth)) {
      rows.push({ kind: "now", node: v.node, depth, guides: depth > 0 ? [...guides, !last] : [], kids, ...nowText(v.node.run, !options.finished) })
    }
    const next = depth > 0 ? [...guides, !last] : []
    v.children.forEach((child, i) => visit(child, depth + 1, next, i === v.children.length - 1))
  }
  visit(view(root, opened, deepFold(root, opened)), 0, [], true)
  return rows
}
