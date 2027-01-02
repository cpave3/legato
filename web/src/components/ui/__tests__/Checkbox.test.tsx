import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { Checkbox } from "../Checkbox"

describe("Checkbox", () => {
  it("toggles on click and names itself by its label", () => {
    const onChange = vi.fn()
    render(<Checkbox checked={false} onChange={onChange} label="Save path as preset" />)
    const box = screen.getByRole("checkbox", { name: "Save path as preset" })
    fireEvent.click(box)
    expect(onChange).toHaveBeenCalledWith(true)
  })

  it("sizes its box at 20px on a 44px row, with a check shown only when ticked", () => {
    const { rerender } = render(<Checkbox checked={false} onChange={() => {}} label="Run without sandbox" sub="Sees your home folder." />)
    expect(screen.getByText("Sees your home folder.")).toBeTruthy()
    const box = screen.getByRole("checkbox", { name: /Run without sandbox/ })
    const row = box.closest("label")!
    expect(row.className).toContain("min-h-11")
    const swatch = row.querySelector("[data-checkbox-box]")!
    expect(swatch.className).toContain("size-5")
    expect(swatch.className).toContain("[&>svg]:hidden")
    expect(swatch.className).toContain("peer-checked:[&>svg]:block")

    rerender(<Checkbox checked onChange={() => {}} label="Run without sandbox" sub="Sees your home folder." />)
    expect(row.querySelector("[data-checkbox-box]")!.className).toContain("peer-checked:[&>svg]:block")
    expect(row.querySelector("[data-checkbox-box]")!.className).toContain("peer-checked:bg-lw-accent")
  })

  it("uses ariaLabel for the accessible name when the label carries a sub-line", () => {
    render(<Checkbox checked={false} onChange={() => {}} ariaLabel="lint" label={<span>lint</span>} sub="On by default" />)
    expect(screen.getByRole("checkbox", { name: "lint" })).toBeTruthy()
  })

  it("does not fire when disabled", () => {
    const onChange = vi.fn()
    render(<Checkbox checked={false} disabled onChange={onChange} label="Save path as preset" />)
    const box = screen.getByRole("checkbox", { name: "Save path as preset" }) as HTMLInputElement
    expect(box.disabled).toBe(true)
    fireEvent.click(box.closest("label")!)
    expect(onChange).not.toHaveBeenCalled()
  })
})
