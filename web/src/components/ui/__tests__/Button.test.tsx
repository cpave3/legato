import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { Button } from "../Button"

describe("Button", () => {
  it("provides consistent native button behavior", () => {
    const onClick = vi.fn()
    const { rerender } = render(
      <Button variant="destructive" size="icon" aria-label="Delete task" onClick={onClick}>
        ×
      </Button>,
    )

    const button = screen.getByRole("button", { name: "Delete task" })
    expect(button.getAttribute("type")).toBe("button")
    expect(button.className).toContain("size-11")
    expect(button.className).toContain("text-[var(--theme-canvas,#fff)]")
    fireEvent.click(button)
    expect(onClick).toHaveBeenCalledOnce()

    rerender(
      <Button disabled onClick={onClick}>
        Save
      </Button>,
    )
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    expect(onClick).toHaveBeenCalledOnce()
  })

  it("styles a child link without changing its semantics", () => {
    render(
      <Button asChild variant="outline" size="sm">
        <a href="/plans">View plans</a>
      </Button>,
    )

    const link = screen.getByRole("link", { name: "View plans" })
    expect(link.getAttribute("href")).toBe("/plans")
    expect(link.className).toContain("min-h-9")
    expect(link.className).toContain("border-lw-line-strong")
  })

  // DESIGN.md § Components: the variants a page reaches for are drawn from
  // the lw roles, so they follow every theme.
  it.each(["primary", "secondary", "outline", "ghost", "danger-outline"] as const)("draws the %s variant from the lw roles alone", variant => {
    render(<Button variant={variant}>Save</Button>)

    const classes = screen.getByRole("button", { name: "Save" }).className
    expect(classes).not.toMatch(/-(zinc|neutral|gray|slate|indigo|red|emerald|amber)-\d/)
    expect(classes).toMatch(/\b(bg|text)-lw-/)
    expect(classes).toContain("--theme-focus")
  })

  it("draws a destructive action as danger ink inside the control boundary, with no fill", () => {
    render(<Button variant="danger-outline">Reject</Button>)

    const classes = screen.getByRole("button", { name: "Reject" }).className.split(" ")
    expect(classes).toContain("text-lw-danger")
    // danger-line is 1.6:1 on the default ground; a control edge needs 3:1.
    expect(classes).toContain("border-lw-line-strong")
    expect(classes).not.toContain("border-lw-danger-line")
    expect(classes).toContain("bg-transparent")
    // danger is the ink of a destructive action, not the error state: no error wash on hover.
    expect(classes).not.toContain("hover:bg-lw-error-soft")
  })
})
