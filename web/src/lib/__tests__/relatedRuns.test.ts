import { describe, expect, it } from "vitest"
import type { RelatedRun, RelatedWorkItem } from "../task-activity"
import { activeLine, needingRun, relatedTally, runForest, treeRows, treeState, treesInOrder, type TreeRow } from "../relatedRuns"

const steps = (...statuses: string[]) => statuses.map((status, i) => ({ step_id: `s${i}`, title: `Step ${i + 1}`, status }))

let clock = 0
function run(id: string, over: Partial<RelatedRun> = {}): RelatedWorkItem {
  const r: RelatedRun = { id, title: `Run ${id}`, workflow: `Flow ${id}`, status: "running", created_at: `2026-12-03 10:${String(clock++).padStart(2, "0")}:00`, steps: steps("succeeded", "waiting"), current_step_id: "s1", ...over }
  return { kind: "workflow_run", id, title: r.title, status: r.status, href: `/workflows/runs/${id}`, run: r }
}

// Autopilot fix from Slack → One-off task → Ticket to merged PR → Review loop,
// listed newest first as the activity lists them.
function chain(): RelatedWorkItem[] {
  return [
    run("slack"),
    run("oneoff", { parent_run_id: "slack", parent_step_path: "s1" }),
    run("ticket", { parent_run_id: "oneoff", parent_step_path: "s1" }),
    run("loop", { parent_run_id: "ticket", parent_step_path: "s1", steps: steps("succeeded", "waiting_agent", "pending") }),
  ].reverse()
}

const names = (rows: TreeRow[]) => rows.map((row) => row.kind === "now" ? `now:${row.node.run.id}` : row.kind === "fold" ? `fold:${row.label}` : row.node.run.id)

describe("runForest", () => {
  it("puts each run under the run that started it, and leaves the rest of the work apart", () => {
    const plan: RelatedWorkItem = { kind: "plan", id: "pl-1", title: "Plan", status: "approved", href: "/plans/pl-1" }
    const { trees, rest } = runForest([...chain(), run("other"), plan])
    expect(trees.map((tree) => tree.run.id)).toEqual(["slack", "other"])
    expect(activeLine(trees[0]).map((node) => node.run.id)).toEqual(["slack", "oneoff", "ticket", "loop"])
    expect(rest).toEqual([plan])
  })

  it("keeps a run whose caller is not listed as a tree of its own", () => {
    const { trees } = runForest([run("orphan", { parent_run_id: "gone" })])
    expect(trees.map((tree) => tree.run.id)).toEqual(["orphan"])
  })
})

describe("activeLine", () => {
  it("follows a failed child of the step its caller paused at", () => {
    const { trees } = runForest([
      run("oneoff"),
      run("ticket", { parent_run_id: "oneoff", parent_step_path: "s1", waiting_at: "paused", steps: steps("succeeded", "paused") }),
      run("loop", { parent_run_id: "ticket", parent_step_path: "s1", status: "failed", error: "no pull request", steps: steps("failed") }),
    ])
    expect(activeLine(trees[0]).map((node) => node.run.id)).toEqual(["oneoff", "ticket", "loop"])
  })
})

describe("treeState", () => {
  it("is the innermost run's, so one piece of work has one state", () => {
    expect(treeState(runForest(chain()).trees[0])).toEqual({ tone: "live", label: "Running" })
  })

  it("is Needs you when any run inside needs the operator, and names that run", () => {
    const items = chain().map((item) => item.id === "oneoff" ? { ...item, run: { ...item.run!, needs_attention: true, attention_reason: "manual action required: Merge" } } : item)
    const tree = runForest(items).trees[0]
    expect(treeState(tree)).toEqual({ tone: "needs", label: "Needs you" })
    expect(needingRun(tree)?.run.id).toBe("oneoff")
  })

  it("is the top run's when nothing is under way", () => {
    const tree = runForest([run("done", { status: "succeeded", steps: steps("succeeded") }), run("child", { parent_run_id: "done", status: "succeeded" })]).trees[0]
    expect(treeState(tree)).toEqual({ tone: "done", label: "Done" })
  })
})

describe("treesInOrder", () => {
  it("puts what needs the operator first, then what runs, then what waits", () => {
    const { trees } = runForest([
      run("waits", { waiting_at: "manual", steps: steps("succeeded", "waiting_manual") }),
      run("runs"),
      run("asks", { needs_attention: true }),
    ])
    expect(treesInOrder(trees).map((tree) => tree.run.id)).toEqual(["asks", "runs", "waits"])
  })
})

