import { describe, expect, it } from "vitest"
import { knowledgePageCall } from "../agentUi"

describe("knowledgePageCall", () => {
  it("recognises show_knowledge_page under each agent tool's name, and reads the page from its marker", () => {
    for (const toolName of ["mcp__plugin_legato-tools_legato__show_knowledge_page", "legato.show_knowledge_page", "show_knowledge_page"]) {
      const shown = knowledgePageCall({ key: "1", toolName, args: { path: "prd", note: "Let's tighten it" }, result: { content: "Shown projects/PRD: rooms.md to the operator… [legato-page:projects%2FPRD%3A+rooms.md]" } })
      expect(shown).toEqual({ state: "shown", path: "projects/PRD: rooms.md", note: "Let's tighten it" })
    }
  })

  it("is pending until it has a result, failed without the marker, and null for other tools", () => {
    expect(knowledgePageCall({ key: "1", toolName: "legato.show_knowledge_page", args: { path: "PRD" } })?.state).toBe("pending")
    expect(knowledgePageCall({ key: "1", toolName: "legato.show_knowledge_page", args: { path: "PRD" }, result: { content: "page_not_found: no page" } })?.state).toBe("failed")
    expect(knowledgePageCall({ key: "1", toolName: "legato.knowledge_read", args: { path: "PRD" } })).toBeNull()
  })
})
