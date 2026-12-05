import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { FilterBar, FilterSelect, SearchField } from "../FilterBar"

// A list's filters sit in one bar at the top of its column (DESIGN.md §
// Page archetypes, List): the search first and widest, then the selects,
// every field with a visible label.

describe("FilterBar", () => {
  afterEach(cleanup)

  it("groups its fields under a name", () => {
    render(<FilterBar label="Filter designs"><span>field</span></FilterBar>)
    expect(screen.getByRole("group", { name: "Filter designs" })).toBeTruthy()
  })

  it("has a search with a visible label and an example placeholder", () => {
    const onChange = vi.fn()
    render(<SearchField label="Search" name="designs" value="" onChange={onChange} placeholder="Title or task, such as LEG-778" />)
    const input = screen.getByRole("searchbox", { name: "Search designs" })
    expect(screen.getByText("Search")).toBeTruthy()
    fireEvent.change(input, { target: { value: "LEG" } })
    expect(onChange).toHaveBeenCalledWith("LEG")
  })

  it("has selects with Any first", () => {
    const onChange = vi.fn()
    render(<FilterSelect label="Status" value="" onChange={onChange} options={[{ value: "proposed", label: "Proposed" }]} />)
    const select = screen.getByRole("combobox", { name: "Status" }) as HTMLSelectElement
    expect([...select.options].map(option => option.textContent)).toEqual(["Any", "Proposed"])
    fireEvent.change(select, { target: { value: "proposed" } })
    expect(onChange).toHaveBeenCalledWith("proposed")
  })

  it("names the empty choice as asked", () => {
    render(<FilterSelect label="Workflow" any="Any workflow" value="" onChange={() => {}} options={[]} />)
    expect(screen.getByRole("option", { name: "Any workflow" })).toBeTruthy()
  })
})
