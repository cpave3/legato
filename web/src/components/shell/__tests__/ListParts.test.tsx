import { cleanup, render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it } from "vitest"

import { EmptyLine, ListRow, ListRows, ListSection } from "../ListParts"

// The parts every list page draws its groups and rows with (DESIGN.md §
// Page archetypes, List).

describe("ListSection", () => {
  afterEach(cleanup)

  it("is a region named for its group, with its heading and count", () => {
    render(<ListSection title="Waiting for you" count={3} aside="Oldest first"><p>rows</p></ListSection>)
    const region = screen.getByRole("region", { name: "Waiting for you" })
    const heading = within(region).getByRole("heading", { level: 2 })
    expect(heading.textContent).toBe("Waiting for you3")
    expect(within(region).getByText("Oldest first")).toBeTruthy()
  })

  it("says its empty line when it has nothing", () => {
    render(<ListSection title="Recently updated" empty="Nothing changed in the last 7 days.">{[]}</ListSection>)
    expect(screen.getByText("Nothing changed in the last 7 days.")).toBeTruthy()
    expect(screen.queryByRole("list")).toBeNull()
  })
})

describe("ListRows and ListRow", () => {
  afterEach(cleanup)

  it("lists rows, each a link to the item with its title as a heading", () => {
    render(<MemoryRouter><ListRows label="Plans">
      <ListRow to="/plans/a" title="Ship the thing" meta={<span>LEG-1</span>} summary="Why it matters" trailing={<span>2m ago</span>} />
      <ListRow to="/plans/b" title="Another" footer={<div>Gate</div>} />
    </ListRows></MemoryRouter>)
    const list = screen.getByRole("list", { name: "Plans" })
    const items = within(list).getAllByRole("listitem")
    expect(items).toHaveLength(2)
    const link = within(items[0]).getByRole("link")
    expect(link.getAttribute("href")).toBe("/plans/a")
    expect(within(link).getByRole("heading", { level: 3, name: "Ship the thing" })).toBeTruthy()
    expect(within(link).getByText("Why it matters")).toBeTruthy()
    expect(within(link).getByText("2m ago")).toBeTruthy()
    // A row's footer (a gate, its actions) sits outside its link.
    expect(within(items[1]).getByText("Gate").closest("a")).toBeNull()
  })

  it("marks the focused row", () => {
    render(<MemoryRouter><ListRows label="Runs"><ListRow to="/x" title="X" focused /></ListRows></MemoryRouter>)
    expect(screen.getByRole("listitem").getAttribute("data-focused")).toBe("true")
  })

  it("draws a row that opens nothing without a link", () => {
    render(<ListRows label="Macros"><ListRow title="review" actions={<button type="button">Edit</button>} /></ListRows>)
    expect(screen.queryByRole("link")).toBeNull()
    expect(screen.getByRole("button", { name: "Edit" })).toBeTruthy()
  })
})

describe("EmptyLine", () => {
  afterEach(cleanup)

  it("is a quiet sentence", () => {
    render(<EmptyLine>No plans match.</EmptyLine>)
    expect(screen.getByText("No plans match.").className).toContain("text-lw-text-2")
  })
})
