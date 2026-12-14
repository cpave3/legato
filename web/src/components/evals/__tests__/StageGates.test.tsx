import { render, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"
import { StageGates } from "../StageGates"

describe("a staged eval's gates", () => {
  it("says which variants went on and why the others were dropped", () => {
    render(<StageGates gates={[{ due_at: "2026-12-14T01:00:00Z", stage: "deep", after: "screen", decided_ms: Date.parse("2026-12-14T03:00:00Z"), verdicts: [
      { variant: "legato-v1", passed: true, baseline: true, means: { recall: 0.4 }, n: { recall: 10 } },
      { variant: "scoped", passed: true, means: { recall: 0.45 }, n: { recall: 10 } },
      { variant: "scoped-nits", passed: false, reason: "recall mean 0.1 is more than 0.1 under the baseline's 0.4", means: { recall: 0.1 }, n: { recall: 10 } },
    ] }]} />)
    const gate = screen.getByRole("listitem", { name: "Gate of deep" })
    expect(gate.textContent).toContain("deep after screen")
    const dropped = within(gate).getByRole("listitem", { name: "scoped-nits" })
    expect(dropped.textContent).toContain("Dropped")
    expect(dropped.textContent).toContain("more than 0.1 under the baseline's 0.4")
    const baseline = within(gate).getByRole("listitem", { name: "legato-v1" })
    expect(baseline.textContent).toContain("Went on")
    expect(baseline.textContent).toContain("Baseline")
    expect(baseline.textContent).toContain("recall 0.4 (n 10)")
  })

  it("shows nothing for an eval without stages", () => {
    const { container } = render(<StageGates gates={[]} />)
    expect(container.textContent).toBe("")
  })
})
