import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { JudgePicker } from "../JudgePicker"
import type { EvalJudge } from "../../../lib/evals"

// The judges GET /api/eval-judges gives: only tools whose adapters report
// the Judge capability, each with its blindness.
const judges: EvalJudge[] = [
  { agent: "sees-nothing", blind: "full" },
  { agent: "sees-some", blind: "partial", reason: "state_folders_visible" },
]

afterEach(cleanup)

const options = () => (screen.getAllByRole("option") as HTMLOptionElement[]).filter(option => option.value !== "")

describe("JudgePicker", () => {
  it("lists only the tools that can judge, each with how blind it is", () => {
    render(<JudgePicker judges={judges} value="" onChange={vi.fn()} />)
    expect(options().map(option => option.textContent)).toEqual(["sees-nothing · fully blind", "sees-some · partly blind (state folders visible)"])
  })

  it("names a known tool by its label, and leads the field with the chosen judge's mark", () => {
    const { container, rerender } = render(<JudgePicker judges={[{ agent: "claude-code", blind: "full" }, ...judges]} value="" onChange={vi.fn()} />)
    expect(options()[0].textContent).toBe("Claude Code · fully blind")
    expect(container.querySelector("[data-agent-mark]")).toBeNull()
    rerender(<JudgePicker judges={[{ agent: "claude-code", blind: "full" }, ...judges]} value="claude-code" onChange={vi.fn()} />)
    expect(container.querySelector("[data-agent-mark]")?.getAttribute("data-agent-mark")).toBe("claude")
  })

  it("says why a partly blind judge may be marked not fully blind, and picks a tool", () => {
    const onChange = vi.fn()
    render(<JudgePicker judges={judges} value="sees-some" onChange={onChange} />)
    expect(screen.getByText(/not fully blind/)).toBeTruthy()
    fireEvent.change(screen.getByLabelText("Judge"), { target: { value: "sees-nothing" } })
    expect(onChange).toHaveBeenCalledWith("sees-nothing")
  })

  it("offers a partly blind tool but disabled when the scorer requires full blindness", () => {
    render(<JudgePicker judges={judges} value="" onChange={vi.fn()} requireFull />)
    const [full, partial] = options()
    expect(full.disabled).toBe(false)
    expect(partial.disabled).toBe(true)
  })

  it("says so when no tool can judge", () => {
    render(<JudgePicker judges={[]} value="" onChange={vi.fn()} />)
    expect(screen.queryByLabelText("Judge")).toBeNull()
    expect(screen.getByText(/No agent tool can judge/)).toBeTruthy()
  })
})
