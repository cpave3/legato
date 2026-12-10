// Browser-only fixture for agents grouped by task (LEG-767): the sidebar, or
// on a phone's width the picker opened, with an author and its reviewer, a
// refine run's author and goldfish (collapsed, in error), a swarm, and one
// agent alone, an Antigravity agent and a shell. No live Legato API is used.
// ?theme=<id> picks the app theme; ?logos=off hides the agent tool logos
// (LEG-1049).
import { useState } from "react"
import { createRoot } from "react-dom/client"
import { MemoryRouter } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import { AgentPickerBar } from "../components/AgentSelect"
import { AgentSidebar } from "../components/AgentSidebar"
import { AgentSlotsProvider, SlotTabs } from "../components/SlotTabs"
import { ToastProvider } from "../components/ToastProvider"
import { useServerProvider } from "../hooks/useServer"
import { APP_THEME_KEY, applyAppTheme } from "../lib/appTheme"
import { AGENT_TOOL_LOGOS_KEY } from "../lib/appearancePreferences"
import type { AgentInfo } from "../lib/agentWire"
import { createQueryClient } from "../lib/query"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const params = new URLSearchParams(location.search)
localStorage.setItem(APP_THEME_KEY, params.get("theme") ?? "legato")
localStorage.setItem(AGENT_TOOL_LOGOS_KEY, params.get("logos") === "off" ? "false" : "true")
localStorage.setItem("legato:agent-tasks:collapsed", JSON.stringify(["k3m9x2pd"]))
applyAppTheme()
window.fetch = async (input) => {
  if (!String(input).startsWith("/api/")) throw new Error(`Non-fixture request: ${input}`)
  return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })
}

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
const base = { id: 1, tmux_session: "", command: "claude", agent_kind: "claude-code", status: "running", working_seconds: 0, waiting_seconds: 0, error_seconds: 0 }
const work = { task_id: "LEG-742", key: "LEG-742", state: "review", lane: "moving", reason: "PR #512 in review, pass 2", behind: [] }
const agents = [
  { ...base, task_id: "LEG-742", card_task_id: "LEG-742", slot: "main", task_title: "Group agents by task in the agent selector", activity: "working", working_seconds: 2520, started_at: ago(60), stage: "implementing", stage_reason: "fixing review feedback", work },
  { ...base, task_id: "LEG-742_reviewer", card_task_id: "LEG-742", slot: "reviewer", task_title: "Group agents by task in the agent selector", agent_kind: "codex", activity: "waiting", waiting_seconds: 180, started_at: ago(30) },
  { ...base, task_id: "k3m9x2pd", card_task_id: "k3m9x2pd", slot: "author", task_title: "Refine the onboarding spec", activity: "working", working_seconds: 600, started_at: ago(40), stage: "planning" },
  { ...base, task_id: "k3m9x2pd_goldfish", card_task_id: "k3m9x2pd", slot: "goldfish", task_title: "Refine the onboarding spec", agent_kind: "chimera", activity: "error", error_seconds: 240, started_at: ago(20) },
  { ...base, task_id: "p7", parent_task_id: "p7", role: "conductor", task_title: "Port the settings page", activity: "working", working_seconds: 900, started_at: ago(50), stage: "implementing" },
  { ...base, task_id: "w1", parent_task_id: "p7", role: "scope-a", task_title: "Port the settings page", agent_kind: "chimera", command: "chimera", activity: "working", working_seconds: 300, started_at: ago(45), stage: "implementing" },
  { ...base, task_id: "LEG-750", task_title: "Fix the tint on the login page", activity: "", started_at: ago(90), stage: "reviewing", stage_reason: "PR #520 open" },
  { ...base, task_id: "LEG-1046", task_title: "Start Antigravity agents as an engram", command: "legato", agent_kind: "antigravity", activity: "working", working_seconds: 420, started_at: ago(15), stage: "implementing" },
  { ...base, task_id: "sh4", task_title: "Scratch shell", command: "zsh", agent_kind: "", activity: "", started_at: ago(5) },
] as AgentInfo[]

export function Preview() {
  const server = useServerProvider()
  const phone = window.innerWidth <= 768
  const [selected, setSelected] = useState("LEG-742_reviewer")
  return <server.Provider value={server}><QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={["/agents"]}><ToastProvider>
    <AgentSlotsProvider agents={agents} onSelect={setSelected}>
      <main className="flex h-dvh w-full flex-col overflow-hidden bg-lw-ground font-lw text-lw-text md:flex-row">
        {phone
          ? <><AgentPickerBar agents={agents} selectedId={selected} onSelect={setSelected} onEnsemble={() => {}} onSpawn={() => {}} /><SlotTabs taskId={selected} phone /></>
          : <AgentSidebar agents={agents} selectedId={selected} onSelect={setSelected} onSpawn={() => {}} onShowEnsemble={() => {}} />}
      </main>
    </AgentSlotsProvider>
  </ToastProvider></MemoryRouter></QueryClientProvider></server.Provider>
}

createRoot(document.getElementById("root")!).render(<Preview />)
