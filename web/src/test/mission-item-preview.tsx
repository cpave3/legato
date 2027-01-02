// Browser-only fixture of a work item's page (/mission/:taskId): what the
// engine serves of the design's items (fixtures/mission-items.json). No live
// Legato API is used. ?item=CE-8 shows another; ?as=done|unknown|away|late;
// ?agent=live|ended gives the card a main agent, for Go to agent (LEG-799).
import { createRoot } from "react-dom/client"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import items from "../lib/__tests__/fixtures/mission-items.json"
import { useServerProvider } from "../hooks/useServer"
import { createQueryClient } from "../lib/query"
import { MissionItemPage } from "../pages/MissionItemPage"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const params = new URLSearchParams(location.search)
const key = params.get("item") ?? "PROP-629"
const as = params.get("as")
// The fixtures' clock, from when the page opens.
const opened = performance.now()
Date.now = () => Date.parse("2026-11-30T05:21:48Z") + performance.now() - opened

const none = { prs: [], agents: [], attention: [], history: [], conditions: [], lifecycle: [], unblocks: { count: 0, items: [] }, facts: { card: { key, column: "Done" } }, stall: undefined, decision: undefined }
const change: Record<string, object> = {
  done: { ...none, state: "done", lane: "done", reason: "#511 merged", rule: "prs_ended", why: { rule: "prs_ended", text: "Every pull request of it merged or closed, and nothing else of it is live", facts: [] } },
  away: { stall: undefined, lifecycle: undefined, state: "building", lane: "moving", reason: "The agent is working", worker: { instance_id: "i-1", name: "vm-1", as_of: "2026-11-30T05:20:40Z" } },
  late: { sources: [{ name: "agents", read_at: "2026-11-30T05:00:00Z", behind: true }] },
}
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
window.fetch = async (input) => {
  const path = new URL(String(input), location.href).pathname
  if (path === `/api/work-items/${key}`) return as === "unknown" ? json({ error: "no such work item" }, 404) : json({ ...(items as Record<string, object>)[key], ...change[as ?? ""] })
  const agent = params.get("agent")
  if (path.replace("?shells=1", "") === "/api/agents") return json(agent ? [{ id: 1, task_id: key, task_title: "Fixture agent", status: agent === "ended" ? "dead" : "running", activity: "working", started_at: "2026-11-30T05:00:00Z" }] : [])
  if (path === "/api/report/usage") return json({ totals: { requests: params.has("cost") ? 9 : 0, tokens: 18_400_000, subscriptions: [{ id: "claude:work", name: "Claude · Work", requests: 9, tokens: 18_400_000, windows: [{ meter: "five_hour", label: "5-hour", percent: 42 }, { meter: "weekly", label: "weekly", percent: 6.4 }] }] }, rows: [] })
  return json({})
}

export function MissionItemPreview() {
  const server = useServerProvider()
  return <server.Provider value={server}><QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[`/mission/${key}`]}>
    <div className="flex h-dvh w-full bg-lw-ground">
      <div className="hidden w-16 shrink-0 bg-lw-rail md:block" />
      <main className="flex min-h-0 min-w-0 flex-1 flex-col"><Routes><Route path="/mission/:taskId" element={<MissionItemPage />} /></Routes></main>
    </div>
  </MemoryRouter></QueryClientProvider></server.Provider>
}
createRoot(document.getElementById("root")!).render(<MissionItemPreview />)
