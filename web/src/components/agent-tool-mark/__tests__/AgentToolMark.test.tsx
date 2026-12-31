import { cleanup, render } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"
import { AgentToolMark, DefaultAgentMark } from "../AgentToolMark"

afterEach(cleanup)

const markOf = (container: HTMLElement) => container.querySelector("[data-agent-mark]")

describe("AgentToolMark", () => {
  it("draws the mark the registry names for an agent tool, hidden from assistive technology", () => {
    for (const [kind, mark] of [["claude-code", "claude"], ["codex", "codex"], ["antigravity", "antigravity"], ["chimera", "chimera"], ["pi", "pi"], ["shell", "terminal"], ["aider", "bot"]]) {
      const { container, unmount } = render(<AgentToolMark kind={kind} />)
      const drawn = markOf(container)
      expect(drawn?.getAttribute("data-agent-mark")).toBe(mark)
      expect(drawn?.getAttribute("aria-hidden")).toBe("true")
      expect(drawn?.querySelector("svg")).not.toBeNull()
      unmount()
    }
  })

  it("draws the usage profile's icon for the default choice, which is no tool", () => {
    const { container } = render(<DefaultAgentMark />)
    expect(markOf(container)?.getAttribute("data-agent-mark")).toBe("default")
  })

  it("keeps the SVG ids of two Antigravity marks on one page apart", () => {
    const { container } = render(<><AgentToolMark kind="antigravity" /><AgentToolMark kind="antigravity" /></>)
    const ids = Array.from(container.querySelectorAll("[id]")).map((element) => element.id)
    expect(ids.length).toBeGreaterThan(0)
    expect(new Set(ids).size).toBe(ids.length)
    // Every reference points at an id inside its own mark.
    for (const mark of Array.from(container.querySelectorAll("[data-agent-mark]"))) {
      const own = new Set(Array.from(mark.querySelectorAll("[id]")).map((element) => element.id))
      const refs = Array.from(mark.querySelectorAll("[mask],[filter]")).map((element) => (element.getAttribute("mask") ?? element.getAttribute("filter"))!.slice(5, -1))
      expect(refs.length).toBeGreaterThan(0)
      for (const ref of refs) expect(own.has(ref)).toBe(true)
    }
  })
})
