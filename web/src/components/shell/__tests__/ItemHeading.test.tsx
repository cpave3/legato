import { cleanup, render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it } from "vitest"

import { ItemHeading } from "../ItemHeading"

// On an item's page the h1 is the rail word; the item is an h2 in the band
// under it, after a back link to the list (DESIGN.md § Layout).

describe("ItemHeading", () => {
  afterEach(cleanup)

  it("leads back to the list, then names the item with its facts", () => {
    render(<MemoryRouter><ItemHeading back={{ to: "/plans", label: "All plans" }} title="Ship the thing" meta={<span>LEG-1</span>} /></MemoryRouter>)
    expect(screen.getByRole("link", { name: "All plans" }).getAttribute("href")).toBe("/plans")
    expect(screen.getByRole("heading", { level: 2, name: "Ship the thing" })).toBeTruthy()
    expect(screen.getByText("LEG-1")).toBeTruthy()
  })

  it("can carry a breadcrumb in place of a plain back link", () => {
    render(<MemoryRouter><ItemHeading back={<nav aria-label="Breadcrumb">crumbs</nav>} title="Brief" /></MemoryRouter>)
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toBeTruthy()
  })
})
