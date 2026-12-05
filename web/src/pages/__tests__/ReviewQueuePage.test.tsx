import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewQueuePage } from "../ReviewQueuePage"
import type { ReviewQueueItem } from "../../lib/review"

const mocks = vi.hoisted(() => ({
  bulkDeleteReviews: vi.fn(),
  bulkRemoveReviewBriefs: vi.fn(),
  completeReviewBrief: vi.fn(),
  restoreReviewBriefs: vi.fn(),
  items: [] as unknown[],
  refresh: vi.fn(),
  hookCalls: [] as boolean[],
}))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato.test" }) }))

vi.mock("../../lib/review", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/review")>(),
  bulkDeleteReviews: mocks.bulkDeleteReviews,
  bulkRemoveReviewBriefs: mocks.bulkRemoveReviewBriefs,
  completeReviewBrief: mocks.completeReviewBrief,
  restoreReviewBriefs: mocks.restoreReviewBriefs,
}))

vi.mock("../../hooks/useReview", () => ({
  useReviewQueue: (includeCapturing = false) => {
    mocks.hookCalls.push(includeCapturing)
    if (mocks.hookCalls.length > 200) throw new Error("the review queue keeps rendering")
    // A new refresh on every call, as the real hook gives (LEG-797).
    return { data: mocks.items, loading: false, error: null, refresh: () => mocks.refresh() }
  },
}))

const brief = (loop: string, title: string, extra: Partial<ReviewQueueItem> = {}): ReviewQueueItem => ({
  kind: "brief", task_id: `T-${loop}`, tour_id: "", name: "", title, status: "brief", summary: "", unreviewed: 0, updated_at: "",
  ready_at: null, activity_at: "2026-07-17 09:00:00", loop_id: loop, brief_id: `rb-${loop}`, revision: 2, prs: [556],
  brief_count: 0, brief_need: 0, brief_answered: 0, brief_waiting: 0, brief_settled: 0, ...extra,
})

const tour = (id: string, name: string, extra: Partial<ReviewQueueItem> = {}): ReviewQueueItem => ({
  kind: "tour", task_id: `T-${id}`, tour_id: id, name, title: name, status: "ready", summary: "Next step: the stall clock", unreviewed: 7,
  updated_at: "", ready_at: null, activity_at: "2026-07-17 08:00:00", ...extra,
})

function renderPage(path = "/review", state?: unknown) {
  render(<MemoryRouter initialEntries={[{ pathname: path, state }]}>
    <Routes>
      <Route path="/review" element={<ReviewQueuePage />} />
      <Route path="/review/brief/:loop" element={<p>The brief</p>} />
    </Routes>
  </MemoryRouter>)
}

const group = (name: string) => screen.getByRole("region", { name })
const rows = (name: string) => within(group(name)).getAllByRole("listitem").filter((li) => li.hasAttribute("data-queue-row"))

