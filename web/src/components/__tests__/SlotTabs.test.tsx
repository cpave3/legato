import { cleanup, fireEvent, render, renderHook, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { AgentSlotsProvider, SlotTabs } from "../SlotTabs"
import { useAgentSwitchKeys } from "../agents-page/useAgentKeys"
import type { AgentInfo } from "../../lib/agentWire"

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: "Task", tmux_session: "", command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const main = agent("c", { card_task_id: "c", slot: "main" })
const reviewer = agent("c_reviewer", { card_task_id: "c", slot: "reviewer", agent_kind: "codex", started_at: "2026-12-01T11:00:00Z" })
const solo = agent("solo")

afterEach(cleanup)

describe("SlotTabs", () => {
  it("names each agent of the task in view and puts the chosen one in view", () => {
    const onSelect = vi.fn()
    render(<AgentSlotsProvider agents={[main, reviewer, solo]} onSelect={onSelect}><SlotTabs taskId="c_reviewer" /></AgentSlotsProvider>)
    const tabs = screen.getByRole("tablist", { name: "Agents on c" })
    expect(tabs).toBeTruthy()
    const [first, second] = screen.getAllByRole("tab")
    expect(first.textContent).toContain("main")
    expect(second.getAttribute("aria-selected")).toBe("true")
    expect(second.textContent).toContain("Codex")
    fireEvent.click(first)
    expect(onSelect).toHaveBeenCalledWith("c")
  })

  it("draws nothing for a task with one agent, or outside a provider", () => {
    const { container } = render(<AgentSlotsProvider agents={[main, reviewer, solo]} onSelect={() => {}}><SlotTabs taskId="solo" /></AgentSlotsProvider>)
    expect(container.textContent).toBe("")
    cleanup()
    expect(render(<SlotTabs taskId="c" />).container.textContent).toBe("")
  })
})

describe("the next-slot key", () => {
  it("moves to the next agent of the task in view, wrapping", () => {
    const onSwitch = vi.fn()
    const { rerender } = renderHook(({ selectedId }) => useAgentSwitchKeys({ agents: [main, reviewer, solo], listOrder: (list) => list, selectedId, onSwitch }), { initialProps: { selectedId: "c" } })
    fireEvent.keyDown(window, { key: "`", code: "Backquote", ctrlKey: true })
    expect(onSwitch).toHaveBeenLastCalledWith("c_reviewer")
    rerender({ selectedId: "c_reviewer" })
    fireEvent.keyDown(window, { key: "`", code: "Backquote", ctrlKey: true })
    expect(onSwitch).toHaveBeenLastCalledWith("c")
    rerender({ selectedId: "solo" })
    onSwitch.mockClear()
    fireEvent.keyDown(window, { key: "`", code: "Backquote", ctrlKey: true })
    expect(onSwitch).not.toHaveBeenCalled()
  })

  it("cycles every slot of the task, even those the list's stage filter hides", () => {
    const onSwitch = vi.fn()
    // The list shows only the main slot (filtered); the task has both.
    renderHook(() => useAgentSwitchKeys({ agents: [main, solo], slotAgents: [main, reviewer, solo], listOrder: (list) => list, selectedId: "c", onSwitch }))
    fireEvent.keyDown(window, { key: "`", code: "Backquote", ctrlKey: true })
    expect(onSwitch).toHaveBeenCalledWith("c_reviewer")
  })
})
