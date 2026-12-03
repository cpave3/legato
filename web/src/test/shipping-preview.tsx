// Browser-only fixture of Shipping (/shipping): Mission Control's items, each
// with a review loop (fixtures/shipping.json), behind a fake Legato. No live
// Legato API is used. ?as=behind|late|shared draws it so.
import { createRoot } from "react-dom/client"
import { MemoryRouter } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import page from "../lib/__tests__/fixtures/mission.json"
import behind from "../lib/__tests__/fixtures/mission-github-behind.json"
import rows from "../lib/__tests__/fixtures/shipping.json"
import { useServerProvider } from "../hooks/useServer"
import { createQueryClient } from "../lib/query"
import type { ShippingLoop } from "../lib/shipping"
import type { WorkView } from "../lib/workItems"
import { ShippingPage } from "../pages/ShippingPage"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const as = new URLSearchParams(location.search).get("as")
const opened = performance.now()
Date.now = () => Date.parse("2026-11-30T05:21:48Z") + performance.now() - opened

const view = structuredClone(as === "behind" ? behind : page) as unknown as WorkView
if (as === "late") view.sources = view.sources.map((source) => ({ ...source, behind: true }))
let loops = structuredClone(rows.loops) as unknown as ShippingLoop[]
loops = loops.map((loop) => ({ ...loop, work: loop.work && { ...loop.work, ...(as ? { behind: view.items.find((item) => item.task_id === loop.task?.id)?.behind ?? [], ...(as === "late" ? { behind: ["agents"] } : {}), decision: loop.work.decision && { ...loop.work.decision, last_known: (as === "behind" && loop.work.decision.kind !== "stuck_review") || as === "late" } } : {}) } }))
const over = (id: string, change: Partial<ShippingLoop>) => { loops = loops.map((loop) => loop.loop_id === id ? { ...loop, ...change } : loop) }
const author = (task: string, state: string) => ({ task, state })
over("rl-731", { caller: "ticket-to-merged-pr", author: author("LEG-731", "idle"), step: "watch", phase: "watching", actions: ["stop_watching", "end"], steward: { held: false, last_wake: "pushed", last_wake_at: "2026-11-30T05:01:00Z", reentries: 1, max_reentries: 3 } })
over("rl-629", { caller: "review-loop", step: "wait", actions: ["another_pass", "end"], reason: "the review reached its limit of 5 passes", author: author("PROP-629", "working"), summary: "Stuck: 5 passes" })
over("rl-5", { author: author("ST-5", "stopped"), findings: { total: 2, blocking: 2, nits: 0, open: 1 } })
over("rl-608", { author: author("PROP-629", "working") })
// The states of LEG-788's design: passes, briefs, a stack, the Reeve, CI and
// GitHub at work.
const at = (minute: number) => `2026-11-30T05:${String(minute).padStart(2, "0")}:00Z`
const pass = (n: number, verdict: string, head: string, findings = 0, blocking = 0) => ({ pass: n, state: "posted", verdict, head, findings, blocking, started_at: at(n * 4), ended_at: at(n * 4 + 2) })
const status = (state: string, label: string, over: Record<string, unknown> = {}) => ({ state, label, tone: "muted", reasons: [{ kind: state, text: label }], read_at: at(21), ...over }) as never
const ready = { state: "ready", label: "Ready to merge", tone: "live", checks: "passing", read_at: at(21) } as never
const layer = (number: number, title: string, s: never, over: Record<string, unknown> = {}) => ({ number, title, url: `https://github.com/cpave3/legato/pull/${number}`, state: "open", draft: false, status: s, ...over })
const base = loops.find((loop) => loop.loop_id === "rl-731")!
const work = (key: string, state: string, lane: string, over: Record<string, unknown> = {}) => ({ task_id: key, key, state, lane, behind: [], as_of: at(21), ...over }) as never
over("rl-731", { passes: [pass(1, "changes", "3c1f0aa", 3, 1), pass(2, "clean", "4e9a1c2")], pass: 2 })
over("rl-5", { passes: [pass(1, "changes", "91be2c0", 4, 2)] })
over("rl-608", { passes: [pass(1, "changes", "aa31f9e", 2, 1)], pass: 2 })
over("rl-629", { passes: [pass(1, "changes", "1", 4, 2), pass(2, "changes", "2", 3, 1), pass(3, "changes", "3", 2, 1), pass(4, "changes", "4", 2, 1), pass(5, "changes", "5", 1, 1)] })
over("rl-11041", { passes: [pass(1, "clean", "77ad01e")] })
if (!as) {
  const brief = (id: string, key: string, title: string, number: number, items: { kind: string; severity?: string; title: string }[], pending: number) => ({
    ...base, loop_id: id, task: { id: key, title }, layers: [layer(number, title, status("draft", "Draft"), { draft: true })], phase: "approved" as const, needs_you: true, ready: false, actions: [], steward: undefined,
    passes: [pass(1, "changes", "3f2a1c9", 2, 1), pass(2, "clean", "4e1b0aa")], pass: 2,
    work: work(key, "needs_decision", "needs_you", { decision: { id: `brief:${id}`, kind: "brief", verb: "Work through brief", target: `/review/brief/${id}`, reason: `The review waits for you to work through its brief: ${pending} ${pending === 1 ? "thing" : "things"}`, since: at(pending === 1 ? 15 : 0) } }),
    brief: { id: `rb-${id}`, link: `/review/brief/${id}`, pending, items },
  })
  loops.unshift(
    brief("rl-781", "LEG-781", "Agents view: group agents by stage", 563, [
      { kind: "decision", severity: "high", title: "Triage asked: keep the old grouping behind a toggle, or drop it?" },
      { kind: "unverified", severity: "medium", title: "TestAgentsGroupByStage no longer checks the idle group" },
      { kind: "deviation", severity: "medium", title: "The approved plan put the sort in the service; it is in the web client" }], 7),
    brief("rl-774", "LEG-774", "Usage strip: show the Codex weekly window", 565, [{ kind: "unverified", severity: "low", title: "packages did not run on this PR; the Even Hub app reads the usage API it changes" }], 1),
  )
  loops.push(
    { ...base, loop_id: "rl-778", task: { id: "LEG-778", title: "Plans page: filter by the gate that waits" }, phase: "changes_requested", pass: 3, max_passes: 5, ready: false, needs_you: false, steward: undefined, actions: [],
      findings: { total: 10, blocking: 7, nits: 3, open: 2 }, author: author("LEG-778", "working"), layers: [layer(555, "Filter plans by gate", status("draft", "Draft", { head: "c19e7a0" }), { draft: true, drafted_by_legato: at(5) })],
      passes: [pass(1, "changes", "3f2a1c9", 5, 3), pass(2, "changes", "8b0d4e1", 3, 2), pass(3, "changes", "c19e7a0", 2, 2)], work: work("LEG-778", "in_review", "moving", { pass: 3, reason: "Review pass 3: changes requested" }) },
    { ...base, loop_id: "rl-783", task: { id: "LEG-783", title: "Review queue: keyboard shortcuts" }, phase: "watching", pass: 2, ready: false, needs_you: false,
      layers: [layer(560, "Keyboard shortcuts", status("draft", "Draft", { reasons: [{ kind: "draft", text: "Draft" }, { kind: "running", text: "Checks running (go, web)" }], pending: ["go", "web"], head: "5e20b3f" }), { draft: true, drafted_by_legato: at(9) })],
      passes: [pass(1, "clean", "a71c0d2"), pass(2, "clean", "5e20b3f")], work: work("LEG-783", "landing", "moving", { reason: "#560: Draft · Checks running (go, web)" }) },
    { ...base, loop_id: "rl-768", task: { id: "LEG-768", title: "Designs: canvases of live frames" }, phase: "watching", pass: 3, ready: false, needs_you: false, author: author("LEG-768", "working"),
      layers: [layer(548, "store: designs, revisions and pins", ready), layer(549, "service: bundle checks and the file store", status("failing", "CI failing: go", { failing: ["go"] })),
        layer(550, "server: the content origin", status("running", "Checks running (ci/stack)")), layer(551, "web: the design canvas", ready)],
      passes: [pass(1, "changes", "6d0c2e1", 6, 4), pass(2, "changes", "9fe1a77", 2, 1), pass(3, "clean", "7d1e9b2")], work: work("LEG-768", "building", "moving", { reason: "#549: CI failing: go" }) },
    { ...base, loop_id: "rl-785", task: { id: "LEG-785", title: "Reeve: pause bar for voice" }, phase: "stuck", pass: 5, ready: false, needs_you: false, author: { task: "LEG-785", state: "reeve", reeve_since: at(18) },
      layers: [layer(562, "Pause bar", status("draft", "Draft"), { draft: true })], passes: [pass(1, "changes", "a", 4, 2), pass(2, "changes", "b", 2, 1), pass(3, "changes", "c", 1, 1), pass(4, "changes", "d", 1, 0), pass(5, "changes", "e03b8a6", 1, 0)],
      work: work("LEG-785", "in_review", "moving", { reason: "The agent waits on the Reeve" }) },
    { ...base, loop_id: "rl-784", task: { id: "LEG-784", title: "Board: collapse empty columns" }, phase: "watching", pass: 2, ready: false, needs_you: false,
      layers: [layer(564, "Collapse empty columns", status("unknown", "GitHub is working out if it merges", { head: "b5c0e71" }))], passes: [pass(1, "changes", "a9e0c11", 2, 1), pass(2, "clean", "b5c0e71")],
      work: work("LEG-784", "landing", "moving", { reason: "#564: GitHub is working out if it merges" }) },
  )
}
loops.push({ ...base, brief: undefined, passes: [pass(1, "changes", "0a1b2c3", 1, 1), pass(2, "clean", "4d5e6f7")], loop_id: "rl-old", task: { id: "LEG-700", title: "Trim the log" }, work: undefined, ready: false, needs_you: false, phase: "ended", open: false, outcome: "merged", summary: "Merged", closed_at: "2026-11-30T03:00:00Z",
  replaced: [{ loop_id: "rl-older", run_id: "wr-1", link: "/workflows/runs/wr-1", outcome: "approved", summary: "Approved", closed_at: "2026-11-30T01:00:00Z", prs: [533, 534] }] })
