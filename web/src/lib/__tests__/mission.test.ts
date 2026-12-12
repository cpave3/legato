import { describe, expect, it } from "vitest"
import mission from "./fixtures/mission.json"
import behind from "./fixtures/mission-github-behind.json"
import { invalidationsFor } from "../querySync"
import { buildMission, checkLabel, clock, decisionContext, decisionHref, knownAt, machineText, missionBadge, missionTab, movingDetail, sourceNotice } from "../mission"
import { legatoHref } from "../navigation"
import { railPage } from "../needsYou"
import type { WorkItem, WorkView } from "../workItems"

const page = mission as unknown as WorkView
const item = (over: Partial<WorkItem>): WorkItem => ({ task_id: "t-1", key: "LEG-1", state: "building", lane: "moving", rule: "agent_running", unblocks: { count: 0, items: [] }, behind: [], as_of: "2026-11-30T05:21:08Z", ...over })
const rowsOf = (view: WorkView) => {
  const built = buildMission(view)
  return { needs_you: built.needs.length + built.may.length, stalled: built.stalled.length, blocked: built.groups.flatMap((group) => group.rows).length, moving: built.moving.length, done: built.done.length }
}

describe("the lanes", () => {
  it.each([["page 1", page], ["GitHub behind", behind as unknown as WorkView]])("have a row for each item: %s", (_, view) => {
    const rows = rowsOf(view)
    expect(Object.values(rows).reduce((a, b) => a + b)).toBe(view.items.length)
    for (const [lane, count] of Object.entries(view.lanes)) expect([lane, rows[lane as keyof typeof rows]]).toEqual([lane, count])
  })

  it("rank Needs you as the engine does, and set apart what is last known", () => {
    expect(buildMission(page).needs.map((each) => each.key)).toEqual(["LEG-731", "PROP-629", "AG-11041", "ATD-6"])
    const built = buildMission(behind as unknown as WorkView)
    expect(built.needs.map((each) => each.key)).toEqual(["PROP-629"])
    expect(built.may.map((each) => each.key)).toEqual(["AG-11041", "ATD-6", "LEG-731"])
    expect(built.counts.needs_you).toBe("1–4")
    expect(built.clear).toBe(false)
  })

  it("keep an item of Needs you that the engine ranks nowhere", () => {
    const built = buildMission({ ...page, items: [item({ lane: "needs_you", state: "needs_decision" })], needs_you: { min: 0, max: 0, certain: true, items: [], may_need_you: [] }, blocked: [], lanes: {} })
    expect(built.may.map((each) => each.key)).toEqual(["LEG-1"])
    expect(built.clear).toBe(false)
  })

  it("put a blocked item under the first that frees it, and one no group has under its own", () => {
    const groups = buildMission(page).groups
    expect(groups.map((group) => [group.key, group.lane, group.rows.map((row) => `${row.through ? "through " : ""}${row.item.key}`)])).toEqual([
      ["LEG-731", "needs_you", ["LEG-730", "through CE-8"]],
      ["PROP-629", "needs_you", ["PROP-608"]],
    ])
    const lone = buildMission({ ...page, blocked: [], items: page.items.filter((each) => each.key === "CE-8") })
    expect(lone.groups.map((group) => group.rows.map((row) => row.item.key))).toEqual([["CE-8"]])
  })

  it("name what a group frees that is no row of it", () => {
    const groups = buildMission({ ...page, items: page.items.map((each) => each.key === "CE-8" ? { ...each, lane: "moving", state: "building" } : each) }).groups
    expect(groups[0].rows.map((row) => row.item.key)).toEqual(["LEG-730"])
    expect(groups[0].also.map((freed) => freed.key)).toEqual(["CE-8"])
  })
})

describe("a decision's button", () => {
  const decided = (target: string, over: Partial<WorkItem> = {}, kind = "merge") => item({ decision: { id: "d", kind, verb: "Merge #7", target, reason: "" }, ...over })
  it("opens GitHub, or a page of Legato", () => {
    expect(decisionHref(decided("https://github.com/acme/widget/pull/7"))).toEqual({ external: "https://github.com/acme/widget/pull/7" })
    expect(decisionHref(decided("/workflows/runs/wr-1"))).toEqual({ path: "/workflows/runs/wr-1" })
    for (const target of ["javascript:alert(1)", "http://evil.test", "//evil.test/x", ""]) expect(decisionHref(decided(target))).toBeNull()
  })
  it("opens the card for a page of the worker a card is away on", () => {
    const worker = { instance_id: "w-1", name: "legato-1" }
    expect(decisionHref(decided("/plans/p", { worker }, "plan"))).toEqual({ path: "/board?highlight_task=t-1" })
    expect(decisionHref(decided("/board?highlight_task=t-1", { worker }, "bring_home"))).toEqual({ path: "/board?highlight_task=t-1" })
  })
  it("checks the pull request of a row that is last known", () => {
    expect(checkLabel(decided("https://github.com/acme/widget/pull/7"))).toBe("Check #7")
    expect(checkLabel(decided("/plans/p"))).toBe("Check")
  })
})

