import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { DetailPage, ListPage, PageBody, PageColumn, PageFrame } from "../PageFrame"
import { pageWidths } from "../pageWidth"
import { PageHeader } from "../PageHeader"

// The page archetypes' frame (DESIGN.md § Layout, Page archetypes): a header
// band and a centred content column whose gutters widen with the window,
// the header's row on the same column so the h1 and the content share one
// left edge.

describe("PageColumn", () => {
  afterEach(cleanup)

  it("centres its content at the width of its archetype, inside the gutters", () => {
    render(<PageColumn width="reading">text</PageColumn>)
    const column = screen.getByText("text")
    expect(column.className).toContain("mx-auto")
    expect(column.className).toContain(pageWidths.reading)
    expect(column.className).toContain("px-4")
    expect(column.className).toContain("sm:px-6")
    expect(column.className).toContain("lg:px-8")
  })

  it("has no cap at full width, and keeps a workspace's gutters", () => {
    render(<PageColumn width="full">text</PageColumn>)
    const column = screen.getByText("text")
    expect(column.className).not.toMatch(/max-w-/)
    expect(column.className).toContain("sm:px-6")
    expect(column.className).not.toContain("lg:px-8")
  })
})

describe("PageFrame", () => {
  afterEach(cleanup)

  it("puts the header's row on the page's column", () => {
    render(<PageFrame width="list" header={<PageHeader title="Plans" />}>rows</PageFrame>)
    const heading = screen.getByRole("heading", { level: 1, name: "Plans" })
    const row = heading.closest("[data-page-column]")
    expect(row?.className).toContain(pageWidths.list)
    expect(screen.getByText("rows").closest("[data-page-column]")?.className).toContain(pageWidths.list)
  })

  it("lets a header outside a frame keep the full width", () => {
    render(<PageHeader title="Board" />)
    const row = screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")
    expect(row?.className).not.toMatch(/max-w-/)
  })

  it("scrolls its body below the header", () => {
    render(<PageFrame width="wide" header={<PageHeader title="Reports" />}>body</PageFrame>)
    const body = screen.getByText("body").closest("[data-page-body]")
    expect(body?.className).toContain("overflow-y-auto")
  })
})

describe("ListPage and DetailPage", () => {
  afterEach(cleanup)

  it("gives a list the list column", () => {
    render(<ListPage header={<PageHeader title="Designs" />}>rows</ListPage>)
    expect(screen.getByText("rows").closest("[data-page-column]")?.className).toContain(pageWidths.list)
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.className).toContain(pageWidths.list)
  })

  it("centres a detail's document in the reading column", () => {
    render(<DetailPage header={<PageHeader title="Learning" />}>document</DetailPage>)
    expect(screen.getByText("document").closest("[data-page-column]")?.className).toContain(pageWidths.reading)
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.className).toContain(pageWidths.reading)
  })

  it("centres the document and its side panel together, the header's row spanning both", () => {
    render(<DetailPage header={<PageHeader title="Plans" />} aside={<aside aria-label="Feedback">panel</aside>}>document</DetailPage>)
    const column = screen.getByText("document").closest("[data-page-column]")
    expect(column?.getAttribute("data-page-column")).toBe("reading")
    const pair = column?.parentElement?.parentElement
    expect(pair?.className).toContain(pageWidths["reading-aside"])
    expect(pair?.className).toContain("mx-auto")
    expect(screen.getByRole("complementary", { name: "Feedback" }).parentElement).toBe(pair)
    // The side panel is not inside the document's column.
    expect(screen.getByText("panel").closest("[data-page-column]")).toBeNull()
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.className).toContain(pageWidths["reading-aside"])
  })

  it("puts notices at the top of a detail's column", () => {
    render(<DetailPage header={<PageHeader title="Review" />} notices={<p>notice</p>}>document</DetailPage>)
    const notice = screen.getByText("notice")
    expect(notice.closest("[data-page-notices]")).toBeTruthy()
  })
})

describe("PageBody", () => {
  afterEach(cleanup)

  it("is a scrolling region holding one column", () => {
    render(<PageBody width="list">inside</PageBody>)
    expect(screen.getByText("inside").closest("[data-page-body]")?.className).toContain("overflow-y-auto")
  })
})
