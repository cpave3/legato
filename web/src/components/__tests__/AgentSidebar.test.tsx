import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { AgentSidebar } from "../AgentSidebar"
import type { AgentInfo } from "../../lib/agentWire"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))

const longAgent: AgentInfo = {
  id: 1,
  task_id: "task-with-an-extremely-long-identifier-that-must-not-expand-the-sidebar",
  task_title: "A very long task title that should remain inside the fixed sidebar width",
  tmux_session: "legato-long-task",
  command: "chimera --with-a-very-long-command-that-should-be-truncated",
  agent_kind: "chimera",
  status: "running",
  activity: "working",
  started_at: "2026-07-27T12:00:00Z",
  working_seconds: 120,
  waiting_seconds: 0,
  error_seconds: 0,
}

afterEach(cleanup)

describe("AgentSidebar", () => {
  it("names the selected Claude account while keeping the unnamed default label", () => {
    render(<AgentSidebar agents={[
      { ...longAgent, task_id: "work", agent_kind: "claude-code", account: "work", account_label: "Work subscription", has_chimera_endpoint: true },
      { ...longAgent, id: 2, task_id: "default", agent_kind: "claude-code", has_chimera_endpoint: true },
    ]} selectedId={null} onSelect={() => {}} onSpawn={() => {}} />)
    // The tool is in the row's tooltip, not on the row (LEG-873).
    expect(screen.getByRole("button", { name: /^(?:Claude Code|Codex)?work/ }).title.split("\n")).toContain("Work subscription, Claude Code, native session")
    expect(screen.getByRole("button", { name: /^(?:Claude Code|Codex)?default/ }).title.split("\n")).toContain("Claude Code, native session")
  })

  it("marks an agent that showed artifacts the person has not seen", () => {
    const quiet: AgentInfo = { ...longAgent, id: 2, task_id: "quiet-task", task_title: "Quiet" }
    render(
      <AgentSidebar
        agents={[{ ...longAgent, task_id: "busy-task" }, quiet]}
        selectedId="quiet-task"
        onSelect={() => {}}
        onSpawn={() => {}}
        unseenArtifacts={{ "busy-task": 2 }}
      />,
    )

    expect(screen.getByLabelText("2 new artifacts").textContent).toBe("2")
    expect(screen.getAllByLabelText(/new artifact/)).toHaveLength(1)
  })

  it("lists agents under what they are doing, those that need the person first", () => {
    render(
      <AgentSidebar
        agents={[
          { ...longAgent, id: 1, task_id: "idle-one", activity: "" },
          { ...longAgent, id: 2, task_id: "busy-one", activity: "working" },
          { ...longAgent, id: 3, task_id: "asks-one", activity: "waiting", waiting_seconds: 300 },
          { ...longAgent, id: 4, task_id: "failed-one", activity: "error" },
        ]}
        selectedId={null}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    const headings = screen.getAllByRole("heading").map((heading) => heading.textContent)
    // An idle agent whose work is not finished is the operator's turn, under
    // those that need them.
    expect(headings).toEqual(["Needs you, 2", "Your turn, 1", "Working, 1"])
    const order = screen.getAllByRole("button", { name: /-one/ }).map((button) => button.getAttribute("data-agent"))
    expect(order).toEqual(["asks-one", "failed-one", "idle-one", "busy-one"])
  })

  it("shows how long an agent has been in its state, and how full its context is from 70%", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, task_id: "busy", activity: "working", working_seconds: 5 * 3600 + 44 * 60, agent_kind: "claude-code", has_chimera_endpoint: true }]}
        contexts={{ busy: { used: 730, window: 1000, share: 73 } }}
        selectedId={null}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    const entry = screen.getByRole("button", { name: /busy/ })
    expect(within(entry).getByText("5h 44m")).toBeTruthy()
    expect(within(entry).getByRole("img", { name: "Context 73% full" })).toBeTruthy()
    expect(entry.title.split("\n")).toContain("Context 73% full")
  })

  it("draws its recent activity as a row of slanted cells, one for each stretch of time", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, activity: "error", state_timeline: ["working", "waiting", "error", ""] }]}
        selectedId={longAgent.task_id}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    const bar = screen.getByRole("img", { name: /^Recent activity/ })
    expect([...bar.querySelectorAll("[data-state]")].map((cell) => cell.getAttribute("data-state"))).toEqual(["working", "waiting", "error", ""])
    expect(bar.querySelector('[data-state="working"]')!.className).toContain("-skew-x")
  })

  it("tags an eval's agent Eval beside its key, and no other agent", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, task_id: "wr-shadow", eval: true }, { ...longAgent, id: 2, task_id: "real-work" }]}
        selectedId={null}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    const tags = screen.getAllByText("Eval")
    expect(tags).toHaveLength(1)
    expect(tags[0].closest("button")!.getAttribute("aria-label") ?? tags[0].closest("button")!.textContent).toMatch(/wr-shadow/)
    expect(tags[0].getAttribute("title")).toMatch(/eval/i)
  })

  it("marks an agent outside the sandbox beside its key, apart from its tool", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, agent_kind: "claude-code", has_chimera_endpoint: true, unsandboxed: true, state_timeline: ["working", ""] }]}
        selectedId={longAgent.task_id}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    expect(screen.getByRole("img", { name: /^Outside Legato's sandbox/ })).toBeTruthy()
  })

  it("marks an agent whose containers may use the host network", () => {
    render(<AgentSidebar agents={[{ ...longAgent, sandboxed: true, docker_host_network: true, state_timeline: ["working"] }]} selectedId={longAgent.task_id} onSelect={() => {}} onSpawn={() => {}} />)
    expect(screen.getByRole("img", { name: /host's network/ })).toBeTruthy()
  })

  it("shows no sandbox mark for an agent inside the sandbox", () => {
    render(<AgentSidebar agents={[{ ...longAgent, state_timeline: ["working"] }]} selectedId={longAgent.task_id} onSelect={() => {}} onSpawn={() => {}} />)
    expect(screen.queryByRole("img", { name: /sandbox|network/ })).toBeNull()
  })

  it("constrains long agent metadata to the fixed sidebar width", () => {
    render(
      <AgentSidebar
        agents={[longAgent]}
        selectedId={longAgent.task_id}
        onSelect={vi.fn()}
        onSpawn={vi.fn()}
      />,
    )

    const sidebar = screen.getByLabelText("Agent sessions")
    const agentButton = screen.getByRole("button", { name: new RegExp(longAgent.task_id) })

    expect(sidebar.classList.contains("overflow-x-hidden")).toBe(true)
    expect(agentButton.classList.contains("min-w-0")).toBe(true)
    expect(agentButton.classList.contains("max-w-full")).toBe(true)
  })

  it("shows which agent tool each session runs and how it is connected", () => {
    render(
      <AgentSidebar
        agents={[
          { ...longAgent, id: 1, task_id: "task-claude", agent_kind: "claude-code", command: "claude", has_chimera_endpoint: true },
          { ...longAgent, id: 2, task_id: "task-codex", agent_kind: "codex", command: "codex" },
        ]}
        selectedId={null}
        onSelect={vi.fn()}
        onSpawn={vi.fn()}
      />,
    )

    expect(screen.getByRole("button", { name: /task-claude/ }).title.split("\n")).toContain("Claude Code, native session")
    expect(screen.getByRole("button", { name: /task-codex/ }).title.split("\n")).toContain("Codex, terminal session")
  })

  it("names the foreground process only when it is not the agent tool itself", () => {
    render(
      <AgentSidebar
        agents={[
          { ...longAgent, id: 1, task_id: "task-running", agent_kind: "claude-code", command: "claude" },
          { ...longAgent, id: 2, task_id: "task-exited", agent_kind: "claude-code", command: "zsh" },
        ]}
        selectedId={null}
        onSelect={vi.fn()}
        onSpawn={vi.fn()}
      />,
    )

    // "claude" beside a Claude Code badge says nothing; "zsh" says the tool
    // is not what is running in that pane.
    expect(screen.getByRole("button", { name: /task-running/ }).title).not.toContain("Running")
    expect(screen.getByRole("button", { name: /task-exited/ }).title.split("\n")).toContain("Running zsh")
  })

  it("reports the right-clicked agent without changing left-click selection", () => {
    const onSelect = vi.fn()
    const onAgentContextMenu = vi.fn()
    render(
      <AgentSidebar
        agents={[longAgent]}
        selectedId={null}
        onSelect={onSelect}
        onSpawn={vi.fn()}
        onAgentContextMenu={onAgentContextMenu}
      />,
    )

    const agentButton = screen.getByRole("button", { name: new RegExp(longAgent.task_id) })
    fireEvent.contextMenu(agentButton, { clientX: 41, clientY: 73 })

    expect(onAgentContextMenu).toHaveBeenCalledWith(longAgent, { x: 41, y: 73 })
    expect(onSelect).not.toHaveBeenCalled()

    fireEvent.click(agentButton)
    expect(onSelect).toHaveBeenCalledWith(longAgent.task_id)
  })

  it("marks an agent that is waiting on its own background work", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, activity: "background" }]}
        selectedId={longAgent.task_id}
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    // Not the operator's turn: a shell it started is still running.
    expect(screen.getByRole("heading", { name: "Working, 1" })).toBeTruthy()
    expect(screen.queryByRole("heading", { name: /Your turn/ })).toBeNull()
  })

  it("marks an agent that notifies, and gives a lone agent no menu of its own", () => {
    render(
      <AgentSidebar
        agents={[
          { ...longAgent, id: 1, task_id: "loud", notify_enabled: true },
          { ...longAgent, id: 2, task_id: "solo", activity: "" },
        ]}
        selectedId="solo"
        onSelect={() => {}}
        onSpawn={() => {}}
      />,
    )
    expect(within(screen.getByRole("button", { name: /loud/ })).getByLabelText("Notifications on")).toBeTruthy()
    const solo = screen.getByRole("button", { name: /^(?:Claude Code|Codex|Chimera)?solo/ })
    expect(solo.parentElement?.className).toContain("bg-lw-selected")
    expect(within(solo).queryByLabelText("Notifications on")).toBeNull()
    expect(solo.parentElement?.querySelectorAll(":scope > div > button").length).toBe(0)
  })

  it("numbers the agents for switching in the order it lists them", () => {
    render(
      <AgentSidebar
        agents={[{ ...longAgent, id: 1, task_id: "idle-one", activity: "" }, { ...longAgent, id: 2, task_id: "busy-one", activity: "working" }]}
        selectedId={null}
        onSelect={() => {}}
        onSpawn={() => {}}
        modifierHeld
      />,
    )
    expect(within(screen.getByRole("button", { name: /idle-one/ })).getByText("1")).toBeTruthy()
    expect(within(screen.getByRole("button", { name: /busy-one/ })).getByText("2")).toBeTruthy()
  })

  it("says no agents are running beside the Reeve, with a way to start one", () => {
    const onSpawn = vi.fn()
    render(<AgentSidebar agents={[{ ...longAgent, task_id: "reeve", reeve: true }]} selectedId={null} onSelect={() => {}} onSpawn={onSpawn} reeve={<div>Reeve</div>} />)
    expect(screen.getByText("No agents are running.")).toBeTruthy()
    fireEvent.click(screen.getByText("Spawn agent"))
    expect(onSpawn).toHaveBeenCalled()
  })

  it("keeps the last list, faded, while the server is lost, with a retry", () => {
    const onRetry = vi.fn()
    render(<AgentSidebar agents={[longAgent]} selectedId={null} onSelect={() => {}} onSpawn={() => {}} stale={{ asOf: new Date(2026, 11, 2, 9, 5), onRetry }} />)
    const banner = screen.getByRole("status")
    expect(banner.textContent).toMatch(/^As of .*09.05.* · reconnecting/)
    fireEvent.click(within(banner).getByRole("button", { name: "Retry" }))
    expect(onRetry).toHaveBeenCalled()
    expect(screen.getByRole("button", { name: /task-with-an/ }).closest(".opacity-55")).toBeTruthy()
  })
})
