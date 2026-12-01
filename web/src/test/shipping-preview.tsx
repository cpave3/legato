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
loops.push({ ...loops[0], loop_id: "rl-old", task: { id: "LEG-700", title: "Trim the log" }, work: undefined, ready: false, needs_you: false, phase: "ended", open: false, outcome: "merged", closed_at: "2026-11-30T03:00:00Z" })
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
