import { render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"
import { BriefOutcomeCounts } from "../BriefOutcomeCounts"
import { briefOutcomeRows } from "../../lib/briefOutcomes"

const { counts } = vi.hoisted(() => ({ counts: vi.fn() }))
vi.mock("../../lib/review", () => ({ reviewBriefOutcomeCounts: counts }))

describe("BriefOutcomeCounts", () => {
  it("adds up each kind's outcomes and leaves out kinds with none", () => {
    const rows = briefOutcomeRows([
      { kind: "decision", outcome: "acknowledged", count: 3 }, { kind: "decision", outcome: "flagged", count: 1 }, { kind: "unverified", outcome: "", count: 2 },
    ])
    expect(rows).toEqual([
      { kind: "decision", label: "Decision made for you", acknowledged: 3, asked: 0, flagged: 1, open: 0 },
      { kind: "unverified", label: "Unverified", acknowledged: 0, asked: 0, flagged: 0, open: 2 },
    ])
  })

  it("draws a table of the counts, and nothing before any brief", async () => {
    counts.mockResolvedValueOnce([{ kind: "irreversible", outcome: "asked", count: 2 }])
    const { unmount } = render(<BriefOutcomeCounts baseUrl="" />)
    const table = await screen.findByRole("table", { name: "Review brief items by kind" })
    expect(within(table).getByText("Irreversible or wide").closest("tr")?.textContent).toBe("Irreversible or wide0200")
    unmount()
    counts.mockResolvedValueOnce([])
    const { container } = render(<BriefOutcomeCounts baseUrl="" />)
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(container.innerHTML).toBe("")
  })
})