describe("ReviewQueuePage", () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.bulkDeleteReviews.mockReset().mockResolvedValue(1)
    mocks.bulkRemoveReviewBriefs.mockReset().mockResolvedValue(1)
    mocks.completeReviewBrief.mockReset().mockResolvedValue(undefined)
    mocks.restoreReviewBriefs.mockReset().mockResolvedValue(1)
    mocks.refresh.mockReset().mockResolvedValue(undefined)
    mocks.hookCalls.length = 0
    mocks.items = [
      brief("rl-1", "Retry with back-off", { brief_need: 2, brief_answered: 1, brief_waiting: 1, brief_settled: 4, brief_top: { severity: "high", title: "Migration drops `attempt`" } }),
      tour("rt-1", "Mission Control shows stalled work", { brief_id: "rb-t", brief_need: 1 }),
      brief("rl-2", "Agents grouped by repository", { brief_waiting: 2, brief_asked_at: "2026-07-17T14:21:00Z", agent_state: "working" }),
      brief("rl-3", "Shipping lists loops by stack", { nothing_needed: true }),
      tour("rt-2", "Work in progress", { status: "capturing", unreviewed: 1 }),
    ]
  })

  it("groups entries by what they need from you, each saying what and naming its top item", () => {
    renderPage()
    expect(mocks.hookCalls.every(Boolean)).toBe(true)
    expect(screen.getByRole("list", { name: "Progress" }).textContent).toBe("2 need you1 waiting on the agent1 ready to complete")
    const needs = rows("Needs you")
    expect(needs).toHaveLength(2)
    expect(needs[0].textContent).toContain("2 need you")
    expect(needs[0].textContent).toContain("1 new answer")
    expect(needs[0].textContent).toContain("1 waiting on the agent")
    expect(needs[0].textContent).toContain("High·Migration drops attempt")
    expect(within(needs[0]).getByRole("link").getAttribute("href")).toBe("/review/brief/rl-1")
    expect(needs[1].textContent).toContain("7 steps to review")
    expect(needs[1].textContent).toContain("Brief: 1 needs you")
    expect(rows("Waiting on the agent")[0].textContent).toMatch(/Asked .+, and the agent is working on it/)
    expect(rows("Nothing needs you")[0].textContent).toContain("The briefer found nothing for you in revision 2")
    const capturing = group("Tours still being written")
    expect(within(capturing).queryByText("Work in progress")).toBeNull()
    fireEvent.click(within(capturing).getByRole("button", { name: /Tours still being written/ }))
    expect(within(capturing).getByText("Work in progress")).toBeTruthy()
  })

  it("lays the queue out as every list is: the h1 and the groups on the list column (LEG-869)", () => {
    renderPage()
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    const needs = within(group("Needs you")).getByRole("list", { name: "Needs you" })
    expect(needs.closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
  })

  it("completes a brief that needs nothing from its row, with Undo", async () => {
    renderPage()
    fireEvent.click(within(rows("Nothing needs you")[0]).getByRole("button", { name: /Complete/ }))
    await waitFor(() => expect(mocks.completeReviewBrief).toHaveBeenCalledWith("http://legato.test", "rl-3"))
    const toast = await screen.findByRole("status")
    expect(toast.textContent).toContain("Completed T-rl-3. Its loop goes on.")
    fireEvent.click(within(toast).getByRole("button", { name: "Undo" }))
    await waitFor(() => expect(mocks.restoreReviewBriefs).toHaveBeenCalledWith("http://legato.test", ["rl-3"]))
  })

  it("says what removing does to each entry, and which stay, before it removes them", async () => {
    mocks.items = [...mocks.items, brief("rl-4", "Held brief", { brief_need: 1, held: true })]
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "Select" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Mission Control shows stalled work" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Shipping lists loops by stack" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Held brief" }))
    expect(screen.getByText("3 selected")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: /Remove/ }))
    const dialog = within(screen.getByRole("dialog"))
    expect(dialog.getByRole("heading", { name: "Remove 2 from the queue?" })).toBeTruthy()
    const going = dialog.getByRole("list", { name: "Removed" })
    expect(going.textContent).toContain("Mission Control shows stalled workThe tour and its comments are deleted.")
    expect(going.textContent).toContain("Shipping lists loops by stackLeaves the queue. The brief and its review loop stay.")
    expect(dialog.getByRole("list", { name: "Stays" }).textContent).toContain("Held brief")
    fireEvent.click(dialog.getByRole("button", { name: /Remove 2 from the queue/ }))
    await waitFor(() => expect(mocks.bulkDeleteReviews).toHaveBeenCalledWith("http://legato.test", ["rt-1"]))
    expect(mocks.bulkRemoveReviewBriefs).toHaveBeenCalledWith("http://legato.test", ["rl-3"])
    const toast = await screen.findByRole("status")
    expect(toast.textContent).toContain("Removed 2 from the queue.")
    fireEvent.click(within(toast).getByRole("button", { name: "Undo" }))
    await waitFor(() => expect(mocks.restoreReviewBriefs).toHaveBeenCalledWith("http://legato.test", ["rl-3"]))
  })

  it("keeps the selection and surfaces an error when removal fails", async () => {
    mocks.bulkDeleteReviews.mockRejectedValue(new Error("delete failed"))
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "Select" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Mission Control shows stalled work" }))
    fireEvent.click(screen.getByRole("button", { name: /Remove/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: /Remove 1 from the queue/ }))
    expect(await screen.findByRole("alert")).toBeTruthy()
    expect(screen.getByText("delete failed")).toBeTruthy()
    expect(screen.getByText("1 selected")).toBeTruthy()
  })

  it("moves with J and K, selects with X and leaves selecting with Escape", () => {
    renderPage()
    fireEvent.keyDown(window, { key: "j" })
    fireEvent.keyDown(window, { key: "j" })
    fireEvent.keyDown(window, { key: "x" })
    expect(screen.getByText("1 selected")).toBeTruthy()
    expect((screen.getByRole("checkbox", { name: "Select Mission Control shows stalled work" }) as HTMLInputElement).checked).toBe(true)
    fireEvent.keyDown(window, { key: "Escape" })
    expect(screen.queryByText("1 selected")).toBeNull()
    expect(screen.getByRole("button", { name: "Select" })).toBeTruthy()
  })

  it("offers Undo when the brief page completed an entry", async () => {
    renderPage("/review", { left: { loopId: "rl-9", label: "LEG-9" } })
    await new Promise((resolve) => setTimeout(resolve, 100))
    expect(mocks.hookCalls.length).toBeLessThan(20)
    expect(screen.getAllByRole("status")).toHaveLength(1)
    const toast = screen.getByRole("status")
    expect(toast.textContent).toContain("LEG-9 left your queue. Its loop goes on.")
    fireEvent.click(within(toast).getByRole("button", { name: "Undo" }))
    await waitFor(() => expect(mocks.restoreReviewBriefs).toHaveBeenCalledWith("http://legato.test", ["rl-9"]))
  })

})
