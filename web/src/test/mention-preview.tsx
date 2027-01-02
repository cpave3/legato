// Browser-only fixture for the native composer's @ mention picker
// (LEG-1138): the real NativeAgentPanel, with fixture API data only.
// ?reeve draws the Reeve's conversation, which sees every active agent;
// otherwise the picker offers only the worktree's siblings.
import { createRoot } from "react-dom/client"
import { NativeAgentPanel } from "../components/NativeAgentPanel"
import { useServerProvider } from "../hooks/useServer"
import { useWebSocketProvider } from "../hooks/useWebSocket"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const params = new URLSearchParams(location.search)
const reeve = params.has("reeve")

const agent = (task_id: string, task_title: string, extra: Record<string, unknown> = {}) => ({
  id: 1, task_id, task_title, tmux_session: `legato-${task_id}`, command: "shell",
  agent_kind: "chimera", status: "running", activity: "working",
  started_at: "2027-01-01T00:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
  ...extra,
})

const agents = [
  agent("agent-1", "Current agent"),
  agent("agent-2", "Sibling in this worktree"),
  agent("agent-3", "Same repo, other checkout"),
  agent("agent-4", "No worktree agent", { agent_kind: "pi" }),
  agent("agent-5", "Ended agent", { status: "ended" }),
]

const places: Record<string, { repo?: string; worktree?: string }> = {
  "agent-1": { repo: "cpave3/legato", worktree: "/repo" },
  "agent-2": { repo: "cpave3/legato", worktree: "/repo" },
  "agent-3": { repo: "cpave3/legato", worktree: "/other-checkout" },
  "agent-5": { repo: "cpave3/legato", worktree: "/repo" },
}

window.fetch = async (input) => {
  if (!String(input).startsWith("/api/")) throw new Error(`Non-fixture request: ${input}`)
  if (String(input).includes("/snapshot")) {
    return new Response(JSON.stringify({ id: "scratch-mention", status: "idle", messages: [], toolCalls: [] }), { status: 200 })
  }
  if (String(input).endsWith("/chimera/commands") || String(input).endsWith("/chimera/skills")) {
    return new Response(JSON.stringify([]), { status: 200 })
  }
  if (String(input) === "/api/agents") {
    return new Response(JSON.stringify(reeve ? [agent("reeve-1", "The Reeve", { reeve: true }), ...agents] : agents), { status: 200 })
  }
  if (String(input) === "/api/agents/graph") {
    return new Response(JSON.stringify({ agents: { ...places, "reeve-1": places["agent-1"] }, links: [], peer_window_seconds: 1800 }), { status: 200 })
  }
  return new Response("[]", { status: 200 })
}

export function MentionPreview() {
  const server = useServerProvider()
  const ws = useWebSocketProvider(`ws://${location.host}/scratch-mention-ws`)
  return <server.Provider value={server}><ws.Provider value={{ ...ws, connected: true, send: () => true, subscribe: () => () => {} }}>
    <main className="flex h-dvh w-full flex-col bg-lw-ground font-lw text-lw-text">
      <NativeAgentPanel agentId={reeve ? "reeve-1" : "agent-1"} reeve={reeve} agentKind="chimera" title={reeve ? "The Reeve" : "Current agent"} />
    </main>
  </ws.Provider></server.Provider>
}

createRoot(document.getElementById("root")!).render(<MentionPreview />)
