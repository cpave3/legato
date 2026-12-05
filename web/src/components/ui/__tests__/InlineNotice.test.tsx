import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { InlineNotice } from "../InlineNotice"

describe("InlineNotice", () => {
  afterEach(cleanup)

  it("announces outcomes without treating successful messages as warnings", () => {
    const { rerender } = render(<InlineNotice variant="success">Question sent</InlineNotice>)

    const status = screen.getByRole("status")
    expect(status.textContent).toBe("Question sent")
    expect(status.className).toContain("text-lw-live")

    rerender(<InlineNotice variant="warning">The agent returned a warning</InlineNotice>)
    expect(screen.getByRole("status").className).toContain("text-lw-needs")
  })

  it("announces errors as alerts", () => {
    render(<InlineNotice variant="error">Request failed</InlineNotice>)

    expect(screen.getByRole("alert").textContent).toBe("Request failed")
  })

  // DESIGN.md § Components: each notice is its state's wash and ink, with
  // a 1px border on all sides.
  it.each([
    ["info", "done"],
    ["success", "live"],
    ["warning", "needs"],
    ["error", "error"],
  ] as const)("draws %s on the %s wash and ink, bordered all round", (variant, state) => {
    render(<InlineNotice variant={variant}>Notice</InlineNotice>)

    const classes = screen.getByText("Notice").parentElement!.className.split(" ")
    expect(classes).toContain(`bg-lw-${state}-soft`)
    expect(classes).toContain(`text-lw-${state}`)
    expect(classes).toContain("border")
    expect(classes.join(" ")).not.toMatch(/-(indigo|emerald|amber|red)-\d/)
  })
})
