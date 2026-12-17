import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter } from "react-router-dom"
import type { Ref } from "react"
import type { AgentInfo, PromptState, WSMessage } from "../../lib/agentWire"
import { AgentsPage } from "../Agents"
// What an agent's actions send, and what the page does with what the server
// says back: the page's own parts are real, the panels it fills are not.
vi.mock("../../components/PreparingAgents", () => ({ PreparingAgents: () => null }))
vi.mock("../../components/InterruptedAgents", () => ({ InterruptedAgents: () => null }))
vi.mock("../../components/UsageStrip", () => ({ UsageStrip: () => null }))

const { mockFetch, mockSend, addToast, listeners, settings, voice, fetchState, selection } = vi.hoisted(() => ({
  selection: { initial: null as string | null },
  mockFetch: vi.fn(),
  mockSend: vi.fn(),
  addToast: vi.fn(),
  listeners: new Set<(msg: unknown) => void>(),
  settings: { data: {} as Record<string, unknown> },
  voice: { recording: false, start: vi.fn(), send: vi.fn(), cancel: vi.fn() },
  fetchState: vi.fn(),
}))

vi.stubGlobal("fetch", mockFetch)
const socket = {
  send: mockSend,
  subscribe: (listener: (msg: unknown) => void) => { listeners.add(listener); return () => { listeners.delete(listener) } },
  connected: true,
  connectionGeneration: 1,
}
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => socket }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useAgentSelection", async () => {
  const { useState } = await import("react")
  return {
    useAgentSelection: () => {
      const [selectedAgentId, setSelectedAgentId] = useState(selection.initial)
      return { selectedAgentId, setSelectedAgentId }
    },
    useAgentReselected: () => {},
  }
})
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => settings }))
vi.mock("../../hooks/useSwarmEvents", () => ({ useSwarmEvents: () => ({ states: {}, fetchState }) }))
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
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast }) }))
vi.mock("../../components/TerminalPanel", () => ({ TerminalPanel: ({ agentId }: { agentId: string }) => <div>Mirror of {agentId}</div> }))
vi.mock("../../components/LiveTerminal", () => ({ LiveTerminal: ({ agentId }: { agentId: string }) => <div>Terminal of {agentId}</div> }))
vi.mock("../../components/NativeAgentPanel", () => ({ NativeAgentPanel: ({ agentId, resyncRef, onDowngradeChimera }: { agentId: string; resyncRef?: { current: (() => void) | null }; onDowngradeChimera?: () => Promise<void> }) => {
  if (resyncRef) resyncRef.current = () => addToast("resynced", "info")
  return <div>Native panel of {agentId}<button onClick={() => { void onDowngradeChimera?.() }}>Panel downgrade</button></div>
} }))
vi.mock("../../components/PromptBar", async () => {
  const { useImperativeHandle } = await import("react")
  return {
    PromptBar: ({ ref, promptState, onDismissPrompt, onDetectPrompt, onTogglePromptDetection }: {
      ref?: Ref<unknown>; promptState: PromptState | null; onDismissPrompt: () => void; onDetectPrompt: () => void; onTogglePromptDetection: () => void
    }) => {
      useImperativeHandle(ref, () => ({
        focus: () => {},
        voiceIsRecording: () => voice.recording,
        voiceStart: voice.start,
        voiceSend: voice.send,
        voiceCancel: voice.cancel,
      }))
      return (
        <div>
          <output aria-label="Prompt">{promptState?.type ?? "none"}</output>
          <button onClick={onDismissPrompt}>Dismiss prompt</button>
          <button onClick={onDetectPrompt}>Detect prompt</button>
          <button onClick={onTogglePromptDetection}>Toggle detection</button>
          <input aria-label="Message" />
        </div>
      )
    },
  }
})
vi.mock("../../hooks/useTaskCard", () => ({ useTaskCard: () => null }))
vi.mock("../../hooks/useRelatedAgents", () => ({ useRelatedAgents: () => [] }))
vi.mock("../../components/StartSwarmModal", () => ({
  StartSwarmModal: ({ open, preSelectedParentId, onStarted }: { open: boolean; preSelectedParentId?: string; onStarted?: () => void }) =>
    open ? <div role="dialog" aria-label="Start swarm">For {preSelectedParentId ?? "nothing"}<button onClick={onStarted}>Started</button></div> : null,
}))
vi.mock("../../components/SpawnEphemeralModal", () => ({ SpawnEphemeralModal: () => null }))
vi.mock("../../components/SwarmEventLog", () => ({ SwarmEventLog: ({ parentId }: { parentId: string }) => <div>Events of {parentId}</div> }))
vi.mock("../../components/SwarmCommandCenter", () => ({
  SwarmCommandCenter: ({ parentId, agents, focusedId, onFocus, onOpenSingle, renderParticipant }: {
    parentId: string; agents: AgentInfo[]; focusedId: string; onFocus: (id: string) => void; onOpenSingle: (id: string) => void; renderParticipant: (agent: AgentInfo) => React.ReactNode
  }) => (
    <section aria-label={`Swarm of ${parentId}`}>
      <output aria-label="Focused">{focusedId}</output>
      {agents.map((agent) => (
        <div key={agent.task_id}>
          <button onClick={() => onFocus(agent.task_id)}>Focus {agent.task_id}</button>
          <button onClick={() => onOpenSingle(agent.task_id)}>Only {agent.task_id}</button>
          {renderParticipant(agent)}
        </div>
      ))}
    </section>
  ),
}))

