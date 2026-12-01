import { describe, expect, it } from "vitest"
import { runNeedsYou } from "../runNeedsYou"
import type { Approval } from "../approvals"
import type { AttentionItem } from "../attention"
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

// A stall of a review loop is decided by what its step takes now, which the
// server says: never by the choices of the decision, which name what it may
// not take.
describe("a stall of a review loop", () => {
  const choices = [{ id: "open_run", label: "Open run" }, { id: "message", label: "Message the author" }, { id: "end", label: "End the review" }]
  const stalled = (actions: string[] | undefined, type = "github.pr.review.pass") => only(run({ decisions: [decision({ id: "stall:pass_slow|rl-1|", run: { id: "wr-1", step: "pass" }, choices })] },
    [step("pass", "waiting", { executor_type: type })], { pass: { phase: "waiting_for_author", pass: 1, summary: "", blocking_open: 1, reviews: null, loop_id: "rl-1", actions } }))

  it("offers what the step takes, through its action route", () => {
    const row = stalled(["another_pass", "message"])
    expect(row.run).toEqual({ step: "pass", stepActions: true })
    expect((row.item.actions ?? []).map(action => [action.label, action.intent, action.requires_text])).toEqual([["Run another pass", "primary", undefined], ["Message the author", undefined, true]])
  })

  it("asks before End, in a steward's words only for a steward's", () => {
    expect(stalled(["end"]).item.actions?.[0].confirmation).toContain("as stuck")
  })

  it("offers what a paused step takes, when its step is paused instead", () => {
    const row = only(run({ decisions: [decision({ run: { id: "wr-1", step: "pass" }, choices: [{ id: "retry", label: "Retry" }] })] }, [step("pass", "paused", { executor_type: "github.pr.review.pass" })]))
    expect(row.run).toEqual({ step: "pass" })
    expect((row.item.actions ?? []).map(action => action.id)).toEqual(["retry"])
  })

  it("offers nothing while the step takes nothing", () => {
    expect(stalled(undefined).item.actions).toEqual([])
  })

  it("takes another pass of the old inline step by its own route, and nothing else", () => {
    const row = stalled(["another_pass", "message"], "github.pr.review_passes")
    expect(row.run).toEqual({ step: "pass" })
    expect((row.item.actions ?? []).map(action => action.id)).toEqual(["another_pass"])
  })
})

// The fixture items every surface is drawn from: a run shows the decisions of
// its item that are its, with the reason the card shows, and no other.
it.each(Object.entries(surfaces.runs))("shows of %s what the engine serves", (_, work) => {
  const of = work as unknown as RunWork
  const rows = runNeedsYou(run(of, []), [], [])
  expect(rows.map(row => row.kind === "item" && row.item.title)).toEqual(of.decisions.map(d => d.reason))
})

// What is last known is only checked: the request's own controls are not drawn.
it("draws a request of a decision last known as a row to check it", () => {
  const approval = { id: "ap-1", status: "pending" } as unknown as Approval
  const item = { id: "att-1", status: "open", producer: "operator_items", source_key: "oi-1" } as unknown as AttentionItem
  const asked = (last_known: boolean) => runNeedsYou(run({ decisions: [
    decision({ id: "approval:ap-1", kind: "approval", verb: "Answer", target: "/approvals/ap-1", last_known }),
    decision({ id: "question:oi-1", kind: "question", verb: "Answer", target: "/agents?task=card", last_known })] }, []), [item], [approval])
  expect(asked(false)).toMatchObject([{ kind: "approval", approval }, { kind: "item", item }])
  const rows = asked(true)
  expect(rows.map(row => row.kind === "item" && [row.item.producer, row.item.reason, ...(row.item.actions ?? []).map(each => `${each.kind} ${each.href}`)])).toEqual([
    ["run", "Last known", "navigate /approvals/ap-1"], ["run", "Last known", "navigate /agents?task=card"]])
})

it("shows nothing of a run whose server sends no work", () => {
  expect(runNeedsYou(run(undefined, [step("gate", "waiting_manual")]), [], [])).toEqual([])
})
