import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { ShellButton } from "../ShellButton"
import { AgentSlotsProvider } from "../SlotTabs"
import type { AgentInfo } from "../../lib/agentWire"

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: "Task", tmux_session: "", command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const main = agent("c", { card_task_id: "c", slot: "main", working_dir: "/jobs/ex-1/repo" })
const bare = agent("b", { card_task_id: "b", slot: "main" })
const shell = agent("c_shell", { card_task_id: "c", slot: "shell", agent_kind: "shell", command: "zsh", working_dir: "/jobs/ex-1/repo" })

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function reply(status: number, body: unknown) {
  return vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }))
}

describe("ShellButton", () => {
  it("opens the card's shell in the agent's folder and puts it in view", async () => {
    const fetch = reply(200, { agent_id: "c_shell", task_id: "c", tmux_session: "legato-c_shell", working_dir: "/jobs/ex-1/repo", existing: false })
    vi.stubGlobal("fetch", fetch)
    const onSelect = vi.fn()
    render(<AgentSlotsProvider agents={[main]} onSelect={onSelect}><ShellButton agentId="c" /></AgentSlotsProvider>)
    const button = screen.getByRole("button", { name: "Open shell" })
    expect(button.getAttribute("title")).toContain("/jobs/ex-1/repo")
    fireEvent.click(button)
    await waitFor(() => expect(onSelect).toHaveBeenCalledWith("c_shell"))
    expect(fetch.mock.calls[0][0]).toBe("/api/agents/c/shell")
    expect(fetch.mock.calls[0][1].method).toBe("POST")
  })

  it("is disabled, saying why, for an agent with no working folder", () => {
    render(<AgentSlotsProvider agents={[bare]} onSelect={() => {}}><ShellButton agentId="b" /></AgentSlotsProvider>)
    const button = screen.getByRole("button", { name: "Open shell" }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(button.getAttribute("title")).toBe("This agent has no working folder recorded")
  })

  it("says why the shell could not open", async () => {
    vi.stubGlobal("fetch", reply(409, { error: "the agent has no working folder recorded: /gone is no longer there" }))
    render(<AgentSlotsProvider agents={[main]} onSelect={() => {}}><ShellButton agentId="c" /></AgentSlotsProvider>)
    fireEvent.click(screen.getByRole("button", { name: "Open shell" }))
    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toBe("Could not open the shell: the agent has no working folder recorded: /gone is no longer there.")
  })

  it("closes the shell and goes back to the card's agent", async () => {
    const fetch = reply(200, { status: "ok" })
    vi.stubGlobal("fetch", fetch)
    const onSelect = vi.fn()
    render(<AgentSlotsProvider agents={[main, shell]} onSelect={onSelect}><ShellButton agentId="c_shell" /></AgentSlotsProvider>)
    expect(screen.queryByRole("button", { name: "Open shell" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Close shell" }))
    await waitFor(() => expect(onSelect).toHaveBeenCalledWith("c"))
    expect(fetch.mock.calls[0][0]).toBe("/api/agents/c_shell/shell")
    expect(fetch.mock.calls[0][1].method).toBe("DELETE")
  })

  it("draws nothing outside an agent list", () => {
    expect(render(<ShellButton agentId="c" />).container.textContent).toBe("")
  })
})
