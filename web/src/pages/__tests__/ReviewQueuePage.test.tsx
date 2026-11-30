import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewQueuePage } from "../ReviewQueuePage"

const mocks = vi.hoisted(() => ({
  bulkDeleteReviews: vi.fn(),
  bulkRemoveReviewBriefs: vi.fn(),
  briefs: [] as Record<string, unknown>[],
  refresh: vi.fn(),
  hookCalls: [] as boolean[],
}))

vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ baseUrl: "http://legato.test" }),
}))

vi.mock("../../lib/review", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/review")>(),
  bulkDeleteReviews: mocks.bulkDeleteReviews,
  bulkRemoveReviewBriefs: mocks.bulkRemoveReviewBriefs,
}))

vi.mock("../../hooks/useReview", () => ({
  useReviewQueue: (includeCapturing = false) => {
    mocks.hookCalls.push(includeCapturing)
    return ({
    data: [
      ...mocks.briefs,
      { task_id: "T-1", tour_id: "rt-task-1", name: "Review auth flow", title: "Review auth flow", status: "ready", summary: "Adds token refresh", unreviewed: 2, updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T00:00:00Z" },
      { task_id: "T-2", tour_id: "rt-task-2", name: "Already checked", title: "Already checked", status: "ready", summary: "Ready to complete", unreviewed: 0, updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T02:00:00Z" },
      ...(includeCapturing ? [{ task_id: "T-3", tour_id: "rt-task-3", name: "Work in progress", title: "Work in progress", status: "capturing", summary: "", unreviewed: 1, updated_at: "2026-07-17T10:00:00Z", activity_at: "2026-07-17T10:00:00Z" }] : []),
    ],
    loading: false,
    error: null,
    refresh: mocks.refresh,
  })},
}))

function renderPage() {
  render(<MemoryRouter><ReviewQueuePage /></MemoryRouter>)
}

describe("ReviewQueuePage", () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.bulkDeleteReviews.mockReset()
    mocks.bulkDeleteReviews.mockResolvedValue(2)
    mocks.refresh.mockReset()
    mocks.refresh.mockResolvedValue(undefined)
    mocks.hookCalls.length = 0
    mocks.briefs = []
    mocks.bulkRemoveReviewBriefs.mockReset()
    mocks.bulkRemoveReviewBriefs.mockResolvedValue(1)
  })

  it("shows queued work with progress and links into each tour", () => {
    renderPage()

    expect(screen.getByRole("heading", { name: "Review queue" })).toBeTruthy()
    expect(screen.getByText("Adds token refresh")).toBeTruthy()
    expect(screen.getByText("2 unreviewed")).toBeTruthy()
    expect(screen.getByText("Ready to complete")).toBeTruthy()
    expect(screen.getByRole("link", { name: /Review auth flow/ }).getAttribute("href")).toBe("/review/rt-task-1")
  })

  it("hides capturing reviews by default and reveals them explicitly", () => {
    renderPage()
    expect(mocks.hookCalls[0]).toBe(false)
    expect(screen.queryByText("Work in progress")).toBeNull()

    fireEvent.click(screen.getByRole("checkbox", { name: "Show incomplete captures" }))
    expect(mocks.hookCalls.at(-1)).toBe(true)
    expect(screen.getByText("Work in progress")).toBeTruthy()
    expect(screen.getByText("Incomplete — not marked ready")).toBeTruthy()
  })

  it("selects visible reviews and removes them after confirmation", async () => {
    renderPage()

    fireEvent.click(screen.getByRole("checkbox", { name: "Select Review auth flow" }))
    expect(screen.getByText("1 selected")).toBeTruthy()
    fireEvent.click(screen.getByRole("checkbox", { name: "Select all reviews" }))
    expect(screen.getByText("2 selected")).toBeTruthy()

    fireEvent.click(screen.getByRole("button", { name: "Remove selected" }))
    expect(screen.getByRole("dialog", { name: "Remove 2 reviews?" })).toBeTruthy()
    expect(screen.getByText(/Tasks and code will remain/)).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Remove 2 reviews" }))

    await waitFor(() => expect(mocks.bulkDeleteReviews).toHaveBeenCalledWith("http://legato.test", ["rt-task-1", "rt-task-2"]))
    expect(mocks.refresh).toHaveBeenCalledOnce()
  })

  it("keeps the selection and surfaces an error when removal fails", async () => {
    mocks.bulkDeleteReviews.mockRejectedValueOnce(new Error("review not found"))
    renderPage()

    fireEvent.click(screen.getByRole("checkbox", { name: "Select Review auth flow" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove selected" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove 1 review" }))

    expect((await screen.findByRole("alert")).textContent).toContain("review not found")
    expect((screen.getByRole("checkbox", { name: "Select Review auth flow" }) as HTMLInputElement).checked).toBe(true)
    expect(mocks.refresh).not.toHaveBeenCalled()
  })

 it("focuses Cancel and restores Remove selected after Escape", async () => {
    mocks.bulkDeleteReviews.mockClear()
    renderPage()
    fireEvent.click(screen.getByRole("checkbox", {name: "Select Review auth flow"}))
    const trigger = screen.getByRole("button", {name: "Remove selected"})
    trigger.focus()
    fireEvent.click(trigger)
    expect(document.activeElement).toBe(screen.getByRole("button", {name: "Cancel"}))
    fireEvent.keyDown(document, {key: "Escape"})
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(document.activeElement).toBe(trigger)
    expect(mocks.bulkDeleteReviews).not.toHaveBeenCalled()
 })

  // With agents.reviews off a review loop's brief is the review: an entry
  // of its own, linked by its loop, saying what needs you or that nothing
  // does; removing it only takes it out of the queue.
  it("lists review briefs with what they ask, links them by loop and removes them from the queue", async () => {
    mocks.briefs = [
      { kind: "brief", task_id: "T-9", tour_id: "", loop_id: "rl-9", brief_id: "rb-9", name: "", title: "Ship the brief queue", status: "brief", summary: "PR #484: 2 things need you", unreviewed: 0, brief_count: 2, updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T11:00:00Z" },
      { kind: "brief", task_id: "T-8", tour_id: "", loop_id: "rl-8", brief_id: "rb-8", name: "", title: "Quiet change", status: "brief", summary: "PR #480: nothing needs you", unreviewed: 0, brief_count: 0, nothing_needed: true, loop_state: "closed", updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T01:00:00Z" },
    ]
    renderPage()
    expect(screen.getByRole("link", { name: /Ship the brief queue/ }).getAttribute("href")).toBe("/review/brief/rl-9")
    expect(screen.getByText("2 things need you")).toBeTruthy()
    expect(screen.getByText("PR #484: 2 things need you")).toBeTruthy()
    expect(screen.getByText("Nothing needs you")).toBeTruthy()
    expect(screen.getByText("loop closed")).toBeTruthy()
    expect(screen.getAllByText("Review brief")).toHaveLength(2)

    fireEvent.click(screen.getByRole("checkbox", { name: "Select Quiet change" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Review auth flow" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove selected" }))
    expect(screen.getByText(/briefs only leave the queue/)).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Remove 2 reviews" }))
    await waitFor(() => expect(mocks.bulkRemoveReviewBriefs).toHaveBeenCalledWith("http://legato.test", ["rl-8"]))
    expect(mocks.bulkDeleteReviews).toHaveBeenCalledWith("http://legato.test", ["rt-task-1"])
  })

  it("says which briefs stayed because their review loop waits on them", async () => {
    mocks.bulkRemoveReviewBriefs.mockResolvedValue(0)
    mocks.briefs = [
      { kind: "brief", task_id: "T-9", tour_id: "", loop_id: "rl-9", brief_id: "rb-9", name: "", title: "Ship the brief queue", status: "brief", summary: "PR #484: 2 things need you", unreviewed: 0, brief_count: 2, updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T11:00:00Z" },
      { kind: "brief", task_id: "T-8", tour_id: "", loop_id: "rl-8", brief_id: "rb-8", name: "", title: "Quiet change", status: "brief", summary: "PR #480: nothing needs you", unreviewed: 0, brief_count: 0, nothing_needed: true, loop_state: "closed", updated_at: "2026-07-17T09:00:00Z", activity_at: "2026-07-17T01:00:00Z" },
    ]
    renderPage()
    expect(screen.getByRole("link", { name: /Ship the brief queue/ }).getAttribute("href")).toBe("/review/brief/rl-9")
    expect(screen.getByText("2 things need you")).toBeTruthy()
    expect(screen.getByText("PR #484: 2 things need you")).toBeTruthy()
    expect(screen.getByText("Nothing needs you")).toBeTruthy()
    expect(screen.getByText("loop closed")).toBeTruthy()
    expect(screen.getAllByText("Review brief")).toHaveLength(2)

    fireEvent.click(screen.getByRole("checkbox", { name: "Select Quiet change" }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Review auth flow" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove selected" }))
    expect(screen.getByText(/briefs only leave the queue/)).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Remove 2 reviews" }))
    expect(await screen.findByText(/1 brief stays: its review loop waits/)).toBeTruthy()
    expect(mocks.bulkDeleteReviews).toHaveBeenCalledWith("http://legato.test", ["rt-task-1"])
  })
})
