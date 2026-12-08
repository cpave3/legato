import { describe, expect, it } from "vitest"
import type { CardWork } from "../card-work-types"
import type { ShippingLoop } from "../shipping"
import { briefLeads, loopHistory, passBoxes, readySteps, shippingSections, shippingStatus, stackLayers } from "../shippingStatus"
import { pull } from "./fixtures/pullStatuses"

// What a row of the Shipping page says (LEG-788): which section it is in, its
// look, why it is not ready and who acts next, the steps left, its passes and
// their history, and a stack's layers. All from what the server sent.

const work = (state: string, lane: CardWork["lane"], over: Partial<CardWork> = {}): CardWork => ({ task_id: "LEG-7", key: "LEG-7", state, lane, behind: [], as_of: "2026-11-30T05:21:08Z", ...over })
const layer = (number: number, status: ReturnType<typeof pull>, over = {}) => ({ number, url: `https://github.com/acme/widget/pull/${number}`, state: "open", draft: status.state === "draft", status, ...over })
const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "run", caller: "review-loop", link: "/workflows/runs/wr-1", repo: "acme/widget", task: { id: "LEG-7", title: "Fix login" },
  layers: [layer(12, pull("ready", { head: "c19e7a0aa" }))], phase: "watching", summary: "", pass: 1, max_passes: 5, checks: "passing",
  needs_you: false, open: true, ready: false, work: work("landing", "moving"), ...over,
})
const pass = (n: number, verdict: string, head: string, findings = 0, blocking = 0, state = "posted") =>
  ({ pass: n, state, verdict, head, findings, blocking, started_at: `2026-11-30T05:0${n}:00Z`, ended_at: `2026-11-30T05:0${n}:30Z` })

const brief = (pending: number) => loop({ loop_id: "rl-b" + pending, needs_you: true, phase: "approved",
  work: work("needs_decision", "needs_you", { decision: { id: "brief:rb", kind: "brief", verb: "Open brief", target: "/review/brief/rl-b", reason: `The review waits for you to work through its brief: ${pending} things`, since: "2026-11-30T05:00:00Z" } }),
  brief: { id: "rb", link: "/review/brief/rl-b" + pending, pending, items: [{ kind: "decision", severity: "high", title: "Keep the old grouping?" }] },
  layers: [layer(12, pull("draft"))], passes: [pass(1, "changes", "3f2a1c9", 2, 1), pass(2, "clean", "4e1b0aa")], pass: 2 })
const ready = loop({ loop_id: "rl-ready", ready: true, work: work("ready_to_merge", "needs_you"), passes: [pass(1, "changes", "aaa1111", 3, 1), pass(2, "clean", "4e9a1c2")], pass: 2 })
const fixing = loop({ loop_id: "rl-fix", phase: "changes_requested", pass: 3, max_passes: 5, findings: { total: 10, blocking: 6, nits: 4, open: 2 },
  author: { task: "LEG-7", state: "working" }, work: work("in_review", "moving", { pass: 3 }),
  layers: [layer(12, pull("draft", { head: "c19e7a0" }))], passes: [pass(1, "changes", "3f2a1c9", 5, 3), pass(2, "changes", "8b0d4e1", 3, 2), pass(3, "changes", "c19e7a0", 2, 2)] })
const ciRunning = loop({ loop_id: "rl-ci", phase: "watching", pass: 2, work: work("landing", "moving"),
  layers: [layer(13, pull(["draft", "running"], { pending: ["go", "web"], head: "5e20b3f" }), { draft: true, drafted_by_legato: "2026-11-30T05:01:40Z" })],
  passes: [pass(1, "clean", "a71c0d2"), pass(2, "clean", "5e20b3f")] })
const stack = loop({ loop_id: "rl-stack", phase: "watching", pass: 3, work: work("building", "moving"), author: { task: "LEG-7", state: "working" },
  layers: [layer(48, pull("ready")), layer(49, pull("failing", { failing: ["go"] }), { failing_checks: ["go"] }), layer(50, pull("running", { pending: ["ci/stack"] })), layer(51, pull("ready"))] })
