// Browser-only fixture of Attention: the stream beside Mission Control, its
// sheet on a phone, and the list of every item, of one set of work
// (fixtures/attention-stream.json) behind a fake Legato. No live Legato API is
// used. ?view=all is the list; ?as=empty|known|late draws it so.
import { createRoot } from "react-dom/client"
import { MemoryRouter } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import stream from "../lib/__tests__/fixtures/attention-stream.json"
import { AgentSelectionProvider } from "../hooks/useAgentSelection"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { useServerProvider } from "../hooks/useServer"
import { NeedsYouRail } from "../components/attention/NeedsYouRail"
import { NeedsYouSheet } from "../components/attention/NeedsYouSheet"
import type { AttentionItem } from "../lib/attention"
import { createQueryClient } from "../lib/query"
import { setRailFolded, setRailPage } from "../lib/railState"
import type { WorkDecision, WorkView } from "../lib/workItems"
import { applyAppTheme } from "../lib/appTheme"
import { AttentionPage } from "../pages/AttentionPage"
import { MissionControlPage } from "../pages/MissionControlPage"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const params = new URLSearchParams(location.search)
const as = params.get("as")
const opened = performance.now()
Date.now = () => Date.parse("2026-11-30T05:21:48Z") + performance.now() - opened

const view = structuredClone(stream.mission) as unknown as WorkView
let items = structuredClone(stream.rail.items) as unknown as AttentionItem[]
const of = (id: string, over: Partial<WorkDecision>) => {
  items = items.map((item) => item.task_id === id ? { ...item, decision: { ...item.decision!, ...over } } : item)
  view.items = view.items.map((item) => item.task_id === id ? { ...item, decision: { ...item.decision!, ...over } } : item)
}
const options = (...labels: string[]) => [...labels.map((label, i) => ({ id: `option_${i + 1}`, label, kind: "execute" as const })), { id: "reply", label: "Reply", kind: "execute" as const, requires_text: true }, { id: "open", label: "Open agent", kind: "navigate" as const }]
items = items.map((item) => item.id === "att-oi-asks" ? { ...item, actions: options("The old one", "The new one"), updated_at: "2026-11-30 05:17:00" } : item)
const alert = (id: string, title: string, reason: string, label: string, at: string): AttentionItem => ({ ...items.at(-1)!, id, title, reason, updated_at: at, rank: 9, actions: [{ id: "open", label, kind: "navigate", intent: "primary" }] })
items = [...items.slice(0, -1), alert("att-vm1", "Worker legato-1 is unreachable", "2 work items run there. Their last known state is shown.", "Open worker", "2026-11-30 05:15:00"), { ...items.at(-1)!, rank: 10, updated_at: "2026-11-30 04:10:00" }]
const asks: AttentionItem = { ...items[0], id: "att-ap-1", producer: "approvals", signal_kind: "approval", source_key: "ap-1", title: "Push to legato/leg-734-usage", reason: "An agent asks", task_id: "LEG-734", task_key: "LEG-734", work_href: "/mission/LEG-734", decision: undefined, work: undefined, actions: [{ id: "allow:once", label: "Allow once", kind: "execute", intent: "primary" }, { id: "deny", label: "Deny", kind: "execute" }], rank: 0, updated_at: "2026-11-30 05:21:28" }
items = [asks, ...items].map((item, i) => ({ ...item, rank: i + 1 }))
if (as === "known") {
  of("LEG-731", { waiting: { id: 1, since: "", until: "", text: "Opened on GitHub. This row leaves when GitHub says #511 is merged." } })
  of("AG-11041", { last_known: true })
  of("ATD-6", { last_known: true })
}
if (as === "late") view.sources = view.sources.map((source) => ({ ...source, behind: true }))
if (as === "empty") {
  items = []
  view.items = view.items.filter((item) => item.lane !== "needs_you")
  view.needs_you = { min: 0, max: 0, certain: true, items: [], may_need_you: [] }
}
const fyi: AttentionItem = { ...items.at(-1)!, ...stream.rail.items.at(-1) as unknown as AttentionItem, id: "att-tour", producer: "reviews", signal_kind: "review_ready", tier: "fyi", rank: 99, title: "Guided review: Retry the sync", reason: "Ready for your review", urgency: "normal", navigation: { kind: "review", target: "rt-1" }, actions: [{ id: "open", label: "Open review", kind: "navigate" }] }
const approval = { id: "ap-1", source: "agent_permission", source_key: "k", task_id: "LEG-734", title: "Push to legato/leg-734-usage", summary: "git push", details: { request_id: "r", agent_kind: "claude-code", task_title: "Usage by step", tool: "Bash", command: "git push origin legato/leg-734-usage" }, options: [{ id: "once", label: "Allow once", kind: "allow" }, { id: "deny", label: "Deny", kind: "deny" }], blocking: true, status: "pending", revision: 1, created_at: "2026-11-30T05:21:28Z" }

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } })
window.fetch = async (input) => {
  const url = new URL(String(input), location.href)
  const acted = /^\/api\/work-items\/([^/]+)\/act$/.exec(url.pathname)?.[1]
  if (acted) return json({ decision: items.find((item) => item.task_id === acted)?.decision, item: view.items.find((item) => item.task_id === acted) })
  if (url.pathname === "/api/work-items") return json(view)
  if (url.pathname === "/api/attention") return json(url.searchParams.get("view") === "rail" ? { items, total: items.length, fyi: 1, hidden_groups: as === "empty" ? 0 : 1, hidden_names: [] } : { items: [...items, fyi] })
  if (url.pathname.startsWith("/api/approvals")) return json({ approvals: as === "empty" ? [] : [approval] })
  if (url.pathname === "/api/navigation-summary") return json({ attention: items.length, rail: items.length, approvals: as === "empty" ? 0 : 1, review: 0, plans: 0, workflow_attention: 0, agents: 0 })
  if (url.pathname === "/api/report/usage") return json({ totals: { requests: 0 }, rows: [] })
  return json({ status: "ok" })
}

function Page() {
  const phone = useMediaQuery("(max-width: 767px)")
  return <div className="flex h-dvh w-full overflow-hidden bg-lw-ground">
    <div className="hidden w-16 shrink-0 bg-lw-rail md:block" />
    <main className="flex min-h-0 min-w-0 flex-1 flex-col">{params.get("view") === "all" ? <AttentionPage /> : <MissionControlPage />}</main>
    <NeedsYouRail />
    {phone && params.has("sheet") && <NeedsYouSheet onClose={() => {}} />}
  </div>
}

export function AttentionPreview() {
  const server = useServerProvider()
  const all = params.get("view") === "all"
  return <server.Provider value={server}><QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[all ? "/attention?view=all" : "/mission"]}>
    <AgentSelectionProvider><Page /></AgentSelectionProvider>
  </MemoryRouter></QueryClientProvider></server.Provider>
}
applyAppTheme()
setRailPage("mission")
setRailFolded(params.has("folded"))
createRoot(document.getElementById("root")!).render(<AttentionPreview />)
