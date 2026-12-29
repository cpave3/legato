import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { useImperativeHandle, useState, type Ref } from "react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { MemoryRouter, useLocation } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import { AgentsPage } from "../Agents"
import { createQueryClient } from "../../lib/query"
import { STAGE_FILTER_KEY } from "../../hooks/useStageFilter"
import { mockReactFlow } from "../../test/reactFlow"

mockReactFlow()
// The agents being started have their own tests, and a query client.
vi.mock("../../components/PreparingAgents", () => ({ PreparingAgents: () => null }))
vi.mock("../../components/InterruptedAgents", () => ({ InterruptedAgents: () => null }))
vi.mock("../../components/UsageStrip", () => ({ UsageStrip: () => null }))


// The socket's functions keep their identity between renders, as the real
// ones do: the page reloads its agents whenever subscribe changes.
const { mockFetch, socket, voice, selection, activity } = vi.hoisted(() => ({
  mockFetch: vi.fn(),
  activity: { byTask: {} as Record<string, unknown[]> },
  voice: { enabled: false, start: vi.fn() },
  selection: { initial: "TASK-1" as string | null },
  socket: { send: vi.fn(), subscribe: () => () => {}, connected: true },
}))

vi.stubGlobal("fetch", mockFetch)
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => socket }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useApprovals", () => ({ useApprovals: () => ({ data: [], error: null, refresh: async () => {} }) }))
vi.mock("../../hooks/useAgentSelection", () => ({
  useAgentSelection: () => {
    const [selectedAgentId, setSelectedAgentId] = useState<string | null>(selection.initial)
    return { selectedAgentId, setSelectedAgentId }
  },
  useAgentReselected: () => {},
}))
vi.mock("../../hooks/useSettings", () => ({
  useSettings: () => ({ data: { ntfy_configured: false, voice_enabled: voice.enabled } }),
}))
vi.mock("../../hooks/useSwarmEvents", () => ({ useSwarmEvents: () => ({ fetchState: vi.fn(), states: {} }) }))
vi.mock("../../hooks/useTaskActivity", () => ({ useTaskActivity: (taskId: string) => ({ items: activity.byTask[taskId] ?? [] }) }))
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
vi.mock("../../components/TerminalPanel", () => ({
  TerminalPanel: ({ agentId }: { agentId: string }) => <div>Terminal of {agentId}</div>,
}))
// The terminal is typed into through xterm's own text box, named as xterm names it.
vi.mock("../../components/LiveTerminal", () => ({
  LiveTerminal: ({ agentId }: { agentId: string }) => <div>Terminal of {agentId}<textarea aria-label="Terminal input" /></div>,
}))
vi.mock("../../components/PromptBar", () => ({
  PromptBar: ({ ref }: { ref: Ref<unknown> }) => {
    useImperativeHandle(ref, () => ({ voiceStart: voice.start, voiceIsRecording: () => false }))
    return <textarea aria-label="Message" />
  },
}))
vi.mock("../../hooks/useTaskCard", () => ({
  useTaskCard: (id: string | null) => id ? {
    id, title: `${id} title`, status: "Doing",
    pr_meta: { repo: "acme/app", branch: "feature", pr_number: 12, pr_url: "https://github.com/acme/app/pull/12", state: "OPEN", is_draft: false, review_decision: "", check_status: "pass", comment_count: 0 },
  } : null,
}))
vi.mock("../../components/StartSwarmModal", () => ({ StartSwarmModal: () => null }))
vi.mock("../../components/SpawnEphemeralModal", () => ({
  SpawnEphemeralModal: ({ open }: { open: boolean }) => open ? <div role="dialog">Spawn an agent</div> : null,
}))
vi.mock("../../components/SwarmEventLog", () => ({ SwarmEventLog: () => null }))
vi.mock("../../components/AgentArtifactPanel", () => ({ AgentArtifactPanel: () => null }))

