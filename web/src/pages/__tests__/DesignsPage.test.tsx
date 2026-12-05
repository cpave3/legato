import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { DesignPageItem } from "../../lib/design"
import { DesignsPage } from "../DesignsPage"

const refresh = vi.fn()
afterEach(() => { cleanup(); vi.clearAllMocks(); shown = designs })

const item = (over: Partial<DesignPageItem>): DesignPageItem => ({
  design_id: "dz-1", task_id: "t-1", task_key: "LEG-1", task_title: "Task", name: "d", title: "Design", summary: "", status: "proposed",
  revision: 1, frames: 2, open_comments: 0, updated_at: "2026-12-01 10:00:00", group: "waiting", ...over,
})
const designs: DesignPageItem[] = [
  item({ design_id: "dz-sidebar", title: "Sidebar", task_key: "LEG-790", task_title: "Narrow the sidebar", revision: 2, thumbnail_url: "/r/dr-1/thumb.png" }),
  item({ design_id: "dz-gated", title: "Checkout", status: "changes_requested", task_key: "LEG-791",
    gate: { run_id: "wr-1", run_title: "design-proposal", step: "rounds/0/ask", title: "Approve the design?", options: ["Approve", "Revise", "Stop"] } }),
  item({ design_id: "dz-b9fbef757202e122", title: "Review brief", status: "approved", task_id: "t-778", task_key: "LEG-778", task_title: "Redesign the review brief", group: "recent" }),
  item({ design_id: "dz-old", title: "Old board", status: "rejected", task_key: "LEG-500", task_title: "Board", task_archived: true, group: "older" }),
]

let shown: DesignPageItem[] = designs
vi.mock("../../hooks/useDesign", () => ({ useDesigns: () => ({ data: { designs: shown, content_origin: "https://legato.local:3081" }, loading: false, error: null, refresh }) }))

const show = () => render(<MemoryRouter><DesignsPage /></MemoryRouter>)
const section = (name: string) => screen.getByRole("region", { name })
const titles = () => screen.getAllByRole("heading", { level: 3 }).map(h => h.textContent)

describe("DesignsPage", () => {
  it("groups the designs: waiting for you, recently updated, then older", () => {
    show()
    const waiting = section("Waiting for you")
    expect(within(waiting).getByRole("link", { name: /Sidebar/ }).getAttribute("href")).toBe("/designs/dz-sidebar")
    expect(within(waiting).getByText("Revision 2")).toBeTruthy()
    expect(within(waiting).getByText("Approve the design?")).toBeTruthy()
    expect(within(waiting).getByRole("link", { name: "Open run" }).getAttribute("href")).toBe("/workflows/runs/wr-1")
    const recent = section("Recently updated")
    expect(within(recent).getByRole("link", { name: /Review brief/ }).getAttribute("href")).toBe("/designs/dz-b9fbef757202e122")
    expect(within(recent).getByText("Approved")).toBeTruthy()
    expect(within(section("Older")).getByText("Archived")).toBeTruthy()
    expect(titles()).toEqual(["Sidebar", "Checkout", "Review brief", "Old board"])
  })

  it("links each design's task, and shows its first frame's thumbnail from the content origin", () => {
    show()
    const task = screen.getByRole("link", { name: "LEG-778 Redesign the review brief" })
    expect(task.getAttribute("href")).toBe("/mission/t-778")
    const thumbnail = within(section("Waiting for you")).getByRole("link", { name: /Sidebar/ }).querySelector("img")
    expect(thumbnail?.getAttribute("src")).toBe("https://legato.local:3081/r/dr-1/thumb.png")
  })

  it("filters by title or task, and by status", () => {
    show()
    fireEvent.change(screen.getByRole("searchbox", { name: "Search designs" }), { target: { value: "leg-778" } })
    expect(titles()).toEqual(["Review brief"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search designs" }), { target: { value: "board" } })
    expect(titles()).toEqual(["Old board"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search designs" }), { target: { value: "" } })
    fireEvent.change(screen.getByLabelText("Status"), { target: { value: "changes_requested" } })
    expect(titles()).toEqual(["Checkout"])
    expect(within(section("Recently updated")).getByText("No design matches.")).toBeTruthy()
  })

  it("starts with the page header: the Designs h1 and a labelled Refresh", () => {
    show()
    expect(screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)).toEqual(["Designs"])
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    expect(refresh).toHaveBeenCalledOnce()
  })

  it("lays the list out as every list is: filters in one bar, each group's rows on one list on the list column (LEG-869)", () => {
    show()
    expect(screen.getByRole("group", { name: "Filter designs" })).toBeTruthy()
    const waiting = within(section("Waiting for you")).getByRole("list", { name: "Waiting for you" })
    expect(waiting.closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
  })

  it("says so when there are no designs at all", () => {
    shown = []
    show()
    expect(screen.getByRole("heading", { name: "No designs yet" })).toBeTruthy()
    expect(screen.queryByRole("searchbox")).toBeNull()
  })
})
