import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { ToolCallCard } from "../NativeToolCallCard"
import type { NativeToolItem } from "../../lib/nativeAgentSync"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

afterEach(cleanup)

const call = (tool: Partial<NativeToolItem>): NativeToolItem => ({ key: "k", toolName: "grep", args: {}, ...tool })

// Text glyphs standing in for icons (DESIGN.md § Components: Disclosure).
const glyphs = /[▶▼📚]/u

describe("ToolCallCard", () => {
  it("says whether a call is open on its button, with no glyph for the arrow", () => {
    render(<ToolCallCard agentId="a" tool={call({ args: { pattern: "x" }, summary: "x in src" })} grouped={false} />)
    const row = screen.getByRole("button", { name: /^grep/ })

    expect(row.getAttribute("aria-expanded")).toBe("false")
    expect(row.textContent).not.toMatch(glyphs)
    fireEvent.click(row)
    expect(row.getAttribute("aria-expanded")).toBe("true")
    expect(row.textContent).not.toMatch(glyphs)
  })

  it("names the skill a read loaded in words, without an emoji", () => {
    render(<ToolCallCard agentId="a" tool={call({ toolName: "read", args: { path: "/s/tdd/SKILL.md" }, skillName: "tdd" })} grouped={false} />)

    const line = screen.getByText(/^Skill:/)
    expect(line.textContent).not.toMatch(glyphs)
    expect(line.closest("div")?.textContent).toBe("Skill: tdd")
  })
})