function agent(taskId: string, activity = "") {
  return {
    id: taskId === "TASK-1" ? 1 : 2, task_id: taskId, task_title: `${taskId} title`, tmux_session: `legato-${taskId}`,
    command: "codex", agent_kind: "codex", status: "running", activity, role: "",
    started_at: "2026-08-13T00:00:00Z", working_seconds: 1, waiting_seconds: 0, error_seconds: 0,
  }
}

function Location() {
  const location = useLocation()
  return <div data-testid="location">{location.pathname}{location.search}</div>
}

function open(address: string) {
  render(<MemoryRouter initialEntries={[address]}><AgentsPage /><Location /></MemoryRouter>)
}

const address = () => screen.getByTestId("location").textContent

let firstGroup: string | undefined
beforeEach(() => {
  firstGroup = undefined
  selection.initial = "TASK-1"
  activity.byTask = {}
  voice.enabled = false
  voice.start.mockReset()
  mockFetch.mockReset()
  socket.send.mockReset()
  mockFetch.mockImplementation((input: RequestInfo | URL) => {
    const path = String(input)
    if (path === "/api/agents") return Promise.resolve({ ok: true, status: 200, json: async () => [{ ...agent("TASK-1"), group: firstGroup }, agent("TASK-2", "waiting")] })
    if (path.endsWith("/preview")) return Promise.resolve({ ok: true, status: 200, json: async () => ({ content: `pane of ${path.split("/")[3]}` }) })
    return Promise.resolve({ ok: true, status: 200, json: async () => ({}), text: async () => "" })
  })
  localStorage.clear()
  Object.defineProperty(window, "innerWidth", { value: 1440, configurable: true })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it("shows every agent at once at /agents?view=ensemble, in place of one agent's terminal", async () => {
  open("/agents?view=ensemble")

  await waitFor(() => expect(screen.getByRole("region", { name: "Ensemble" })).toBeTruthy())
  // The agent that needs the person comes first.
  expect(screen.getAllByRole("article").map((tile) => tile.getAttribute("aria-label"))).toEqual(["TASK-2, needs you", "TASK-1, idle"])
  await waitFor(() => expect(screen.getByText("pane of TASK-2")).toBeTruthy())
  expect(screen.queryByText("Terminal of TASK-1")).toBeNull()
})

it("shares the Ensemble group through the address and restores it on reload", async () => {
  firstGroup = "Game & UI"
  open("/agents?view=ensemble")
  const filter = await screen.findByRole("combobox", { name: "Group" })
  fireEvent.change(filter, { target: { value: "Game & UI" } })
  expect(address()).toBe("/agents?view=ensemble&group=Game+%26+UI")
  expect(screen.queryByRole("article", { name: /TASK-2/ })).toBeNull()
  expect(screen.getByLabelText("Agents by state").textContent).not.toContain("needs you")
  const link = address()!
  cleanup()
  open(link)
  await screen.findByRole("article", { name: /TASK-1/ })
  expect(screen.getAllByRole("article")).toHaveLength(1)
  const picker = screen.getByRole("combobox", { name: "Group" })
  fireEvent.change(picker, { target: { value: screen.getByRole<HTMLOptionElement>("option", { name: "Ungrouped" }).value } })
  expect(screen.getByRole("article").getAttribute("aria-label")).toContain("TASK-2")
  fireEvent.change(picker, { target: { value: screen.getByRole<HTMLOptionElement>("option", { name: "All" }).value } })
  expect(screen.getAllByRole("article")).toHaveLength(2)
  expect(address()).toBe("/agents?view=ensemble")
})

it("does not stream the selected agent's terminal while the ensemble is shown", async () => {
  open("/agents?view=ensemble")

  await waitFor(() => expect(screen.getByRole("region", { name: "Ensemble" })).toBeTruthy())
  expect(socket.send).not.toHaveBeenCalledWith(expect.objectContaining({ type: "subscribe_agent" }))
})

it("stops streaming the terminal while the page is out of view, and streams it again on return", async () => {
  open("/agents")

  const last = () => socket.send.mock.calls.at(-1)?.[0]
  // The page subscribes again as its agent list loads; let it settle.
  await screen.findByText("Terminal of TASK-1")
  await waitFor(() => expect(last()).toEqual({ type: "subscribe_agent", agent_id: "TASK-1" }))

  window.dispatchEvent(new Event("legato:shell-leave"))
  await waitFor(() => expect(last()).toEqual({ type: "unsubscribe_agent", agent_id: "TASK-1" }))
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(last()).toEqual({ type: "unsubscribe_agent", agent_id: "TASK-1" })

  window.dispatchEvent(new Event("legato:shell-return"))
  await waitFor(() => expect(last()).toEqual({ type: "subscribe_agent", agent_id: "TASK-1" }))
})

it("opens an agent from its tile and leaves the ensemble", async () => {
  open("/agents?view=ensemble")
  fireEvent.click(await screen.findByRole("button", { name: "Open TASK-2" }))

  await waitFor(() => expect(screen.getByText("Terminal of TASK-2")).toBeTruthy())
  expect(address()).toBe("/agents")
  expect(screen.queryByRole("region", { name: "Ensemble" })).toBeNull()
})

it("moves a sidebar selection into a new group without switching terminals", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")
  const one = screen.getByRole("button", { name: /TASK-1 title/ })
  const two = screen.getByRole("button", { name: /TASK-2 title/ })
  fireEvent.click(two, { ctrlKey: true })
  fireEvent.click(one, { metaKey: true })
  expect(two.getAttribute("aria-pressed")).toBe("true")
  expect(screen.getByText("Terminal of TASK-1")).toBeTruthy()
  fireEvent.contextMenu(two)
  fireEvent.click(screen.getByRole("menuitem", { name: "Move to group…" }))
  expect(screen.getByText("Move 2 agents to group")).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: /New group/ }))
  fireEvent.change(screen.getByLabelText("New group name"), { target: { value: "Realmfall" } })
  fireEvent.click(screen.getByRole("button", { name: "Move" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  const puts = mockFetch.mock.calls.filter(([, init]) => init?.method === "PUT")
  expect(puts.map(([url, init]) => [url, JSON.parse(init.body)])).toEqual([
    ["/api/agents/TASK-2/group", { group: "Realmfall" }],
    ["/api/agents/TASK-1/group", { group: "Realmfall" }],
  ])
  expect(two.getAttribute("aria-pressed")).toBe("false")
})

it("goes to the ensemble from the agent list and back", async () => {
  open("/agents")
  fireEvent.click(await screen.findByRole("button", { name: "Ensemble" }))

  await waitFor(() => expect(address()).toBe("/agents?view=ensemble"))
  fireEvent.click(screen.getByRole("button", { name: "List" }))

  await waitFor(() => expect(address()).toBe("/agents"))
  expect(screen.getByText("Terminal of TASK-1")).toBeTruthy()
})

it("goes to the ensemble from the agent picker of a phone", async () => {
  Object.defineProperty(window, "innerWidth", { value: 390, configurable: true })
  open("/agents")
  fireEvent.click(await screen.findByRole("button", { name: "Ensemble" }))

  await waitFor(() => expect(screen.getByRole("region", { name: "Ensemble" })).toBeTruthy())
})

it("changes between the list and the ensemble with e", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")

  fireEvent.keyDown(window, { key: "e" })
  await waitFor(() => expect(address()).toBe("/agents?view=ensemble"))

  fireEvent.keyDown(window, { key: "e" })
  await waitFor(() => expect(address()).toBe("/agents"))
})

