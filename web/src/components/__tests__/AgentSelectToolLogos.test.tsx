import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it } from "vitest"
import { AgentSelect } from "../AgentSelect"
import { AGENT_TOOL_LOGOS_KEY, setAgentToolLogosEnabled } from "../../lib/appearancePreferences"
import type { AgentInfo } from "../../lib/agentWire"

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: "", command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 60, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const trigger = () => screen.getByRole("button", { name: /^Agent:/ })

// The treeitem for one agent: its text or its label carries its ID, and no
// other row's does (a task header carries "N agents", not a slot's ID).
const rowFor = (id: string) => {
  const items = screen.getAllByRole("treeitem")
  const item = items.find((el) => el.getAttribute("aria-label")?.endsWith(`, ${id}`)) ?? items.find((el) => el.textContent?.includes(id))
  if (!item) throw new Error(`no treeitem for ${id}`)
  return item
}

beforeEach(() => localStorage.clear())
afterEach(cleanup)

describe("agent tool logos in the mobile agent picker (AgentSelect)", () => {
  it("draws each harness's logo beside a single agent, before its ID, named and with a tooltip", () => {
    render(
      <AgentSelect
        agents={[
          agent("LEG-1", { agent_kind: "claude-code" }),
          agent("LEG-2", { agent_kind: "codex" }),
          agent("LEG-3", { agent_kind: "chimera" }),
          agent("LEG-4", { agent_kind: "antigravity" }),
          agent("LEG-5", { agent_kind: "pi" }),
        ]}
        selectedId="LEG-2"
        onSelect={() => {}}
      />,
    )
    fireEvent.click(trigger())

    for (const [id, mark, name] of [
      ["LEG-1", "claude", "Claude Code"],
      ["LEG-2", "codex", "Codex"],
      ["LEG-3", "chimera", "Chimera"],
      ["LEG-4", "antigravity", "Antigravity"],
      ["LEG-5", "pi", "Pi"],
    ]) {
      const row = rowFor(id)
      const logo = within(row).getByRole("img", { name })
      expect(logo.getAttribute("title")).toBe(name)
      expect(logo.getAttribute("data-agent-tool-logo")).toBe(mark)
      expect(logo.querySelector("svg")).not.toBeNull()
      // Before the ID, in the same first line, as in the sidebar.
      const key = within(row).getByText(id)
      expect(logo.compareDocumentPosition(key) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      // The selected state is untouched by the logo.
      expect(row.getAttribute("aria-current")).toBe(id === "LEG-2" ? "true" : null)
      // The tap target keeps its height.
      expect(row.className.split(" ")).toContain("min-h-11")
    }
  })

  it("keeps the slot for a harness with no logo of its own, with a neutral icon and the tool's name", () => {
    render(
      <AgentSelect
        agents={[agent("LEG-9", { agent_kind: "aider" }), agent("LEG-8", { agent_kind: "" })]}
        selectedId="LEG-9"
        onSelect={() => {}}
      />,
    )
    fireEvent.click(trigger())

    expect(within(rowFor("LEG-9")).getByRole("img", { name: "aider" }).getAttribute("data-agent-tool-logo")).toBe("bot")
    expect(within(rowFor("LEG-8")).getByRole("img", { name: "Shell" }).getAttribute("data-agent-tool-logo")).toBe("terminal")
  })

  it("draws the logo on each agent of a task group, before its slot, keeping the row's label", () => {
    render(
      <AgentSelect
        agents={[
          agent("LEG-742", { card_task_id: "LEG-742", slot: "main", agent_kind: "claude-code" }),
          agent("LEG-742_reviewer", { card_task_id: "LEG-742", slot: "reviewer", agent_kind: "codex", activity: "waiting", waiting_seconds: 180 }),
        ]}
        selectedId="LEG-742_reviewer"
        onSelect={() => {}}
      />,
    )
    fireEvent.click(trigger())

    expect(rowFor("LEG-742_reviewer").getAttribute("aria-label")).toBe("reviewer, LEG-742_reviewer")
    expect(rowFor("LEG-742_reviewer").getAttribute("aria-current")).toBe("true")
    const logo = within(rowFor("LEG-742_reviewer")).getByRole("img", { name: "Codex" })
    expect(logo.getAttribute("data-agent-tool-logo")).toBe("codex")
    const slot = within(rowFor("LEG-742_reviewer")).getByText("reviewer")
    expect(logo.compareDocumentPosition(slot) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(within(rowFor("LEG-742")).getByRole("img", { name: "Claude Code" }).getAttribute("data-agent-tool-logo")).toBe("claude")
  })

  it("keeps a row's other marks and a long title beside the logo", () => {
    render(
      <AgentSelect
        agents={[agent("LONG-1", {
          agent_kind: "codex",
          task_title: "Record a walk-through of the new board into libretto and narrate every column for a very long title",
          unsandboxed: true,
        })]}
        selectedId="LONG-1"
        onSelect={() => {}}
      />,
    )
    fireEvent.click(trigger())

    const row = rowFor("LONG-1")
    expect(within(row).getByRole("img", { name: "Codex" })).toBeTruthy()
    expect(within(row).getByRole("img", { name: /^Outside Legato's sandbox/ })).toBeTruthy()
    const title = within(row).getByText(/Record a walk-through/)
    expect(title.className.split(" ")).toEqual(expect.arrayContaining(["truncate", "flex-1"]))
    expect(row.className.split(" ")).toContain("min-h-11")
  })

  it("leaves the logo out altogether when the setting is off", () => {
    localStorage.setItem(AGENT_TOOL_LOGOS_KEY, "false")
    render(
      <AgentSelect
        agents={[
          agent("LEG-1", { agent_kind: "claude-code" }),
          agent("LEG-742", { card_task_id: "LEG-742", slot: "main", agent_kind: "claude-code" }),
          agent("LEG-742_reviewer", { card_task_id: "LEG-742", slot: "reviewer", agent_kind: "codex" }),
        ]}
        selectedId="LEG-1"
        onSelect={() => {}}
      />,
    )
    fireEvent.click(trigger())
    expect(document.querySelector("[data-agent-tool-logo]")).toBeNull()
  })

  it("follows the setting as it changes, without a reload", () => {
    render(<AgentSelect agents={[agent("LEG-1")]} selectedId="LEG-1" onSelect={() => {}} />)
    fireEvent.click(trigger())
    expect(document.querySelector("[data-agent-tool-logo]")).not.toBeNull()
    act(() => setAgentToolLogosEnabled(false))
    expect(document.querySelector("[data-agent-tool-logo]")).toBeNull()
    act(() => setAgentToolLogosEnabled(true))
    expect(document.querySelector("[data-agent-tool-logo]")).not.toBeNull()
  })
})