describe("the words", () => {
  const now = new Date(2026, 10, 30, 16, 21, 8).getTime()
  it("say the time of day, and the day of another", () => {
    expect(clock(new Date(2026, 10, 30, 9, 5, 7).toISOString(), now)).toBe("09:05")
    expect(clock(new Date(2026, 10, 30, 9, 5, 7).toISOString(), now, true)).toBe("09:05:07")
    expect(clock(new Date(2026, 10, 29, 9, 5).toISOString(), now)).toMatch(/29.* 09:05/)
    expect(clock(undefined, now)).toBe("–")
  })
  it("say what of the machine is known", () => {
    const gib = 1024 ** 3
    expect(machineText({ working: 1, background: 0, cpus: 8, memory: { total_bytes: 31 * gib, available_bytes: 9.4 * gib }, load_average: { one: 2.13 } })).toBe("9.4 of 31 GB free · load 2.1 on 8 CPUs")
    expect(machineText({ working: 1, background: 0 })).toBe("")
  })
  it("say what a source that is behind leaves behind", () => {
    const read_at = new Date(now - 24 * 60_000).toISOString()
    expect(sourceNotice({ name: "github", read_at }, now)).toEqual({ title: "GitHub was last read at 15:57.", detail: "Pull requests and checks are as they were at 15:57. Agents, runs and review loops are current." })
    expect(sourceNotice({ name: "worker", of: "w-1", read_at }, now, { "w-1": "legato-1" }).title).toBe("legato-1 was last heard at 15:57.")
    expect(sourceNotice({ name: "tickets", of: "burnlite" }, now)).toEqual({ title: "burnlite has not been read yet.", detail: "Its tickets are as last known." })
  })
  it("say when a row was known by the oldest of its sources that is behind", () => {
    const sources = [{ name: "github", read_at: "2026-11-30T04:57:08Z", behind: true }, { name: "worker", of: "other", read_at: "2026-11-30T01:00:00Z", behind: true }]
    expect(knownAt(item({ behind: ["github", "worker"], worker: { instance_id: "w-1", name: "legato-1" } }), sources)).toBe("2026-11-30T04:57:08Z")
    expect(knownAt(item({}), sources)).toBe("2026-11-30T05:21:08Z")
  })
  it("count as a range while some are last known", () => {
    expect([missionBadge({ min: 4, max: 4 }), missionBadge({ min: 1, max: 4 }), missionBadge({ min: 0, max: 0 }), missionBadge(), missionBadge({ min: 120, max: 120 })]).toEqual(["4", "1+", undefined, undefined, "99+"])
  })
})

it("reads the items and the count again when the engine writes", () => {
  expect(invalidationsFor({ type: "work_items_changed" }, "").map((each) => each.queryKey)).toEqual([
    ["", "agents"], ["", "work-items"], ["", "attention"], ["", "attention", "rail"], ["", "shipping"], ["", "board"], ["", "task"], ["", "workflow-runs"], ["", "workflow-stats"], ["", "workflow-runs-of"], ["", "workflow-run"], ["", "review-pass-given"], ["", "navigation-summary"]])
})

it("shows an approval on Mission Control, whose rail has a fold of its own", () => {
  expect(legatoHref({ kind: "approval", target: "ap-1" })).toBe("/mission?approval=ap-1")
  expect([railPage("/mission", ""), railPage("/attention", "?approval=x"), railPage("/attention", "?view=all"), railPage("/board", "")]).toEqual(["mission", "mission", "", ""])
})

describe("Direction C copy and tabs", () => {
  it("resolves lane tabs from the URL, defaulting to needs_you", () => {
    expect(missionTab(null)).toBe("needs_you")
    expect(missionTab("needs_you")).toBe("needs_you")
    expect(missionTab("stalled")).toBe("stalled")
    expect(missionTab("blocked")).toBe("blocked")
    expect(missionTab("moving")).toBe("moving")
    expect(missionTab("done")).toBe("done")
    expect(missionTab("untied")).toBe("untied")
    expect(missionTab("bogus")).toBe("needs_you")
  })

  it("trims repeated verb and target words from decision reasons without inventing facts", () => {
    const withDecision = (kind: string, verb: string, reason: string, title = "Work") =>
      item({ title, decision: { id: `${kind}:1`, kind, verb, target: "/x", reason } })

    expect(decisionContext(withDecision("merge", "Merge #511", "#511 is ready to merge"))).toBe("Ready")
    expect(decisionContext(withDecision("merge", "Merge #511 despite e2e failing", "#511 is mergeable, but e2e failing (also failing on main)"))).toBe("e2e failing (also failing on main)")
    expect(decisionContext(withDecision("review", "Review #2170", "#2170 waits only for a required review"))).toBe("Waits for required review")
    expect(decisionContext(withDecision("brief", "Work through brief", "The review waits for you to work through its brief: 7 things"))).toBe("7 things, holds review gate")
    expect(decisionContext(withDecision("brief", "Work through brief", "The review brief has 3 things for you"))).toBe("3 things")
    expect(decisionContext(withDecision("plan", "Open plan", 'The plan "Work" waits for your verdict', "Work"))).toBe("Waits for verdict")
    expect(decisionContext(withDecision("plan", "Open design", 'The design "New layout" waits for your verdict', "Work"))).toBe('"New layout" waits for verdict')
    expect(decisionContext(withDecision("approval", "Answer", "Waits for your approval: git push"))).toBe("Approval: git push")
    expect(decisionContext(withDecision("stuck_review", "Decide", "The review stopped: passes 4 and 5 each found new blockers"))).toBe("The review stopped: passes 4 and 5 each found new blockers")
  })

  it("omits redundant building boilerplate from moving detail while keeping real context", () => {
    expect(movingDetail(item({ state: "building", reason: "The agent is working" }))).toBe("")
    expect(movingDetail(item({ state: "building", reason: "An agent works" }))).toBe("")
    expect(movingDetail(item({ state: "building", reason: "#511 is open: Checks running (go)" }))).toBe("#511 is open: Checks running (go)")
    expect(movingDetail(item({ state: "in_review", reason: "Pass 2 is running" }))).toBe("Pass 2 is running")
  })
})
