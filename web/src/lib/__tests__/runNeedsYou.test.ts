import { describe, expect, it } from "vitest"
import { runNeedsYou } from "../runNeedsYou"
import type { RunWork } from "../card-work-types"
import type { WorkflowRunView } from "../workflow"
import surfaces from "./fixtures/work-surfaces.json"

const step = (path: string, status: string, extra = {}) => {
  const slash = path.lastIndexOf("/")
  return { run_id: "wr-1", path, parent_path: slash < 0 ? "" : path.slice(0, slash), step_id: path.slice(slash + 1), step_order: 0, title: path, executor_type: "task.context", resolved_inputs_json: "{}", outputs_json: "{}", status, latest_attempt: 1, ...extra }
}
const run = (work: unknown, steps: unknown[], details = {}) => ({ run: { id: "wr-1", status: "waiting", current_step_id: "", created_at: "2026-11-25T10:00:00Z" }, steps, attempts: [], artifacts: [], details, work }) as unknown as WorkflowRunView
const decision = (extra = {}) => ({ id: "stall:x", kind: "stall", verb: "Decide", target: "/workflows/runs/wr-1", reason: "it stopped", ...extra })
const only = (view: WorkflowRunView) => {
  const rows = runNeedsYou(view, [], [])
  expect(rows).toHaveLength(1)
  if (rows[0].kind !== "item") throw new Error("not an item")
  return rows[0]
}

// A loop's pass's step (LEG-490) is drawn in its own node inside its
// loop's (graph version 2, LEG-484) and acted on by its path.
it("puts a decision of a pass's step in its own node, by its path", () => {
  const row = only(run({ decisions: [decision({ run: { id: "wr-1", step: "review/1/pass" }, choices: [{ id: "retry", label: "Retry" }] })] }, [step("review", "running"), step("review/1/pass", "paused")]))
  expect(row).toMatchObject({ node: "step:review/pass", run: { step: "review/1/pass" } })
})

// A stuck loop (LEG-593) offers the choices of its decision, the first the
// primary; End asks in a steward's words when the loop is stewarded.
describe("a review loop's decision", () => {
  const stuck = (steward: boolean, choices: { id: string; label: string }[]) => only(run({ decisions: [decision({ id: "stuck_review:rl-1", kind: "stuck_review", run: { id: "wr-1", step: "steward/1/watch" }, choices })] },
    [step("steward", "running"), step("steward/1/watch", "waiting", { executor_type: "github.pr.review.wait" })], { "steward/1/watch": steward ? { steward: { held: true } } : {} }))

  it("offers Watch again and End of a steward", () => {
    const row = stuck(true, [{ id: "watch_again", label: "Watch again" }, { id: "end", label: "End the review" }])
    expect(row.run).toEqual({ step: "steward/1/watch", stepActions: true })
    expect(row.node).toBe("step:steward/watch")
    const actions = row.item.actions ?? []
    expect(actions.map(action => [action.label, action.intent])).toEqual([["Watch again", "primary"], ["End the review", undefined]])
    expect(actions[1].confirmation).toContain("End the steward?")
  })

  it("offers Message the author as a reply, and End as stuck when no steward watches", () => {
    const actions = stuck(false, [{ id: "another_pass", label: "Run another pass" }, { id: "message", label: "Message the author" }, { id: "end", label: "End the review" }]).item.actions ?? []
    expect(actions.map(action => action.id)).toEqual(["another_pass", "message", "end"])
    expect(actions[1].requires_text).toBe(true)
    expect(actions[2].confirmation).toContain("as stuck")
  })
})

// The fixture items every surface is drawn from: a run shows the decisions of
// its item that are its, with the reason the card shows, and no other.
it.each(Object.entries(surfaces.runs))("shows of %s what the engine serves", (_, work) => {
  const of = work as unknown as RunWork
  const rows = runNeedsYou(run(of, []), [], [])
  expect(rows.map(row => row.kind === "item" && row.item.title)).toEqual(of.decisions.map(d => d.reason))
})

it("shows nothing of a run whose server sends no work", () => {
  expect(runNeedsYou(run(undefined, [step("gate", "waiting_manual")]), [], [])).toEqual([])
})