const reeve = loop({ loop_id: "rl-reeve", phase: "stuck", work: work("in_review", "moving"), author: { task: "LEG-7", state: "reeve", reeve_since: "2026-11-30T05:18:00Z" } })
const recheck = loop({ loop_id: "rl-re", phase: "watching", work: work("landing", "moving"), layers: [layer(14, pull("unknown"))] })
const merged = loop({ loop_id: "rl-m", phase: "ended", open: false, outcome: "merged", work: undefined, closed_at: "2026-11-30T03:00:00Z", passes: [pass(1, "changes", "a", 1, 1), pass(2, "clean", "b")] })

describe("the sections", () => {
  it("lead with what waits for the operator, briefs first, then ready, in progress and merged", () => {
    const gate = loop({ loop_id: "rl-gate", needs_you: true, work: work("needs_decision", "needs_you", { decision: { id: "gate:x", kind: "gate", verb: "Decide", target: "", reason: "Merge despite docs?", since: "2026-11-30T04:00:00Z" } }) })
    const sections = shippingSections([merged, fixing, gate, ready, brief(1), stack, brief(7)])
    expect(sections.you.map(each => each.loop_id)).toEqual(["rl-b1", "rl-b7", "rl-gate"])
    expect(sections.ready.map(each => each.loop_id)).toEqual(["rl-ready"])
    expect(sections.progress.map(each => each.loop_id)).toEqual(["rl-fix", "rl-stack"])
    expect(sections.ended.map(each => each.loop_id)).toEqual(["rl-m"])
  })
})

describe("a row's look and words", () => {
  it("names a brief with how many things wait", () => {
    expect(shippingStatus(brief(7))).toMatchObject({ tone: "needs", glyph: "◆", label: "Waiting for you: brief, 7 things" })
    expect(shippingStatus(brief(1)).label).toBe("Waiting for you: brief, 1 thing")
  })

  it("names any other decision the operator owes", () => {
    const gate = loop({ needs_you: true, work: work("needs_decision", "needs_you", { decision: { id: "gate:x", kind: "gate", verb: "Decide", target: "", reason: "Merge despite the failing docs check?" } }) })
    expect(shippingStatus(gate)).toMatchObject({ tone: "needs", label: "Waiting for you: gate", why: "Merge despite the failing docs check?" })
  })

  it("says a ready pull request needs only the merge", () => {
    expect(shippingStatus(ready)).toMatchObject({ tone: "ready", glyph: "✓", label: "Ready to merge", why: "Approved on pass 2 · CI passed · merges cleanly" })
  })

  it("says the agent fixes the findings, and what follows", () => {
    expect(shippingStatus(fixing)).toMatchObject({ tone: "agent", label: "Agent fixing", why: "Agent fixing 2 review findings", who: "The agent", next: "pushes, then pass 4 runs. 2 passes are left." })
  })

  it("says CI runs on an approved draft, and that Legato takes it out of draft after", () => {
    expect(shippingStatus(ciRunning)).toMatchObject({ tone: "wait", busy: true, label: "CI running", why: "CI running (go, web)", who: "CI", next: "passes, then Legato takes it out of draft." })
  })

  it("says which layer of a stack fails, and that the stack can't merge", () => {
    expect(shippingStatus(stack)).toMatchObject({ tone: "fail", glyph: "✕", label: "CI failing", why: "The stack can't merge: #49 CI failing: go", who: "The agent" })
  })

  it("says the author waits on the Reeve", () => {
    expect(shippingStatus(reeve)).toMatchObject({ tone: "wait", label: "Waiting on the Reeve", who: "The Reeve" })
  })

  it("says the operator is asked once the Reeve has not answered the author's question, and how long it has waited (LEG-1026)", () => {
    const asked = new Date(Date.now() - 2 * 60 * 60_000).toISOString()
    const unanswered = loop({ loop_id: "rl-unanswered", phase: "stuck", needs_you: true, work: work("needs_decision", "needs_you"),
      author: { task: "LEG-7", state: "reeve", reeve_since: asked, reeve_wait: "unanswered" } })
    expect(shippingStatus(unanswered)).toMatchObject({ tone: "needs", glyph: "◆", label: "Waiting on the Reeve for 2h: a question", who: "You" })
    expect(shippingSections([unanswered]).you.map(each => each.loop_id)).toEqual(["rl-unanswered"])
  })

  it("says GitHub is rechecking the merge state, never ready", () => {
    expect(shippingStatus(recheck)).toMatchObject({ tone: "wait", busy: true, label: "Rechecking merge state", who: "GitHub" })
  })

  it("#2202: says checks running and blocked by a required review is neither CI failing nor ready to merge", () => {
    const blocked = loop({ layers: [layer(12, pull(["running", "review"]))] })
    expect(shippingStatus(blocked)).toMatchObject({ tone: "wait", label: "CI running" })
    expect(shippingSections([blocked]).progress).toHaveLength(1)
  })

  it("is ended once GitHub says every layer merged, before the loop catches up", () => {
    const settled = loop({ phase: "ended", open: false, outcome: "merged", settling: true, layers: [layer(12, pull("merged"), { state: "merged" })] })
    expect(shippingSections([settled]).ended).toHaveLength(1)
    expect(shippingStatus(settled).label).toBe("Merged")
  })

  it("is its phase, of a server that says no state", () => {
    expect(shippingStatus(loop({ work: undefined, phase: "stuck", summary: "Stuck: out of passes" }))).toMatchObject({ tone: "wait", why: "Stuck: out of passes" })
    expect(shippingStatus(loop({ work: undefined, untied: true, phase: "reviewing", pass: 2 }))).toMatchObject({ label: "Not tied to any work", why: "Reviewing · pass 2 of 5" })
  })

  it("says merged, and a close that was not a merge", () => {
    expect(shippingStatus(merged)).toMatchObject({ tone: "merged", label: "Merged" })
    expect(shippingStatus(loop({ open: false, phase: "ended", outcome: "closed", work: undefined })).label).toBe("Closed, not merged")
  })

  // LEG-787: the server sums up what became of each pull request; the row
  // says that, not the outcome's word.
  it("says what became of each pull request, as the server sums it up", () => {
    expect(shippingStatus(loop({ open: false, phase: "ended", outcome: "closed", summary: "#7 merged · #8 closed, not merged", work: undefined })).label).toBe("#7 merged · #8 closed, not merged")
    expect(shippingStatus(loop({ open: false, phase: "ended", outcome: "closed", summary: "Merged", work: undefined }))).toMatchObject({ tone: "merged", label: "Merged" })
  })
})

