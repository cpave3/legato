import { render, screen, cleanup } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { GoToAgentButton } from "../GoToAgentButton"
import type { AgentInfo } from "../../lib/agentWire"

vi.mock("../../hooks/useRunningAgent", () => ({
  useSubjectAgent: vi.fn(),
}))

import { useSubjectAgent } from "../../hooks/useRunningAgent"

afterEach(() => {
  cleanup()
  vi.mocked(useSubjectAgent).mockReset()
})

const none = { live: null, ended: null, related: [], loading: false }
const agent = (task_id: string, extra: Partial<AgentInfo> = {}) => ({ id: 1, task_id, task_title: "Build feature", status: "running", activity: "working", ...extra }) as AgentInfo

function show(props: Parameters<typeof GoToAgentButton>[0] = { taskId: "T-1" }) {
  return render(<MemoryRouter><GoToAgentButton {...props} /></MemoryRouter>)
}

describe("GoToAgentButton", () => {
  it("renders nothing when the subject has no agent", () => {
    vi.mocked(useSubjectAgent).mockReturnValue(none)
    expect(show().container.firstChild).toBeNull()
  })

  it("renders nothing while loading", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, loading: true })
    expect(show().container.firstChild).toBeNull()
  })

  it("links to the live agent by its address", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, live: agent("T-1") })
    show()
    const link = screen.getByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=T-1")
    expect(link.getAttribute("title")).toBe("Go to agent: Build feature")
  })

  it("links to a named slot's agent and names its slot", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, live: agent("T-1_reviewer", { slot: "reviewer" }) })
    show({ taskId: "T-1", agentId: "T-1_reviewer" })
    const link = screen.getByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=T-1_reviewer")
    expect(link.getAttribute("title")).toBe("Go to agent: Build feature, in its reviewer slot")
  })

  it("passes the page's subject to the resolver", () => {
    vi.mocked(useSubjectAgent).mockReturnValue(none)
    show({ taskId: "RUN", agentId: "wf-1", fallbackTaskId: "CARD" })
    expect(useSubjectAgent).toHaveBeenCalledWith({ taskId: "RUN", agentId: "wf-1", fallbackTaskId: "CARD" })
  })

  it("shows a disabled Agent ended when the agent has ended", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, ended: agent("T-1", { status: "dead" }) })
    show()
    expect(screen.queryByRole("link")).toBeNull()
    expect((screen.getByRole("button", { name: "Agent ended" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("renders nothing when several agents run and none is the subject's", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, related: [agent("wf-1"), agent("wf-2")] })
    expect(show().container.firstChild).toBeNull()
  })

  it("uses the theme's roles, not raw palette colours", () => {
    vi.mocked(useSubjectAgent).mockReturnValue({ ...none, live: agent("T-1") })
    show()
    expect(screen.getByRole("link", { name: "Go to agent" }).className).not.toMatch(/indigo-/)
  })
})