function agent(taskId: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id: taskId, task_title: `${taskId} title`, tmux_session: `legato-${taskId}`, command: "chimera", agent_kind: "chimera",
    status: "running", activity: "idle", started_at: "2026-08-13T00:00:00Z", working_seconds: 1, waiting_seconds: 0, error_seconds: 0, ...fields,
  }
}

let agents: AgentInfo[]
let answers: Record<string, () => Response>

beforeEach(() => {
  mockFetch.mockReset()
  mockSend.mockReset()
  addToast.mockReset()
  fetchState.mockReset()
  for (const spy of [voice.start, voice.send, voice.cancel]) spy.mockReset()
  voice.recording = false
  listeners.clear()
  settings.data = {}
  localStorage.clear()
  Object.defineProperty(window, "innerWidth", { value: 1024, configurable: true })
  agents = [agent("TASK-1"), agent("TASK-2")]
  answers = {}
  mockFetch.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input)
    const answer = answers[path]
    if (answer) return answer()
    if (path.replace("?shells=1", "") === "/api/agents") return new Response(JSON.stringify(agents))
    return new Response(JSON.stringify(init?.method ? {} : []))
  })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function open(selected?: string) {
  selection.initial = selected ?? null
  return render(<MemoryRouter><AgentsPage /></MemoryRouter>)
}

async function openSelected(selected: string) {
  open(selected)
  await screen.findByText(new RegExp(`(Terminal|Native panel) of ${selected}`))
}

async function chooseFor(taskId: string, item: string) {
  fireEvent.contextMenu(await screen.findByRole("button", { name: new RegExp(taskId) }))
  fireEvent.click(screen.getByRole("menuitem", { name: item }))
}

function chooseInHeader(item: string) {
  fireEvent.click(screen.getByRole("button", { name: "More actions" }))
  fireEvent.click(screen.getByRole("menuitem", { name: item }))
}

function requests(path: string) {
  return mockFetch.mock.calls.filter(([input]) => String(input).replace("?shells=1", "") === path).map(([, init]) => init as RequestInit | undefined)
}

function say(message: Partial<WSMessage>) {
  act(() => { for (const listener of [...listeners]) listener(message) })
}

const refused = (reason: string) => () => new Response(JSON.stringify({ error: reason }), { status: 409 })