it("leaves e to the terminal and to an open dialog", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")

  fireEvent.keyDown(screen.getByLabelText("Terminal input"), { key: "e" })
  fireEvent.keyDown(window, { key: "e", ctrlKey: true })
  expect(address()).toBe("/agents")

  fireEvent.click(screen.getByTitle("Spawn new agent"))
  await screen.findByRole("dialog")
  fireEvent.keyDown(window, { key: "e" })
  expect(address()).toBe("/agents")
})

it("spawns an agent from the ensemble", async () => {
  open("/agents?view=ensemble")
  fireEvent.click(await screen.findByRole("button", { name: "Spawn agent" }))

  expect(await screen.findByRole("dialog")).toBeTruthy()
})

it("switches with a number key in the order the agent list shows", async () => {
  open("/agents")
  await new Promise<void>((resolve) => {
    const observer = new MutationObserver(() => {
      if (!screen.queryByText("Terminal of TASK-1")) return
      observer.disconnect()
      // TASK-2 waits on the person, so the list shows it first.
      fireEvent.keyDown(window, { key: "1", ctrlKey: true })
      resolve()
    })
    observer.observe(document.body, { childList: true, subtree: true })
  })
  await screen.findByText("Terminal of TASK-2")
})

it("takes v as soon as a selected agent is shown", async () => {
  selection.initial = null
  voice.enabled = true
  Object.defineProperty(window, "innerWidth", { value: 390, configurable: true })
  open("/agents?task=TASK-2")
  await new Promise<void>((resolve) => {
    const observer = new MutationObserver(() => {
      if (!screen.queryByText("Terminal of TASK-2")) return
      observer.disconnect()
      fireEvent.keyDown(window, { key: "v" })
      resolve()
    })
    observer.observe(document.body, { childList: true, subtree: true })
  })
  expect(voice.start).toHaveBeenCalledOnce()
})