describe("a failure behind a draft", () => {
  // GitHub's verdict leads with Draft; a failing check or a conflict is a
  // reason after it, and still the row's failure.
  const draftFailing = loop({ loop_id: "rl-df", phase: "watching", layers: [layer(15, pull(["draft", "failing"]), { draft: true })] })
  it("is the row's failure, and CI's step fails", () => {
    expect(shippingStatus(draftFailing)).toMatchObject({ tone: "fail", label: "CI failing", why: "CI failing: go" })
    expect(readySteps(draftFailing).find(step => step.label.startsWith("CI"))).toEqual({ label: "CI: failing", state: "bad" })
    expect(shippingStatus(loop({ layers: [layer(15, pull(["draft", "conflicts"]), { draft: true })] }))).toMatchObject({ tone: "fail", label: "Conflicts" })
  })

  it("names the failing check on a stack's draft layer", () => {
    const shown = stackLayers(loop({ layers: [layer(1, pull("ready")), layer(2, pull(["draft", "failing"]), { draft: true })] }))!
    expect(shown.layers[1]).toMatchObject({ tone: "fail", label: "CI failing: go" })
    expect(shown.verdict).toBe("The stack can't merge yet: #2 CI failing: go")
  })
})

describe("a brief that does not lead", () => {
  it("leaves the row to the decision that does", () => {
    const question = { ...brief(3), work: work("needs_decision", "needs_you", { decision: { id: "question:ex-1", kind: "question", verb: "Answer", target: "", reason: "The agent asks: which port?" } }) }
    expect(briefLeads(brief(3))).toBe(true)
    expect(briefLeads(question)).toBe(false)
    expect(shippingStatus(question)).toMatchObject({ label: "Waiting for you: question", why: "The agent asks: which port?" })
  })
})