describe("Reloading an agent", () => {
  it("reloads an idle agent at once, then reads the agents again", async () => {
    open()
    await chooseFor("TASK-2", "Reload agent")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-2", "success"))
    expect(requests("/api/agents/TASK-2/restart")).toEqual([expect.objectContaining({ method: "POST" })])
    expect(requests("/api/agents/TASK-2/restart")[0]?.body).toBeUndefined()
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it.each(["working", "background"])("asks before stopping an agent that is %s", async (activity) => {
    agents = [agent("TASK-1"), agent("TASK-2", { activity })]
    open()
    await chooseFor("TASK-2", "Reload agent")
    expect(await screen.findByText("This agent is at work. Reload it anyway? The current turn is stopped.")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(requests("/api/agents/TASK-2/restart")).toEqual([])

    await chooseFor("TASK-2", "Reload agent")
    fireEvent.click(await screen.findByRole("button", { name: "Reload anyway" }))
    await waitFor(() => expect(requests("/api/agents/TASK-2/restart").length).toBe(1))
  })

  it("resumes a Claude Code agent on another Claude account, never offering the one it is on", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { agent_kind: "claude-code", command: "claude", account: "work", account_label: "Work" })]
    answers["/api/adapters"] = () => new Response(JSON.stringify({ adapters: ["claude-code"], default: "claude-code", accounts: [{ name: "work", label: "Work", provider: "claude" }, { name: "spare", label: "Spare", provider: "claude" }] }))
    answers["/api/agents/TASK-2/restart"] = () => new Response(JSON.stringify({ restarted: true, account: "spare", account_label: "Spare" }))
    open()
    // A Chimera agent has no Claude account to move.
    fireEvent.contextMenu(await screen.findByRole("button", { name: /TASK-1/ }))
    expect(screen.queryByRole("menuitem", { name: "Resume on account…" })).toBeNull()
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" })

    await waitFor(async () => {
      fireEvent.contextMenu(await screen.findByRole("button", { name: /TASK-2/ }))
      expect(screen.getByRole("menuitem", { name: "Resume on account…" })).toBeTruthy()
    })
    fireEvent.click(screen.getByRole("menuitem", { name: "Resume on account…" }))
    const dialog = await screen.findByRole("dialog", { name: "Resume on another account" })
    expect(screen.queryByRole("radio", { name: "Work" })).toBeNull()
    fireEvent.click(screen.getByRole("radio", { name: "Default" }))
    fireEvent.click(screen.getByRole("radio", { name: "Spare" }))
    fireEvent.click(screen.getByRole("button", { name: "Resume on Spare" }))

    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Resumed TASK-2 on Spare", "success"))
    expect(requests("/api/agents/TASK-2/restart")[0]?.body).toBe(JSON.stringify({ account: "spare" }))
    expect(dialog.isConnected).toBe(false)
  })

  it("says why an agent was not reloaded, and reads the agents again", async () => {
    answers["/api/agents/TASK-2/restart"] = refused("no saved conversation")
    open()
    await chooseFor("TASK-2", "Reload agent")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("no saved conversation", "error"))
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it("reloads the selected agent from its header", async () => {
    await openSelected("TASK-1")
    chooseInHeader("Reload agent")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-1", "success"))
  })

  it("offers no reload of a swarm's worker", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { role: "worker" })]
    open()
    fireEvent.contextMenu(await screen.findByRole("button", { name: /TASK-2/ }))
    expect(screen.queryByRole("menuitem", { name: "Reload agent" })).toBeNull()
  })
})

describe("Switching the sandbox", () => {
  it("reloads an agent out of the sandbox", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { sandboxed: true })]
    answers["/api/agents/TASK-2/restart"] = () => new Response(JSON.stringify({ sandboxed: false }))
    open()
    await chooseFor("TASK-2", "Reload without sandbox")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-2 without the sandbox", "success"))
    expect(JSON.parse(String(requests("/api/agents/TASK-2/restart")[0]?.body))).toEqual({ switch_sandbox: true })
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it("asks first when the selected agent is at work, and reloads it into the sandbox", async () => {
    agents = [agent("TASK-1", { unsandboxed: true, activity: "working" })]
    answers["/api/agents/TASK-1/restart"] = () => new Response(JSON.stringify({ sandboxed: true }))
    await openSelected("TASK-1")
    chooseInHeader("Reload in sandbox")
    expect(await screen.findByRole("dialog", { name: "Reload in sandbox" })).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(requests("/api/agents/TASK-1/restart")).toEqual([])
    chooseInHeader("Reload in sandbox")
    fireEvent.click(await screen.findByRole("button", { name: "Reload anyway" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-1 in the sandbox", "success"))
  })

  it("says why it did not", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { sandboxed: true })]
    answers["/api/agents/TASK-2/restart"] = refused("the sandbox is off")
    open()
    await chooseFor("TASK-2", "Reload without sandbox")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("the sandbox is off", "error"))
  })
})

