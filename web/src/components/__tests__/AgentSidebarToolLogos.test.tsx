import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { AgentSidebar } from "../AgentSidebar"
import { AppAppearanceCard } from "../settings/SettingsCards"
import { AGENT_TOOL_LOGOS_KEY, agentToolLogosEnabled, setAgentToolLogosEnabled } from "../../lib/appearancePreferences"
import type { AgentInfo } from "../../lib/agentWire"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: `legato-${task_id}`, command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 600, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

function sidebar(agents: AgentInfo[]) {
  return render(<AgentSidebar agents={agents} selectedId={null} onSelect={() => {}} onSpawn={() => {}} />)
}

const entry = (id: string) => document.querySelector<HTMLElement>(`[data-agent="${id}"]`)!
const logoOf = (id: string) => entry(id).querySelector<HTMLElement>("[data-agent-tool-logo]")

beforeEach(() => localStorage.clear())
afterEach(cleanup)

describe("agent tool logos in the agent sidebar (LEG-1049)", () => {
  it("is on by default", () => {
    expect(agentToolLogosEnabled()).toBe(true)
  })

  it("draws each tool's logo before the agent's ID, named and with a tooltip", () => {
    sidebar([
      agent("LEG-1", { agent_kind: "claude-code" }),
      agent("LEG-2", { agent_kind: "codex" }),
      agent("LEG-3", { agent_kind: "chimera" }),
      agent("LEG-4", { agent_kind: "antigravity" }),
    ])
    for (const [id, mark, name] of [["LEG-1", "claude", "Claude Code"], ["LEG-2", "codex", "Codex"], ["LEG-3", "chimera", "Chimera"], ["LEG-4", "antigravity", "Antigravity"]]) {
      const logo = within(entry(id)).getByRole("img", { name })
      expect(logo.getAttribute("title")).toBe(name)
      expect(logo.getAttribute("data-agent-tool-logo")).toBe(mark)
      expect(logo.querySelector("svg")).not.toBeNull()
      // Before the ID, in the same line.
      const key = within(entry(id)).getByText(id)
      expect(logo.compareDocumentPosition(key) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
  })

  it("puts every logo in the same fixed square, so the IDs line up", () => {
    sidebar([agent("LEG-1", { agent_kind: "claude-code" }), agent("LEG-2", { agent_kind: "antigravity" }), agent("LEG-3", { agent_kind: "aider" })])
    const boxes = ["LEG-1", "LEG-2", "LEG-3"].map((id) => logoOf(id)!.className)
    for (const box of boxes) {
      expect(box).toContain("size-3.5")
      expect(box).toContain("shrink-0")
    }
    expect(new Set(boxes).size).toBe(1)
  })

  it("keeps the slot for a tool with no logo of its own, with a neutral icon and the tool's name", () => {
    sidebar([agent("LEG-9", { agent_kind: "aider" }), agent("LEG-8", { agent_kind: "" })])
    expect(within(entry("LEG-9")).getByRole("img", { name: "aider" }).getAttribute("data-agent-tool-logo")).toBe("bot")
    expect(within(entry("LEG-8")).getByRole("img", { name: "Shell" }).getAttribute("data-agent-tool-logo")).toBe("terminal")
  })

  it("draws the logo on each agent of a task group, before its slot", () => {
    sidebar([
      agent("LEG-742", { card_task_id: "LEG-742", slot: "main", agent_kind: "claude-code" }),
      agent("LEG-742_reviewer", { card_task_id: "LEG-742", slot: "reviewer", agent_kind: "codex", started_at: "2026-12-01T11:00:00Z" }),
    ])
    expect(logoOf("LEG-742")?.getAttribute("data-agent-tool-logo")).toBe("claude")
    expect(logoOf("LEG-742_reviewer")?.getAttribute("data-agent-tool-logo")).toBe("codex")
    expect(entry("LEG-742_reviewer").getAttribute("aria-label")).toBe("reviewer, LEG-742_reviewer, Codex")
  })

  it("leaves the slot out altogether when the setting is off", () => {
    localStorage.setItem(AGENT_TOOL_LOGOS_KEY, "false")
    sidebar([
      agent("LEG-1"),
      agent("LEG-742", { card_task_id: "LEG-742", slot: "main" }),
      agent("LEG-742_reviewer", { card_task_id: "LEG-742", slot: "reviewer", agent_kind: "codex" }),
    ])
    expect(document.querySelector("[data-agent-tool-logo]")).toBeNull()
    expect(entry("LEG-742_reviewer").getAttribute("aria-label")).toBe("reviewer, LEG-742_reviewer")
  })

  it("follows the setting as it changes, without a reload", () => {
    sidebar([agent("LEG-1")])
    expect(logoOf("LEG-1")).not.toBeNull()
    act(() => setAgentToolLogosEnabled(false))
    expect(logoOf("LEG-1")).toBeNull()
    act(() => setAgentToolLogosEnabled(true))
    expect(logoOf("LEG-1")).not.toBeNull()
  })

  it("is a switch in Settings › Appearance, on until turned off, and remembered", () => {
    render(<AppAppearanceCard />)
    const toggle = screen.getByRole("button", { name: "Agent tool logos" })
    expect(toggle.getAttribute("aria-pressed") ?? toggle.getAttribute("aria-checked")).toBe("true")
    fireEvent.click(toggle)
    expect(localStorage.getItem(AGENT_TOOL_LOGOS_KEY)).toBe("false")
    expect(agentToolLogosEnabled()).toBe(false)
  })
})
