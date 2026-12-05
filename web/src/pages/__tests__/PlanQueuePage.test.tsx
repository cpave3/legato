import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { PlanListItem } from "../../lib/plan"
import { PlanQueuePage } from "../PlanQueuePage"

const refresh = vi.fn()
const workflowStepAction = vi.fn(async () => ({}))
afterEach(() => { cleanup(); vi.clearAllMocks(); shown = plans })

const item = (over: Partial<PlanListItem>): PlanListItem => ({ plan_id: "pl-1", task_id: "LEG-1", name: "", title: "Plan", summary: "", status: "proposed", revision: 1, unanswered_required: 0, updated_at: "2026-12-01 10:00:00", kind: "plan", approval: "required", group: "waiting", ...over })
const plans: PlanListItem[] = [
  item({ plan_id: "pl-search", title: "Search plan", summary: "Add FTS", revision: 2, unanswered_required: 1 }),
  item({ plan_id: "pl-spec", task_id: "LEG-7", title: "Goldfish spec", status: "published", kind: "spec", approval: "none", revision: 3,
    gate: { run_id: "wr-1", run_title: "jira-spec-goldfish", step: "approve", title: "Approve the spec to build it?", options: ["Build it", "Stop"] } }),
  item({ plan_id: "pl-recent", task_id: "LEG-8", title: "Recent spec", status: "published", kind: "spec", group: "recent" }),
  item({ plan_id: "pl-old", task_id: "LEG-9", title: "Old triage", status: "completed", kind: "triage", group: "older" }),
]

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
let shown: PlanListItem[] = plans
vi.mock("../../hooks/usePlan", () => ({ usePlans: () => ({ data: shown, loading: false, error: null, refresh }) }))
vi.mock("../../lib/workflow", () => ({ workflowStepAction: (...args: unknown[]) => workflowStepAction(...(args as [])) }))

const show = () => render(<MemoryRouter><PlanQueuePage /></MemoryRouter>)
const section = (name: string) => screen.getByRole("region", { name })

describe("PlanQueuePage", () => {
  it("puts the plans waiting for the operator first, then those updated recently", () => {
    show()
    const waiting = section("Waiting for you")
    expect(within(waiting).getByRole("link", { name: /Search plan/ }).getAttribute("href")).toBe("/plans/pl-search")
    expect(within(waiting).getByText("1 required")).toBeTruthy()
    const spec = within(waiting).getByRole("link", { name: /Goldfish spec/ })
    expect(spec.getAttribute("href")).toBe("/plans/pl-spec")
    expect(within(spec).getByText("Spec")).toBeTruthy()
    expect(within(spec).getByText("LEG-7")).toBeTruthy()
    expect(within(spec).getByText("Revision 3")).toBeTruthy()
    expect(within(spec).getByText("Published")).toBeTruthy()
    expect(within(waiting).getByText("Approve the spec to build it?")).toBeTruthy()
    expect(within(waiting).getByRole("link", { name: "Open run" }).getAttribute("href")).toBe("/workflows/runs/wr-1")
    expect(within(section("Recently updated")).getByRole("link", { name: /Recent spec/ })).toBeTruthy()
    expect(screen.queryByText("Old triage")).toBeNull()
  })

  it("takes a gate's choice from the row", async () => {
    show()
    fireEvent.click(screen.getByRole("button", { name: "Build it" }))
    await waitFor(() => expect(workflowStepAction).toHaveBeenCalledWith("", "wr-1", "approve", "choose:Build it"))
    expect(refresh).toHaveBeenCalled()
  })

  it("asks before Stop ends the run", async () => {
    show()
    fireEvent.click(screen.getByRole("button", { name: "Stop" }))
    expect(workflowStepAction).not.toHaveBeenCalled()
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the run" }))
    await waitFor(() => expect(workflowStepAction).toHaveBeenCalledWith("", "wr-1", "approve", "choose:Stop"))
  })

  it("lists every plan under All, filtered by kind and status", () => {
    show()
    fireEvent.click(screen.getByRole("button", { name: /All plans/ }))
    const all = section("All plans")
    expect(within(all).getAllByRole("link")).toHaveLength(4)
    fireEvent.change(within(all).getByLabelText("Kind"), { target: { value: "spec" } })
    expect(within(all).getAllByRole("link").map(link => link.getAttribute("href"))).toEqual(["/plans/pl-spec", "/plans/pl-recent"])
    fireEvent.change(within(all).getByLabelText("Status"), { target: { value: "completed" } })
    expect(within(all).queryAllByRole("link")).toHaveLength(0)
    fireEvent.change(within(all).getByLabelText("Kind"), { target: { value: "" } })
    expect(within(all).getByRole("link", { name: /Old triage/ })).toBeTruthy()
  })

  it("starts with the page header: the Plans h1 and a labelled Refresh", () => {
    show()
    expect(screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)).toEqual(["Plans"])
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    expect(refresh).toHaveBeenCalledOnce()
  })

  it("lays the list out as every list is: the h1 and the groups on the list column, each group's rows on one list (LEG-869)", () => {
    show()
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    const waiting = within(section("Waiting for you")).getByRole("list", { name: "Waiting for you" })
    expect(within(waiting).getAllByRole("listitem")).toHaveLength(2)
    expect(waiting.closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
  })

  it("says so when there are no plans at all", () => {
    shown = []
    show()
    expect(screen.getByRole("heading", { name: "No plans yet" })).toBeTruthy()
    expect(screen.queryByRole("region", { name: "Waiting for you" })).toBeNull()
  })
})