describe("the steps left before ready", () => {
  it("tick what is done and mark what is under way", () => {
    expect(readySteps(fixing)).toEqual([{ label: "Pass 3", state: "done" }, { label: "Fixes", state: "now" }, { label: "Pass 4", state: "" }, { label: "CI", state: "done" }, { label: "Out of draft", state: "" }, { label: "Ready", state: "" }])
    expect(readySteps(ciRunning)).toEqual([{ label: "Review", state: "done" }, { label: "CI", state: "now" }, { label: "Out of draft", state: "" }, { label: "Merge state", state: "" }, { label: "Ready", state: "" }])
    expect(readySteps(ready).every(step => step.state === "done")).toBe(true)
    expect(readySteps(brief(3)).map(step => step.label)).toContain("You")
    expect(readySteps(stack).find(step => step.label.startsWith("CI"))).toEqual({ label: "CI: #49 failing", state: "bad" })
  })
})

describe("the passes", () => {
  it("are a box each, the one under way marked, up to the loop's limit", () => {
    expect(passBoxes(fixing)).toEqual([{ kind: "find", count: 5 }, { kind: "find", count: 3 }, { kind: "now", count: 2 }, { kind: "off" }, { kind: "off" }])
    expect(passBoxes(ciRunning)).toEqual([{ kind: "ok" }, { kind: "ok" }, { kind: "off" }, { kind: "off" }, { kind: "off" }])
  })

  it("explain a second approval and a step back to draft", () => {
    const history = loopHistory(ciRunning)
    expect(history.map(each => each.text)).toEqual([
      "Pass 1: approved",
      "Legato made it a draft for review",
      "New commits",
      "Pass 2: approved again",
    ])
    expect(history[2]).toMatchObject({ head: "5e20b3f", because: "The approval was for a71c0d2, so the change is reviewed again." })
    expect(history[3].because).toBe("Same review, new head: GitHub shows an approval for each.")
  })

  it("compare each pull request of a stack with its own head at the pass", () => {
    const heads = { 48: "aaaaaaa1", 49: "bbbbbbb1" }
    const clean = { ...pass(1, "clean", "bbbbbbb1"), heads }
    const read = { read_at: "2026-11-30T05:10:00Z" }
    const stackAt = (bottom: string) => loop({ passes: [clean], layers: [layer(48, pull("ready", { head: bottom, ...read })), layer(49, pull("ready", { head: "bbbbbbb1", ...read }))] })
    expect(loopHistory(stackAt("aaaaaaa1")).map(each => each.text)).toEqual(["Pass 1: approved"])
    expect(loopHistory(stackAt("ccccccc2")).map(each => each.text)).toEqual(["Pass 1: approved", "New commits since pass 1"])
    const again = loop({ passes: [clean, { ...pass(2, "clean", "bbbbbbb1"), heads: { 48: "ccccccc2", 49: "bbbbbbb1" } }], layers: [layer(48, pull("ready", { head: "ccccccc2" })), layer(49, pull("ready", { head: "bbbbbbb1" }))] })
    expect(loopHistory(again).map(each => each.text)).toEqual(["Pass 1: approved", "New commits", "Pass 2: approved again"])
  })

  it("say what each pass found", () => {
    expect(loopHistory(fixing).filter(each => each.text.startsWith("Pass")).map(each => each.text)).toEqual(["Pass 1: 5 findings, 3 blocking", "Pass 2: 3 findings, 2 blocking", "Pass 3: 2 findings, 2 blocking"])
  })
})

describe("a stack", () => {
  it("lists its layers in merge order with what each waits on, and whether it can merge", () => {
    const shown = stackLayers(stack)!
    expect(shown.layers.map(each => [each.number, each.tone, each.label])).toEqual([[48, "ready", "Ready to merge"], [49, "fail", "CI failing: go"], [50, "wait", "Checks running (E2E)"], [51, "ready", "Ready to merge"]])
    expect(shown.layers[0].note).toBe("Merges first")
    expect(shown.layers[3].note).toBe("Top of the stack")
    expect(shown.verdict).toBe("The stack can't merge yet: #49 CI failing: go · #50 Checks running (E2E)")
    expect(stackLayers(fixing)).toBeNull()
    expect(stackLayers(loop({ layers: [layer(1, pull("ready")), layer(2, pull("ready"))] }))!.verdict).toBe("The stack can merge, bottom first.")
  })
})