loops.push({ ...base, brief: undefined, passes: [pass(1, "clean", "8a9b0c1")], loop_id: "rl-mix", task: { id: "LEG-701", title: "Split the parser" }, work: undefined, ready: false, needs_you: false, phase: "ended", open: false, outcome: "closed", summary: "#7 merged · #8 closed, not merged", closed_at: "2026-11-30T02:00:00Z" })
if (as === "shared") {
  const lead = loops.find((loop) => loop.loop_id === "rl-731")!
  const stuck = loops.find((loop) => loop.loop_id === "rl-629")!
  loops = [lead, { ...stuck, task: lead.task, work: { ...lead.work!, also: [{ ...stuck.work!.decision!, on: { run_id: "wr-9", step: "wait", loop_id: "rl-629" } }] } }]
}
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } })
window.fetch = (input) => {
  const path = new URL(String(input), location.href).pathname
  if (path === "/api/work-items") return Promise.resolve(json(view))
  if (path.startsWith("/api/shipping")) return Promise.resolve(json({ loops, refreshed_at: "2026-11-30T05:21:40Z" }))
  if (path === "/api/report/usage") return Promise.resolve(json({ totals: { requests: 0 }, rows: [] }))
  return Promise.resolve(json({ status: "ok" }))
}

export function ShippingPreview() {
  const server = useServerProvider()
  return <server.Provider value={server}><QueryClientProvider client={createQueryClient()}><MemoryRouter>
    <div className="flex h-dvh w-full bg-lw-ground">
      <div className="hidden w-16 shrink-0 bg-lw-rail md:block" />
      <ShippingPage />
    </div>
  </MemoryRouter></QueryClientProvider></server.Provider>
}
createRoot(document.getElementById("root")!).render(<ShippingPreview />)