describe("treeRows", () => {
  it("hangs each run from its caller on a joined line, with the innermost run's now under it", () => {
    const rows = treeRows(runForest(chain()).trees[0], new Set())
    expect(names(rows)).toEqual(["oneoff", "ticket", "loop", "now:loop"])
    const [oneoff, ticket, loop, now] = rows
    // Every run is its caller's last child: an elbow, and no pipe carried on.
    expect(oneoff).toMatchObject({ depth: 1, guides: [], last: true, kids: true, marker: "ring" })
    expect(ticket).toMatchObject({ depth: 2, guides: [false], last: true, marker: "ring" })
    expect(loop).toMatchObject({ depth: 3, guides: [false, false], last: true, kids: false, marker: "live" })
    expect(now).toMatchObject({ kind: "now", guides: [false, false, false], kids: false })
  })

  it("carries a pipe past a finished child to the child its caller waits on", () => {
    const rows = treeRows(runForest([
      run("top"),
      run("refine", { parent_run_id: "top", status: "succeeded", steps: steps("succeeded"), started_at: "2026-12-03 10:00:00", completed_at: "2026-12-03 10:14:00" }),
      run("build", { parent_run_id: "top" }),
    ]).trees[0], new Set())
    expect(names(rows)).toEqual(["refine", "build", "now:build"])
    expect(rows[0]).toMatchObject({ last: false, marker: "done", position: "14m" })
    expect(rows[1]).toMatchObject({ last: true, marker: "live", position: "2/2" })
  })

  it("folds two or more finished runs into one line, until it is opened", () => {
    const items = [
      run("top"),
      run("a", { parent_run_id: "top", status: "succeeded" }),
      run("b", { parent_run_id: "top", status: "succeeded" }),
      run("live", { parent_run_id: "top" }),
    ]
    const tree = runForest(items).trees[0]
    expect(names(treeRows(tree, new Set()))).toEqual(["fold:2 finished runs", "live", "now:live"])
    expect(names(treeRows(tree, new Set(["top/finished"])))).toEqual(["a", "b", "live", "now:live"])
  })

  it("folds the middle of a chain deeper than four runs", () => {
    const items = [
      run("r0"), run("r1", { parent_run_id: "r0" }), run("r2", { parent_run_id: "r1" }),
      run("r3", { parent_run_id: "r2" }), run("r4", { parent_run_id: "r3" }),
    ]
    const tree = runForest(items).trees[0]
    const folded = treeRows(tree, new Set())
    expect(names(folded)).toEqual(["r1", "fold:1 run between", "r3", "r4", "now:r4"])
    expect(folded[1]).toMatchObject({ depth: 2, marker: "more" })
    expect(folded[2]).toMatchObject({ depth: 3 })
    expect(names(treeRows(tree, new Set(["r0/between"])))).toEqual(["r1", "r2", "r3", "r4", "now:r4"])
  })

  it("marks a caller paused on its child's failure, and says why the child failed", () => {
    const rows = treeRows(runForest([
      run("oneoff"),
      run("ticket", { parent_run_id: "oneoff", parent_step_path: "s1", waiting_at: "paused", steps: steps("succeeded", "paused") }),
      run("loop", { parent_run_id: "ticket", parent_step_path: "s1", status: "failed", error: "no pull request", steps: steps("failed") }),
    ]).trees[0], new Set())
    expect(rows.map((row) => row.kind === "now" ? "now" : row.marker)).toEqual(["paused", "error", "now"])
  })

  it("draws the top run's own now when it started nothing", () => {
    const rows = treeRows(runForest([run("single")]).trees[0], new Set())
    expect(rows).toHaveLength(1)
    expect(rows[0]).toMatchObject({ kind: "now", depth: 0 })
  })

  it("leaves the now out of a finished tree, but for a run that failed", () => {
    const tree = runForest([
      run("top", { status: "failed", steps: steps("failed") }),
      run("ok", { parent_run_id: "top", status: "succeeded" }),
      run("bad", { parent_run_id: "top", status: "failed", error: "agent ended", steps: steps("failed") }),
    ]).trees[0]
    expect(names(treeRows(tree, new Set(), { finished: true }))).toEqual(["ok", "bad", "now:bad"])
  })
})

describe("relatedTally", () => {
  it("counts a run and the runs it started once, and says whether work is under way", () => {
    const plan: RelatedWorkItem = { kind: "plan", id: "pl-1", title: "Plan", status: "approved", href: "/plans/pl-1" }
    expect(relatedTally([...chain(), plan])).toEqual({ count: 2, live: true })
    const finished = run("done", { status: "succeeded" })
    expect(relatedTally([finished, plan])).toEqual({ count: 2, live: false })
    const capture: RelatedWorkItem = { kind: "review", id: "rt-1", title: "Default review", status: "capturing", href: "/review/rt-1" }
    expect(relatedTally([finished, capture])).toEqual({ count: 2, live: true })
  })
})
