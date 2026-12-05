import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewBriefPage } from "../ReviewBriefPage"
import { ReviewQueuePage } from "../ReviewQueuePage"
import type { ReviewBriefEntry } from "../../lib/review"

// LEG-797: leaving the brief page (Complete, Remove) lands on the real
// review queue, which must settle with one toast. The queue hook hands out
// a new refresh on every call, as the real one did, and stops the test
// once it is called more often than a settled page ever would.

const renderCap = 40

const mocks = vi.hoisted(() => ({
  complete: vi.fn(),
  remove: vi.fn(),
  restore: vi.fn(),
  queueCalls: 0,
}))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato.test" }) }))

vi.mock("../../lib/review", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/review")>(),
  completeReviewBrief: mocks.complete,
  bulkRemoveReviewBriefs: mocks.remove,
  restoreReviewBriefs: mocks.restore,
}))

vi.mock("../../hooks/useReview", () => ({
  useReviewBriefEntry: () => ({ data: entry, loading: false, error: null, refresh: async () => {} }),
  useReviewBriefDiff: () => ({ data: null, loading: false, error: null, refresh: async () => {} }),
  useReviewQueue: () => {
    mocks.queueCalls++
    if (mocks.queueCalls > renderCap) throw new Error(`the review queue rendered more than ${renderCap} times`)
    return { data: [], loading: false, error: null, refresh: async () => {} }
  },
}))

const entry: ReviewBriefEntry = {
  loop_id: "rl-1", loop_state: "open", repo: "acme/widget", task_id: "AG-1", title: "Show briefs without a tour", summary: "PR #484: 2 things need you",
  agent_author: true, prs: [{ number: 484, url: "https://github.com/acme/widget/pull/484", head: "bbb222" }], queue_done: false,
  brief: {
    id: "rb-1", loop_id: "rl-1", revision: 1, state: "ready", nothing_needed: false, repo: "acme/widget", heads: { "484": "bbb222" }, count: 2, created_at: "x",
    items: ["Closed loops", "Retries"].map((title, i) => ({ id: `bi-${i}`, key: `k${i}`, kind: "decision", kind_label: "Decision made for you", severity: "high", risk: "high",
      title, why_human: "Only you know.", check: "Read it.", source: { type: "triage" }, anchors: [], change: "new" })),
    messages: [],
  },
}

// settle lets a page that keeps rendering reach the cap before the count is read.
const settle = () => new Promise((resolve) => setTimeout(resolve, 100))

function renderApp() {
  render(<MemoryRouter initialEntries={["/review/brief/rl-1"]}>
    <Routes>
      <Route path="/review/brief/:loopId" element={<ReviewBriefPage />} />
      <Route path="/review" element={<ReviewQueuePage />} />
    </Routes>
  </MemoryRouter>)
}

describe("leaving the brief page for the review queue", () => {
  afterEach(cleanup)
  beforeEach(() => {
    mocks.complete.mockReset().mockResolvedValue(undefined)
    mocks.remove.mockReset().mockResolvedValue(1)
    mocks.restore.mockReset().mockResolvedValue(1)
    mocks.queueCalls = 0
  })

  it("acknowledges the open items, completes, and shows the queue with one Undo toast", async () => {
    renderApp()
    fireEvent.click(screen.getByRole("button", { name: /Complete/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Acknowledge 2 and complete" }))
    await waitFor(() => expect(mocks.complete).toHaveBeenCalledWith("http://legato.test", "rl-1", "rb-1"))
    expect(await screen.findByRole("heading", { name: "Nothing to review" })).toBeTruthy()
    const toasts = await screen.findAllByRole("status")
    expect(toasts).toHaveLength(1)
    expect(toasts[0].textContent).toContain("AG-1 left your queue. Its loop goes on.")
    fireEvent.click(within(toasts[0]).getByRole("button", { name: "Undo" }))
    await waitFor(() => expect(mocks.restore).toHaveBeenCalledWith("http://legato.test", ["rl-1"]))
    await settle()
    expect(mocks.queueCalls).toBeLessThan(renderCap)
  })

  it("removes the brief and shows the queue with one toast", async () => {
    renderApp()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(screen.getByRole("menuitem", { name: /Remove from the queue/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }))
    await waitFor(() => expect(mocks.remove).toHaveBeenCalledWith("http://legato.test", ["rl-1"]))
    expect(await screen.findByRole("heading", { name: "Nothing to review" })).toBeTruthy()
    expect(await screen.findAllByRole("status")).toHaveLength(1)
    await settle()
    expect(mocks.queueCalls).toBeLessThan(renderCap)
  })
})
