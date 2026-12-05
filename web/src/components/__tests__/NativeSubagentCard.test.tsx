import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, expect, it } from "vitest"
import { SubagentCard } from "../NativeSubagentCard"

afterEach(cleanup)

it("says whether a subagent's card is open on its button, with no glyph for the arrow", () => {
  render(<SubagentCard tool={{ key: "s1", toolName: "spawn_agent", args: { purpose: "Look around", prompt: "Find the tests" } }} nodes={[]} />)
  const card = screen.getByTestId("subagent-card-s1")
  const toggle = within(card).getByRole("button", { name: /Look around/ })

  expect(toggle.getAttribute("aria-expanded")).toBe("true")
  expect(card.textContent).not.toMatch(/[▶▼]/u)
  fireEvent.click(toggle)
  expect(toggle.getAttribute("aria-expanded")).toBe("false")
  expect(card.textContent).not.toMatch(/[▶▼]/u)
})