it("sends a message typed into a tile to that agent", async () => {
  open("/agents?view=ensemble")
  const box = await screen.findByRole("textbox", { name: "Message TASK-2" })
  fireEvent.change(box, { target: { value: "go ahead" } })
  fireEvent.keyDown(box, { key: "Enter" })

  expect(socket.send).toHaveBeenCalledWith({ type: "agent_message", agent_id: "TASK-2", content: "go ahead" })
})

it("heads a terminal session with its task, its pull request and its actions", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")
  const header = screen.getByRole("banner")

  expect(header.textContent).toContain("TASK-1 title")
  expect(within(header).getByText("TASK-1 · PR #12")).toBeTruthy()
  expect(within(header).queryByRole("button", { name: "Open card" })).toBeNull()
  fireEvent.click(screen.getByTitle("More actions"))
  expect(screen.getByRole("menuitem", { name: "Refresh terminal" })).toBeTruthy()
})

it("opens the work related to the agent beside its chat, with a way to its card", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")
  const related = within(screen.getByRole("banner")).getByRole("button", { name: "Related work (2)" })

  fireEvent.click(related)
  expect(related.getAttribute("aria-pressed")).toBe("true")
  const panel = screen.getByRole("complementary", { name: "Related work" })
  expect(within(panel).getByRole("link", { name: /Pull request · #12/ })).toBeTruthy()
  fireEvent.click(within(panel).getByRole("link", { name: /Card · TASK-1/ }))
  await waitFor(() => expect(address()).toBe("/board?highlight_task=TASK-1"))
})

it("lists the workflow run of the card a workflow's agent works on, beside what it made on the task it runs on", async () => {
  selection.initial = "wf-run-task"
  activity.byTask = {
    "CARD-9": [{ kind: "workflow_run", id: "wr-1", title: "One-off", status: "running", href: "/workflows/runs/wr-1" }],
    // What the agent itself made is kept on the task it runs on, as
    // legato plan submit saves to LEGATO_TASK_ID; the run is on both.
    "wf-run-task": [
      { kind: "plan", id: "pl-1", title: "Triage plan", status: "proposed", href: "/plans/pl-1" },
      { kind: "workflow_run", id: "wr-1", title: "One-off", status: "running", href: "/workflows/runs/wr-1" },
    ],
  }
  mockFetch.mockImplementation((input: RequestInfo | URL) => {
    const path = String(input)
    if (path === "/api/agents") return Promise.resolve({ ok: true, status: 200, json: async () => [{ ...agent("wf-run-task"), attribution_task_id: "CARD-9", workflow_run_id: "wr-1", execution_kind: "workflow_agent" }] })
    return Promise.resolve({ ok: true, status: 200, json: async () => ({}), text: async () => "" })
  })
  open("/agents")
  await screen.findByText("Terminal of wf-run-task")

  fireEvent.click(within(screen.getByRole("banner")).getByRole("button", { name: /Related work/ }))
  const panel = screen.getByRole("complementary", { name: "Related work" })
  expect(within(panel).getByRole("link", { name: /One-off/ }).getAttribute("href")).toBe("/workflows/runs/wr-1")
  expect(within(panel).getByRole("link", { name: /Triage plan/ }).getAttribute("href")).toBe("/plans/pl-1")
})

it("closes the related work when Related is pressed again", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")
  const related = within(screen.getByRole("banner")).getByRole("button", { name: "Related work (2)" })

  fireEvent.click(related)
  fireEvent.click(related)
  expect(screen.queryByRole("complementary", { name: "Related work" })).toBeNull()
})

it("takes e as soon as the agents are shown", async () => {
  open("/agents")
  // Press e in the same moment the terminal appears, before anything after
  // the render has had a turn.
  await new Promise<void>((resolve) => {
    const observer = new MutationObserver(() => {
      if (!screen.queryByText("Terminal of TASK-1")) return
      observer.disconnect()
      fireEvent.keyDown(window, { key: "e" })
      resolve()
    })
    observer.observe(document.body, { childList: true, subtree: true })
  })

  await waitFor(() => expect(address()).toBe("/agents?view=ensemble"))
})

it("cancels the switching animation when the page unmounts", async () => {
  open("/agents")
  await screen.findByText("Terminal of TASK-1")
  vi.useFakeTimers()
  try {
    fireEvent.keyDown(window, { key: "1", ctrlKey: true })
    expect(screen.getByText("Terminal of TASK-2")).toBeTruthy()
    expect(document.querySelector(".terminal-glitch-overlay")).toBeTruthy()
    expect(vi.getTimerCount()).toBeGreaterThan(0)

    cleanup()
    expect(vi.getTimerCount()).toBe(0)
  } finally {
    vi.useRealTimers()
  }
})

it("selects the agent a run page links to on the graph, with its run's graph, even when the stage filter hides it", async () => {
  localStorage.setItem(STAGE_FILTER_KEY, "planning")
  const answer = mockFetch.getMockImplementation()!
  mockFetch.mockImplementation((input: RequestInfo | URL) => String(input).includes("/api/workflow-runs/")
    ? Promise.resolve({ ok: false, status: 404, json: async () => ({ error: "not found" }), text: async () => "not found" })
    : answer(input))
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={["/agents?view=graph&task=TASK-1&workflow=wr-1"]}><AgentsPage /><Location /></MemoryRouter></QueryClientProvider>)

  expect(await screen.findByRole("region", { name: "TASK-1" })).toBeTruthy()
  expect(await screen.findByRole("region", { name: /^Run graph:/ })).toBeTruthy()
  expect(localStorage.getItem(STAGE_FILTER_KEY)).toBeNull()
  await waitFor(() => expect(address()).not.toContain("task="))
  expect(screen.getByRole("region", { name: /^Run graph:/ })).toBeTruthy()
  expect(screen.getByRole("link", { name: "Back to workflow" }).getAttribute("href")).toBe("/workflows/runs/wr-1")
})

it("leads an agent opened from a run back to it from a line of its own above the header, not over its controls", async () => {
  open("/agents?task=TASK-1&workflow=wr-1")
  const header = await screen.findByRole("banner")
  const back = screen.getByRole("link", { name: "Back to workflow" })
  expect(back.getAttribute("href")).toBe("/workflows/runs/wr-1")
  expect(back.compareDocumentPosition(header) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(header.contains(back)).toBe(false)
  // In the page's flow: it never floats over the header's or the picker's buttons.
  expect(back.closest(".absolute, .fixed")).toBeNull()
})
