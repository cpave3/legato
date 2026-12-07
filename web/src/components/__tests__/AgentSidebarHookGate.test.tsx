import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { AgentSidebar } from "../AgentSidebar"
import type { AgentInfo } from "../../lib/agentWire"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))

const agent = (fields: Partial<AgentInfo>): AgentInfo => ({
  id: 1, task_id: "", task_title: "", tmux_session: "", command: "claude", agent_kind: "claude-code",
  status: "running", activity: "working", started_at: "", working_seconds: 60, waiting_seconds: 0, error_seconds: 0, stage: "implementing",
  ...fields,
})

afterEach(cleanup)

describe("AgentSidebar while a stop is held", () => {
  it("says what the gate checks, and nothing once it is released", () => {
    const { rerender } = render(<AgentSidebar agents={[agent({ task_id: "LEG-1", glance: "working", hook_gate: "checking codeeval" })]} selectedId={null} onSelect={() => {}} onSpawn={() => {}} />)
    // In the row's tooltip since LEG-873.
    expect(screen.getByRole("button", { name: /LEG-1/ }).title.split("\n")).toContain("Working: checking codeeval")
    rerender(<AgentSidebar agents={[agent({ task_id: "LEG-1", glance: "working" })]} selectedId={null} onSelect={() => {}} onSpawn={() => {}} />)
    expect(screen.getByRole("button", { name: /LEG-1/ }).title).not.toContain("checking codeeval")
  })
})
