// Browser-only fixture of Mission Control's actions (/mission and
// /mission/:taskId): the design's items (fixtures/mission.json) behind a fake
// Legato that presses as the server does. No live Legato API is used.
// ?item=LEG-731 opens an item's page; ?as=moved|unread|behind|late answers a
// press so; window.missionMerged() merges #511.
import { createRoot } from "react-dom/client"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import page from "../lib/__tests__/fixtures/mission.json"
import behind from "../lib/__tests__/fixtures/mission-github-behind.json"
import items from "../lib/__tests__/fixtures/mission-items.json"
import { useServerProvider } from "../hooks/useServer"
import { createQueryClient } from "../lib/query"
import { MissionControlPage } from "../pages/MissionControlPage"
import { MissionItemPage } from "../pages/MissionItemPage"
import type { WorkItem, WorkView } from "../lib/workItems"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const params = new URLSearchParams(location.search)
const as = params.get("as")
const opened = performance.now()
Date.now = () => Date.parse("2026-11-30T05:21:48Z") + performance.now() - opened

let view = structuredClone(as === "behind" ? behind : page) as unknown as WorkView
const client = createQueryClient()
const find = (id: string) => view.items.find((item) => item.task_id === id) as WorkItem
const change = (id: string, over: Partial<WorkItem>) => { view = { ...view, items: view.items.map((item) => item.task_id === id ? { ...item, ...over } : item) } }
const leave = (id: string, over: Partial<WorkItem>) => {
  change(id, { decision: undefined, as_of: new Date(Date.now()).toISOString(), ...over })
  view = { ...view, needs_you: { ...view.needs_you, items: view.needs_you.items.filter((each) => each !== id) } }
}
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
const stops = [{ act: "cancel_run", id: "a", label: "Cancel the run Ticket to merged pull request" }, { act: "cancel_run", id: "b", label: "Cancel the run Review loop" }, { act: "end_loop", id: "c", label: "End the review of #2144 to #2149, #2203 and #2204" }, { act: "stop_agent", id: "d", label: "Stop the agent (PROP-629)" }]
let parks = 0

function acted(id: string, body: { check?: boolean; choice?: string }) {
  const item = find(id)
  if (as === "unread") return json({ error: "GitHub could not be read: GitHub did not answer in time" }, 502)
  if (as === "moved") {
    leave(id, { state: "building", lane: "moving", reason: "#511 is open: Checks running (go)", rule: "open_thread", last_progress_at: new Date(Date.now()).toISOString() })
    return json({ error: "#511 changed: checks running (go)", item: find(id) }, 409)
  }
  const text = body.choice ? "Run another pass: sent. This row leaves when the review goes on." : `Opened on GitHub. This row leaves when GitHub says #${/(\d+)$/.exec(item.decision?.target ?? "")?.[1]} is merged.`
  if (!body.check && item.decision) change(id, { decision: { ...item.decision, waiting: { id: 1, since: "", until: "", text } } })
  return json({ decision: find(id).decision, item: find(id) })
}

const served: Record<string, unknown> = {
  "/api/report/usage": { totals: { requests: 0 }, rows: [] }, "/api/attention": { items: [] },
  "/api/approvals": { approvals: [{ id: "ap-1", source: "agent_question", source_key: "k", task_id: "PROP-629", title: "Which database should the import use?", details: { agent_kind: "claude-code", questions: [{ id: "q1", question: "Which database should the import use?", options: [{ label: "SQLite", description: "As the rest of Legato" }, { label: "Postgres" }] }] }, options: [], blocking: true, status: "pending", revision: 1, created_at: "2026-11-30T05:00:00Z" }] },
  "/api/workflow-runs/wr-629-loop": { run: { id: "wr-629-loop" }, steps: [], attempts: [], details: {} },
}
window.fetch = async (input, init) => {
  const path = new URL(String(input), location.href).pathname
  const of = /^\/api\/work-items\/([^/]+)(?:\/(act|park))?$/.exec(path)
  const body = init?.body ? JSON.parse(String(init.body)) as { check?: boolean; choice?: string; confirm?: string; reason: string } : undefined
  if (of?.[2] === "act" && body) { await new Promise((done) => setTimeout(done, 350)); return acted(of[1], body) }
  if (of?.[2] === "park" && body) return json({ key: of[1], stops, confirm: `w${parks++}`, parked: false })
  if (path === "/api/work-items") return json(view)
  if (of) return json({ ...(items as Record<string, object>)[of[1]], ...find(of[1]), as_of: view.as_of, sources: view.sources })
  return json(served[path] ?? { status: "ok" })
}
if (params.has("question")) change("PROP-629", { decision: { ...find("PROP-629").decision!, id: "question:ap-1", kind: "question", verb: "Answer", reason: "The agent asks: Which database should the import use?", choices: undefined, on: { id: "ap-1" } } })
Object.assign(window, { missionMerged: async () => { leave("LEG-731", { state: "done", lane: "done", reason: "#511 merged", last_progress_at: new Date(Date.now()).toISOString() }); await client.invalidateQueries() } })

export function MissionActsPreview() {
  const server = useServerProvider()
  const item = params.get("item")
  return <server.Provider value={server}><QueryClientProvider client={client}><MemoryRouter initialEntries={[item ? `/mission/${item}` : "/mission"]}>
    <div className="flex h-dvh w-full bg-lw-ground">
      <div className="hidden w-16 shrink-0 bg-lw-rail md:block" />
      <main className="flex min-h-0 min-w-0 flex-1 flex-col"><Routes><Route path="/mission" element={<MissionControlPage />} /><Route path="/mission/:taskId" element={<MissionItemPage />} /></Routes></main>
    </div>
  </MemoryRouter></QueryClientProvider></server.Provider>
}
createRoot(document.getElementById("root")!).render(<MissionActsPreview />)