describe("Switching the host network", () => {
  beforeEach(() => { settings.data = { sandbox_enabled: true, sandbox_docker_enabled: true } })

  it("always asks, saying what the containers may reach, before giving it", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { sandboxed: true })]
    open()
    await chooseFor("TASK-2", "Reload with host network")
    expect(await screen.findByText(/Its containers may then use the host's network/)).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(requests("/api/agents/TASK-2/restart")).toEqual([])
    await chooseFor("TASK-2", "Reload with host network")
    fireEvent.click(await screen.findByRole("button", { name: "Reload" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-2 with the host network for its containers", "success"))
    expect(JSON.parse(String(requests("/api/agents/TASK-2/restart")[0]?.body))).toEqual({ docker_host_network: true })
  })

  it("takes it away from the selected agent, and says why when it cannot", async () => {
    agents = [agent("TASK-1", { sandboxed: true, docker_host_network: true })]
    await openSelected("TASK-1")
    chooseInHeader("Reload without host network")
    fireEvent.click(await screen.findByRole("button", { name: "Reload" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Reloaded TASK-1 without the host network for its containers", "success"))
    answers["/api/agents/TASK-1/restart"] = refused("Docker is off")
    chooseInHeader("Reload without host network")
    fireEvent.click(await screen.findByRole("button", { name: "Reload" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Docker is off", "error"))
  })
})

describe("Native panels", () => {
  it("upgrades an agent from its context menu, and says why it could not", async () => {
    answers["/api/agents/TASK-2/chimera/discover"] = () => new Response("no Chimera found", { status: 404 })
    open()
    await chooseFor("TASK-2", "Upgrade to native Chimera")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("no Chimera found", "error"))
    expect(requests("/api/agents").length).toBe(1)
    delete answers["/api/agents/TASK-2/chimera/discover"]
    await chooseFor("TASK-2", "Upgrade to native Chimera")
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it("downgrades an agent from its context menu, and says why it could not", async () => {
    agents = [agent("TASK-1"), agent("TASK-2", { has_chimera_endpoint: true })]
    answers["/api/agents/TASK-2/chimera/downgrade"] = () => new Response("", { status: 500 })
    open()
    await chooseFor("TASK-2", "Downgrade to tmux")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Could not downgrade the agent to tmux", "error"))
    delete answers["/api/agents/TASK-2/chimera/downgrade"]
    await chooseFor("TASK-2", "Downgrade to tmux")
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it("refreshes the selected native agent from its snapshot, and offers that of no other", async () => {
    agents = [agent("TASK-1", { has_chimera_endpoint: true }), agent("TASK-2", { has_chimera_endpoint: true })]
    await openSelected("TASK-1")
    await chooseFor("TASK-1", "Refresh from snapshot")
    expect(addToast).toHaveBeenCalledWith("resynced", "info")
    fireEvent.contextMenu(screen.getByRole("button", { name: /TASK-2/ }))
    expect(screen.queryByRole("menuitem", { name: "Refresh from snapshot" })).toBeNull()
    expect(screen.queryByRole("menuitem", { name: "Disconnect" })).toBeNull()
  })

  it("offers Claude Code its native panel, and a shell none", async () => {
    agents = [agent("TASK-1", { agent_kind: "claude-code" }), agent("TASK-2", { agent_kind: "shell" })]
    open()
    fireEvent.contextMenu(await screen.findByRole("button", { name: /TASK-1/ }))
    expect(screen.getByRole("menuitem", { name: "Upgrade to native panel" })).toBeTruthy()
    fireEvent.contextMenu(screen.getByRole("button", { name: /TASK-2/ }))
    expect(screen.queryByRole("menuitem", { name: /Upgrade/ })).toBeNull()
  })
})

describe("Context menu entries", () => {
  it("lists an unselected agent's actions in order", async () => {
    settings.data = { ntfy_configured: true, sandbox_enabled: true, sandbox_docker_enabled: true }
    agents = [agent("TASK-1"), agent("TASK-2", { sandboxed: true, notify_enabled: true })]
    await openSelected("TASK-1")
    fireEvent.contextMenu(screen.getByRole("button", { name: /TASK-2/ }))
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Rename", "Move to group…", "Agent info", "Disable notify", "Upgrade to native Chimera", "Reload agent",
      "Reload without sandbox", "Reload with host network", "Kill agent",
    ])
  })

  it("lists the selected native agent's actions in order", async () => {
    agents = [agent("TASK-1", { has_chimera_endpoint: true })]
    await openSelected("TASK-1")
    fireEvent.contextMenu(screen.getByRole("button", { name: /TASK-1 title/ }))
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Rename", "Move to group…", "Agent info", "Refresh from snapshot", "Downgrade to tmux", "Reload agent", "Disconnect", "Kill agent",
    ])
  })
})

describe("Notifications", () => {
  beforeEach(() => { settings.data = { ntfy_configured: true } })

  it("turns an agent's notifications on", async () => {
    open()
    await chooseFor("TASK-2", "Enable notify")
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
    expect(JSON.parse(String(requests("/api/agents/TASK-2/notify")[0]?.body))).toEqual({ enabled: true })
  })

  it("turns the selected agent's off from its header, and says why when it is refused", async () => {
    agents = [agent("TASK-1", { notify_enabled: true })]
    answers["/api/agents/TASK-1/notify"] = () => new Response("ntfy is not configured", { status: 500 })
    await openSelected("TASK-1")
    chooseInHeader("Disable notify")
    await waitFor(() => expect(requests("/api/agents/TASK-1/notify").length).toBe(1))
    expect(JSON.parse(String(requests("/api/agents/TASK-1/notify")[0]?.body))).toEqual({ enabled: false })
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("ntfy is not configured", "error"))
  })
})

describe("The selected agent", () => {
  it("is disconnected without being killed", async () => {
    await openSelected("TASK-1")
    chooseInHeader("Disconnect")
    expect(await screen.findByText("Select an agent to view output")).toBeTruthy()
    expect(requests("/api/agents/kill")).toEqual([])
  })

  it("is renamed from its header, with its own title in the box", async () => {
    await openSelected("TASK-1")
    chooseInHeader("Rename")
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("TASK-1 title")
  })

  it("is asked to refresh its pane and to detect its prompt", async () => {
    await openSelected("TASK-1")
    chooseInHeader("Re-detect prompt")
    expect(mockSend).toHaveBeenCalledWith({ type: "detect_prompt", agent_id: "TASK-1" })
    chooseInHeader("Refresh terminal")
    expect(mockSend).toHaveBeenCalledWith({ type: "refresh_pane", agent_id: "TASK-1" })
  })

  it("is left when it dies", async () => {
    await openSelected("TASK-1")
    say({ type: "agent_list", agents: [agent("TASK-1", { status: "dead" }), agent("TASK-2")] })
    expect(await screen.findByText("Select an agent to view output")).toBeTruthy()
  })

  it("says the kill could not be sent", async () => {
    answers["/api/agents/kill"] = () => { throw new Error("offline") }
    await openSelected("TASK-1")
    chooseInHeader("Kill agent")
    fireEvent.click(screen.getByRole("button", { name: "Kill agent" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Could not kill the agent: offline", "error"))
  })
})

describe("What the server says", () => {
  it.each([
    [{ type: "agents_changed" }], [{ type: "agent_stage_changed" }], [{ type: "swarm_changed", parent_task_id: "P" }],
  ] as [Partial<WSMessage>][])("reads the agents again on %j", async (message) => {
    open()
    await screen.findByRole("button", { name: /TASK-1/ })
    say(message)
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
  })

  it("reads the agents once for a burst of the engine's writes", async () => {
    open()
    await screen.findByRole("button", { name: /TASK-1/ })
    const burst = { type: "work_items_changed" } as Partial<WSMessage>
    for (let i = 0; i < 5; i++) say(burst)
    await waitFor(() => expect(requests("/api/agents").length).toBe(2))
    await new Promise((resolve) => setTimeout(resolve, 200))
    expect(requests("/api/agents").length).toBe(2)
  })

  it("streams the selected agent's terminal, and stops when another is picked", async () => {
    await openSelected("TASK-1")
    await waitFor(() => expect(mockSend).toHaveBeenCalledWith({ type: "subscribe_agent", agent_id: "TASK-1" }))
    fireEvent.click(screen.getByRole("button", { name: /TASK-2/ }))
    await waitFor(() => expect(mockSend).toHaveBeenCalledWith({ type: "subscribe_agent", agent_id: "TASK-2" }))
    expect(mockSend).toHaveBeenCalledWith({ type: "unsubscribe_agent", agent_id: "TASK-1" })
  })
})

describe("Prompts on a phone", () => {
  beforeEach(() => { Object.defineProperty(window, "innerWidth", { value: 400, configurable: true }) })

  const prompt = (type: string) => ({ type: "prompt_state" as const, agent_id: "TASK-1", prompt: { type, context: "", actions: [] } as unknown as PromptState })
  const shown = () => screen.getByLabelText("Prompt").textContent

  it("shows the selected agent's prompt only, and not again once dismissed until it is asked for", async () => {
    await openSelected("TASK-1")
    say({ ...prompt("menu"), agent_id: "TASK-2" })
    expect(shown()).toBe("none")
    say(prompt("menu"))
    expect(shown()).toBe("menu")
    fireEvent.click(screen.getByText("Dismiss prompt"))
    expect(shown()).toBe("none")
    say(prompt("menu"))
    expect(shown()).toBe("none")
    say(prompt("plan"))
    expect(shown()).toBe("plan")
    fireEvent.click(screen.getByText("Dismiss prompt"))
    fireEvent.click(screen.getByText("Detect prompt"))
    say(prompt("plan"))
    expect(shown()).toBe("plan")
  })

  it("drops the prompt when detection is turned off, and shows none until it is on again", async () => {
    await openSelected("TASK-1")
    say(prompt("menu"))
    fireEvent.click(screen.getByText("Toggle detection"))
    expect(shown()).toBe("none")
    say(prompt("plan"))
    expect(shown()).toBe("none")
    fireEvent.click(screen.getByText("Toggle detection"))
    expect(shown()).toBe("plan")
  })

  it("starts with detection off when the browser says so", async () => {
    localStorage.setItem("legato:prompt-detection", "false")
    await openSelected("TASK-1")
    say(prompt("menu"))
    expect(shown()).toBe("none")
    fireEvent.click(screen.getByText("Toggle detection"))
    expect(shown()).toBe("menu")
  })
})

describe("Keys", () => {
  it("dictates with v and stops with Escape, unless the person is typing or voice is off", async () => {
    Object.defineProperty(window, "innerWidth", { value: 400, configurable: true })
    settings.data = { voice_enabled: true }
    await openSelected("TASK-1")
    fireEvent.keyDown(screen.getByLabelText("Message"), { key: "v" })
    expect(voice.start).not.toHaveBeenCalled()
    fireEvent.keyDown(window, { key: "Escape" })
    expect(voice.cancel).not.toHaveBeenCalled()
    fireEvent.keyDown(document.body, { key: "V" })
    expect(voice.start).toHaveBeenCalledOnce()
    voice.recording = true
    fireEvent.keyDown(document.body, { key: "Escape" })
    expect(voice.cancel).toHaveBeenCalledOnce()
    fireEvent.keyDown(document.body, { key: "v" })
    expect(voice.send).toHaveBeenCalledOnce()
  })

  it("leaves v alone when voice is off", async () => {
    Object.defineProperty(window, "innerWidth", { value: 400, configurable: true })
    await openSelected("TASK-1")
    fireEvent.keyDown(document.body, { key: "v" })
    expect(voice.start).not.toHaveBeenCalled()
  })

  it.each([["Control", { ctrlKey: true }], ["Alt", { altKey: true }], ["Meta", { metaKey: true }]])("switches agents with %s and a number, the modifier the browser chose", async (modifier, flags) => {
    localStorage.setItem("legato:switch-modifier", modifier)
    await openSelected("TASK-1")
    fireEvent.keyDown(window, { key: "2", ...flags })
    expect(await screen.findByText("Terminal of TASK-2")).toBeTruthy()
    expect(document.querySelector(".terminal-glitch-overlay")).toBeTruthy()
    fireEvent.keyUp(window, { key: modifier })
  })

  it("leaves a number for which there is no agent, and one without the modifier", async () => {
    localStorage.setItem("legato:switch-modifier", "Control")
    await openSelected("TASK-1")
    fireEvent.keyDown(window, { key: "9", ctrlKey: true })
    fireEvent.keyDown(window, { key: "2" })
    expect(screen.getByText("Terminal of TASK-1")).toBeTruthy()
  })

  it("switches without the glitch when it is off", async () => {
    localStorage.setItem("legato:switch-modifier", "Control")
    localStorage.setItem("legato:glitch-effect", "false")
    await openSelected("TASK-1")
    fireEvent.keyDown(window, { key: "2", ctrlKey: true })
    expect(await screen.findByText("Terminal of TASK-2")).toBeTruthy()
    expect(document.querySelector(".terminal-glitch-overlay")).toBeNull()
  })
})

describe("A swarm", () => {
  beforeEach(() => {
    settings.data = { swarm_enabled: true }
    agents = [
      agent("LEAD", { role: "conductor", parent_task_id: "PARENT" }),
      agent("WORK", { role: "worker", parent_task_id: "PARENT", has_chimera_endpoint: true }),
    ]
  })

  it("shows the whole swarm, its terminals streamed and its state read", async () => {
    open("WORK")
    expect(await screen.findByRole("region", { name: "Swarm of PARENT" })).toBeTruthy()
    expect(screen.getByText("Mirror of LEAD")).toBeTruthy()
    expect(screen.getByText(/Native panel of WORK/)).toBeTruthy()
    expect(screen.getByText("Events of PARENT")).toBeTruthy()
    expect(fetchState).toHaveBeenCalledWith("PARENT")
    // The native worker has no terminal to stream; the conductor's is.
    await waitFor(() => expect(mockSend).toHaveBeenCalledWith({ type: "subscribe_agent", agent_id: "LEAD" }))
    expect(mockSend.mock.calls.map(([message]) => message).filter((message) => message.agent_id === "WORK").at(-1)?.type).not.toBe("subscribe_agent")
    fireEvent.click(screen.getByText("Focus LEAD"))
    await waitFor(() => expect(screen.getByLabelText("Focused").textContent).toBe("LEAD"))
  })

  it("shows one agent of it alone, until an agent is picked again", async () => {
    open("LEAD")
    fireEvent.click(await screen.findByText("Only WORK"))
    expect(await screen.findByText(/Native panel of WORK/)).toBeTruthy()
    expect(screen.queryByRole("region", { name: "Swarm of PARENT" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: /LEAD title/ }))
    expect(await screen.findByRole("region", { name: "Swarm of PARENT" })).toBeTruthy()
  })

  it("goes to the conductor when the worker in view dies", async () => {
    open("WORK")
    await screen.findByRole("region", { name: "Swarm of PARENT" })
    say({ type: "agent_list", agents: [agents[0], { ...agents[1], status: "dead" }] })
    await waitFor(() => expect(screen.getByLabelText("Focused").textContent).toBe("LEAD"))
  })

  it("starts another swarm for the parent in view, and reads its state once started", async () => {
    open("LEAD")
    await screen.findByRole("region", { name: "Swarm of PARENT" })
    fireEvent.click(screen.getByRole("button", { name: /swarm/i }))
    expect(screen.getByRole("dialog", { name: "Start swarm" }).textContent).toContain("For PARENT")
    fetchState.mockClear()
    fireEvent.click(screen.getByText("Started"))
    expect(fetchState).toHaveBeenCalledWith("PARENT")
  })

  it("folds the events away on a phone", async () => {
    Object.defineProperty(window, "innerWidth", { value: 400, configurable: true })
    open("LEAD")
    expect((await screen.findByText("Swarm events")).closest("details")?.textContent).toContain("Events of PARENT")
  })
})
