import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { useState } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import { AgentsPage } from "../Agents"
import { createQueryClient } from "../../lib/query"
import { STAGE_FILTER_KEY } from "../../hooks/useStageFilter"
import { mockReactFlow } from "../../test/reactFlow"

// The agents page's list on a phone (LEG-770): the picker has no Stage
// filter, so it lists every agent whatever stage this browser remembers. The
// desktop sidebar keeps the filter.

mockReactFlow()
vi.mock("../../components/PreparingAgents", () => ({ PreparingAgents: () => null }))
vi.mock("../../components/InterruptedAgents", () => ({ InterruptedAgents: () => null }))

const { mockFetch, socket } = vi.hoisted(() => ({
  mockFetch: vi.fn(),
  socket: { send: vi.fn(), subscribe: () => () => {}, connected: true },
}))

vi.stubGlobal("fetch", mockFetch)
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => socket }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useApprovals", () => ({ useApprovals: () => ({ data: [], error: null, refresh: async () => {} }) }))
vi.mock("../../hooks/useAgentSelection", () => ({
  useAgentSelection: () => {
    const [selectedAgentId, setSelectedAgentId] = useState<string | null>("LEG-1")
    return { selectedAgentId, setSelectedAgentId }
  },
  useAgentReselected: () => {},
}))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: { ntfy_configured: false, voice_enabled: false } }) }))
vi.mock("../../hooks/useSwarmEvents", () => ({ useSwarmEvents: () => ({ fetchState: vi.fn(), states: {} }) }))
vi.mock("../../hooks/useTaskActivity", () => ({ useTaskActivity: () => ({ items: [] }) }))
vi.mock("../../hooks/useAgentUI", () => ({
  useAgentUIItems: () => ({ items: [], loading: false, error: null }),
  useAgentUIItem: () => ({ item: null, loading: false, error: null }),
}))
vi.mock("../../hooks/useAgentPlugins", () => ({ useAgentPlugins: () => ({ buttons: undefined, shown: undefined, close: () => {} }) }))
vi.mock("../../hooks/useAgentChanges", () => ({ useAgentChanges: () => ({ changes: null, loading: false, error: null, refresh: () => {} }) }))
vi.mock("../../hooks/useReviewBriefing", () => ({
  useReviewBriefing: () => ({ pages: [] }),
  useReviewBriefingPage: () => ({ page: null, loading: false, error: null }),
  useUnseenBriefingPages: () => 0,
}))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))
vi.mock("../../hooks/useTaskCard", () => ({ useTaskCard: () => null }))
vi.mock("../../components/TerminalPanel", () => ({ TerminalPanel: ({ agentId }: { agentId: string }) => <div>Terminal of {agentId}</div> }))
vi.mock("../../components/LiveTerminal", () => ({ LiveTerminal: ({ agentId }: { agentId: string }) => <div>Terminal of {agentId}</div> }))
vi.mock("../../components/PromptBar", () => ({ PromptBar: () => <textarea aria-label="Message" /> }))
vi.mock("../../components/StartSwarmModal", () => ({ StartSwarmModal: () => null }))
vi.mock("../../components/SpawnEphemeralModal", () => ({ SpawnEphemeralModal: () => null }))
vi.mock("../../components/SwarmEventLog", () => ({ SwarmEventLog: () => null }))
vi.mock("../../components/AgentArtifactPanel", () => ({ AgentArtifactPanel: () => null }))

const base = {
  id: 1, tmux_session: "", command: "codex", agent_kind: "codex", status: "running", activity: "", role: "",
  started_at: "2026-08-13T00:00:00Z", working_seconds: 1, waiting_seconds: 0, error_seconds: 0,
}
const agents = [
  { ...base, task_id: "LEG-1", task_title: "Fix the tint on the login page", stage: "implementing", glance: "working", activity: "working" },
  { ...base, task_id: "LEG-2", task_title: "Port the settings page", stage: "finished", stage_reason: "PR #9 merged", glance: "finished" },
]

function json(body: unknown) {
  return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } })
}

function setWidth(width: number) {
  Object.defineProperty(window, "innerWidth", { value: width, configurable: true })
}

function open() {
  return render(
    <QueryClientProvider client={createQueryClient()}>
      <MemoryRouter initialEntries={["/agents"]}><AgentsPage /></MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  mockFetch.mockReset()
  mockFetch.mockImplementation(async (input: RequestInfo | URL) => json(String(input).replace("?shells=1", "") === "/api/agents" ? agents : {}))
  localStorage.clear()
  // A stage this browser chose before: the phone must not hide agents by it.
  localStorage.setItem(STAGE_FILTER_KEY, "finished")
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe("the agent list on a phone", () => {
  beforeEach(() => setWidth(390))

  it("has no Stage filter and lists every agent, whatever stage was chosen before", async () => {
    open()
    fireEvent.click(await screen.findByRole("button", { name: /^Agent: Fix the tint/ }))
    const list = screen.getByRole("group", { name: "Running agents" })
    expect(within(list).queryByRole("button", { name: /^Filter by stage/ })).toBeNull()
    expect(within(list).getByRole("treeitem", { name: /Fix the tint/ })).toBeTruthy()
    expect(within(list).getByRole("treeitem", { name: /Port the settings page/ })).toBeTruthy()
  })
})

describe("the agent list on a desktop", () => {
  beforeEach(() => setWidth(1440))

  it("keeps the Stage filter", async () => {
    open()
    expect(await screen.findByRole("button", { name: "Filter by stage: Finished" })).toBeTruthy()
  })
})
