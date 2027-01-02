import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { NativeAgentPanel } from "../NativeAgentPanel"

// The global voice sheet is outside the composer interaction under test.
vi.mock("../../voice/VoiceLauncher", () => ({ VoiceLauncher: () => null }))

const send = vi.fn()

vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({
    connected: true,
    send,
    subscribe: () => () => {},
  }),
}))

vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ baseUrl: "" }),
}))

type AgentFixture = {
  task_id: string
  task_title: string
  status?: string
  eval?: boolean
  agent_kind?: string
  reeve?: boolean
}

const agent = (task_id: string, task_title: string, extra: Partial<AgentFixture> = {}): AgentFixture => ({
  task_id, task_title, status: "running", agent_kind: "chimera", ...extra,
})

const baseAgents: AgentFixture[] = [
  agent("agent-1", "Current agent"),
  agent("agent-2", "Sibling in this worktree"),
  agent("agent-3", "Same repo, other checkout"),
  agent("agent-4", "No worktree agent", { agent_kind: "pi" }),
  agent("agent-5", "Ended agent", { status: "ended" }),
  agent("agent-6", "Eval agent", { eval: true }),
]

const basePlaces: Record<string, { repo?: string; worktree?: string }> = {
  "agent-1": { repo: "cpave3/legato", worktree: "/repo" },
  "agent-2": { repo: "cpave3/legato", worktree: "/repo" },
  "agent-3": { repo: "cpave3/legato", worktree: "/other-checkout" },
  "agent-5": { repo: "cpave3/legato", worktree: "/repo" },
  "agent-6": { repo: "cpave3/legato", worktree: "/repo" },
}

function serve(agents = baseAgents, places = basePlaces) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const path = String(input)
    if (path.includes("/snapshot")) {
      return new Response(JSON.stringify({ id: "session-1", status: "idle", messages: [], toolCalls: [] }), { status: 200 })
    }
    if (path.endsWith("/chimera/commands") || path.endsWith("/chimera/skills")) {
      return new Response(JSON.stringify([]), { status: 200 })
    }
    if (path === "/api/agents") {
      return new Response(JSON.stringify(agents.map((a) => ({
        id: 1, tmux_session: `legato-${a.task_id}`, command: "shell", activity: "working",
        started_at: "2027-01-01T00:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
        ...a,
      }))), { status: 200 })
    }
    if (path === "/api/agents/graph") {
      return new Response(JSON.stringify({ agents: places, links: [], peer_window_seconds: 1800 }), { status: 200 })
    }
    return new Response("[]", { status: 200 })
  })
}

function type(box: HTMLTextAreaElement, value: string) {
  fireEvent.change(box, { target: { value } })
  // jsdom does not move the caret on change; place it and report the
  // keyup a real keystroke would fire, so the caret is noted.
  box.setSelectionRange(value.length, value.length)
  fireEvent.keyUp(box)
}

async function openPanel(value: string, props: Record<string, unknown> = {}) {
  render(<NativeAgentPanel agentId="agent-1" {...props} />)
  const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
  type(box, value)
  await screen.findAllByRole("option")
  return box
}

function optionIds(): string[] {
  return within(screen.getByRole("listbox")).getAllByRole("option").map((o) => o.getAttribute("data-agent-id") ?? "")
}

function sentMessages(): string[] {
  return send.mock.calls.map(([message]) => message).filter((m) => m.type === "agent_message").map((m) => m.content)
}

