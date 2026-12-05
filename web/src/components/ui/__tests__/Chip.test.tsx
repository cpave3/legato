import { cleanup, render, screen } from "@testing-library/react"
import { CircleDot } from "lucide-react"
import { afterEach, describe, expect, it } from "vitest"

import { Chip } from "../Chip"
import { SectionLabel } from "../SectionLabel"

// Chips and section labels are in the label role, in sentence case
// (DESIGN.md § Components).

describe("Chip", () => {
  afterEach(cleanup)

  it("is neutral unless it names a state", () => {
    render(<Chip>Plan</Chip>)

    const classes = screen.getByText("Plan").className.split(" ")
    expect(classes).toEqual(expect.arrayContaining(["bg-lw-raised", "text-lw-text-2", "rounded-sm", "text-xs", "font-medium"]))
    expect(classes).not.toContain("uppercase")
  })

  it.each(["live", "needs", "done", "error"] as const)("draws the %s state on its wash and ink, with its icon hidden from readers", tone => {
    const { container } = render(<Chip tone={tone} icon={CircleDot}>State</Chip>)

    const classes = screen.getByText("State").closest("span")!.className.split(" ")
    expect(classes).toEqual(expect.arrayContaining([`bg-lw-${tone}-soft`, `text-lw-${tone}`]))
    expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true")
  })
})

describe("SectionLabel", () => {
  afterEach(cleanup)

  it("heads a section in the label role and secondary ink", () => {
    render(<SectionLabel>Waiting for you</SectionLabel>)

    const label = screen.getByRole("heading", { level: 2, name: "Waiting for you" })
    expect(label.className.split(" ")).toEqual(expect.arrayContaining(["text-xs", "font-medium", "text-lw-text-2"]))
    expect(label.className).not.toMatch(/uppercase|tracking-/)
  })

  it("can be a plain label where no heading belongs", () => {
    render(<SectionLabel as="p">Filters</SectionLabel>)

    expect(screen.queryByRole("heading")).toBeNull()
    expect(screen.getByText("Filters").tagName).toBe("P")
  })
})