describe("NativeAgentPanel @ mention picker", () => {
  beforeEach(() => {
    send.mockReset()
    localStorage.clear()
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it("shows only worktree siblings, with id, name and repo on each row", async () => {
    serve()
    const box = await openPanel("@")
    expect(optionIds()).toEqual(["agent-2"])
    const option = screen.getByRole("option", { name: /agent-2/ })
    expect(option.textContent).toContain("Sibling in this worktree")
    expect(option.textContent).toContain("cpave3/legato")
    expect(box.value).toBe("@")
  })

  it("narrows by id and by display name, case-insensitively", async () => {
    serve([
      ...baseAgents,
      agent("agent-9", "Fix the sidebar"),
    ], { ...basePlaces, "agent-9": { repo: "cpave3/legato", worktree: "/repo" } })
    const box = await openPanel("@FIX")
    expect(optionIds()).toEqual(["agent-9"])
    type(box, "@agent-")
    expect(optionIds()).toEqual(["agent-2", "agent-9"])
  })

  it("chooses the highlighted agent with Enter without sending", async () => {
    serve()
    const box = await openPanel("@agent")
    fireEvent.keyDown(box, { key: "Enter" })
    expect(box.value).toBe("@agent-2")
    expect(box.selectionStart).toBe(box.value.length)
    expect(screen.queryByRole("listbox")).toBeNull()
    expect(box).toHaveFocus()
    expect(sentMessages()).toEqual([])
  })

  it("moves the highlight with the arrows and chooses the highlighted row", async () => {
    serve([
      ...baseAgents,
      agent("agent-9", "Another sibling"),
    ], { ...basePlaces, "agent-9": { repo: "cpave3/legato", worktree: "/repo" } })
    const box = await openPanel("@")
    fireEvent.keyDown(box, { key: "ArrowDown" })
    expect(screen.getByRole("option", { name: /agent-9/ }).getAttribute("aria-selected")).toBe("true")
    fireEvent.keyDown(box, { key: "Enter" })
    expect(box.value).toBe("@agent-9")
    expect(sentMessages()).toEqual([])
  })

  it("chooses a row by click without sending", async () => {
    serve()
    const box = await openPanel("@")
    fireEvent.click(screen.getByRole("option", { name: /agent-2/ }))
    expect(box.value).toBe("@agent-2")
    expect(sentMessages()).toEqual([])
  })

  it("replaces only the current mention mid-draft", async () => {
    serve()
    render(<NativeAgentPanel agentId="agent-1" />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "ping @agent-2 and more")
    box.setSelectionRange(13, 13)
    fireEvent.select(box)
    await screen.findAllByRole("option")
    fireEvent.keyDown(box, { key: "Enter" })
    expect(box.value).toBe("ping @agent-2 and more")
    expect(box.selectionStart).toBe(13)
  })

  it("closes on Escape keeping the draft, and reopens when the person types", async () => {
    serve()
    const box = await openPanel("@agent")
    fireEvent.keyDown(box, { key: "Escape" })
    expect(screen.queryByRole("listbox")).toBeNull()
    expect(box.value).toBe("@agent")
    type(box, "@agent-")
    await screen.findAllByRole("option")
    expect(optionIds()).toEqual(["agent-2"])
  })

  it("does not open inside an email address or a @path query", async () => {
    serve()
    render(<NativeAgentPanel agentId="agent-1" />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "mail me@agent-2.com")
    expect(screen.queryByRole("listbox")).toBeNull()
    type(box, "@src/index.ts")
    expect(screen.queryByRole("listbox")).toBeNull()
  })

  it("says when no eligible agent matches, and Enter sends since there is nothing to choose", async () => {
    serve()
    render(<NativeAgentPanel agentId="agent-1" />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "@zzz")
    await screen.findByRole("listbox")
    expect(within(screen.getByRole("listbox")).getByText("No agents match")).not.toBeNull()
    fireEvent.keyDown(box, { key: "Enter" })
    expect(sentMessages()).toEqual(["@zzz"])
  })

  it("does not open on a restored draft until the user places a caret", async () => {
    serve()
    localStorage.setItem("legato:chimera-draft:agent-1", "@agent-2 ping")
    try {
      render(<NativeAgentPanel agentId="agent-1" />)
      const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
      await vi.waitFor(() => expect(box.value).toBe("@agent-2 ping"))
      expect(screen.queryByRole("listbox")).toBeNull()
      fireEvent.change(box, { target: { value: "@agent-2 ping" } })
      box.setSelectionRange(4, 4)
      fireEvent.keyUp(box)
      await screen.findAllByRole("option")
      expect(optionIds()).toEqual(["agent-2"])
    } finally {
      localStorage.removeItem("legato:chimera-draft:agent-1")
    }
  })

  it("says when the Reeve conversation has no other active agents", async () => {
    serve([agent("reeve-1", "The Reeve", { reeve: true })], { "reeve-1": { repo: "cpave3/legato", worktree: "/repo" } })
    render(<NativeAgentPanel agentId="reeve-1" reeve />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "@")
    await screen.findByRole("listbox")
    expect(within(screen.getByRole("listbox")).getByText("No active agents")).not.toBeNull()
  })

  it("says when the worktree has no other agents", async () => {
    serve([agent("agent-1", "Current agent")], basePlaces)
    render(<NativeAgentPanel agentId="agent-1" />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "@")
    await screen.findByRole("listbox")
    expect(within(screen.getByRole("listbox")).getByText("No agents in this worktree")).not.toBeNull()
    expect(box.value).toBe("@")
  })

  it("shows every active agent across worktrees in the Reeve conversation", async () => {
    serve([
      agent("reeve-1", "The Reeve", { reeve: true }),
      ...baseAgents.slice(1),
    ], { ...basePlaces, "reeve-1": { repo: "cpave3/legato", worktree: "/repo" } })
    render(<NativeAgentPanel agentId="reeve-1" reeve />)
    const box = await screen.findByRole("textbox", { name: "Message" }) as HTMLTextAreaElement
    type(box, "@")
    await screen.findAllByRole("option")
    expect(optionIds()).toEqual(["agent-2", "agent-3", "agent-4"])
  })
})
