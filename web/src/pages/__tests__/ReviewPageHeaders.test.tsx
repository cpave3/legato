import { cleanup, render, screen } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import type { ReviewBriefEntry, ReviewTourView } from "../../lib/review"
import { ReviewBriefPage } from "../ReviewBriefPage"
import { ReviewQueuePage } from "../ReviewQueuePage"
import { ReviewTourPage } from "../ReviewTourPage"

// Every state of the three Review pages starts with the one PageHeader,
// titled as the rail names the page (LEG-858, DESIGN.md § Layout).

const mocks = vi.hoisted(() => ({
  state: { data: null as unknown, loading: false, error: null as string | null },
  goTo: vi.fn(),
}))

vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => [] })))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useVoiceEnabled", () => ({ useVoiceEnabled: () => false }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: mocks.goTo }))
vi.mock("../../hooks/useReview", () => {
  const read = () => ({ ...mocks.state, refresh: async () => {} })
  return {
    useReviewQueue: read,
    useReviewTour: read,
    useReviewBriefEntry: read,
    useReviewBriefDiff: () => ({ data: null, loading: false, error: null, refresh: async () => {} }),
  }
})

const tour: ReviewTourView = {
  tour: { id: "rt-1", task_id: "T-1", name: "Auth review", status: "ready", base_sha: "base", head_sha: "head", summary: "" },
  steps: [{ id: "S-1", task_id: "T-1", kind: "chapter", commit_sha: "", title: "Refresh expired tokens", narration: "", risk: "low", reviewed_at: null, orphaned_at: null }],
  messages: [],
  hunk_notes: [],
} as unknown as ReviewTourView

const brief: ReviewBriefEntry = {
  loop_id: "rl-1", loop_state: "closed", repo: "acme/widget", task_id: "T-2", title: "Show briefs without a tour", summary: "",
  agent_author: true, prs: [{ number: 484, url: "", head: "bbb222" }], queue_done: true,
  brief: { id: "rb-1", loop_id: "rl-1", revision: 1, state: "ready", nothing_needed: true, repo: "acme/widget", heads: {}, count: 0, created_at: "x", items: [], messages: [] },
} as unknown as ReviewBriefEntry

const pages = {
  queue: { path: "/review", route: "/review", element: <ReviewQueuePage />, data: [] as unknown, what: "the queue" },
  tour: { path: "/review/rt-1", route: "/review/:tourId", element: <ReviewTourPage />, data: tour as unknown, what: "the review" },
  brief: { path: "/review/brief/rl-1", route: "/review/brief/:loopId", element: <ReviewBriefPage />, data: brief as unknown, what: "the review brief" },
}

function renderPage(page: keyof typeof pages) {
  const { path, route, element } = pages[page]
  render(<QueryClientProvider client={createQueryClient()}>
    <MemoryRouter initialEntries={[path]}><Routes><Route path={route} element={element} /></Routes></MemoryRouter>
  </QueryClientProvider>)
}

function expectOneTitle() {
  const titles = screen.getAllByRole("heading", { level: 1 })
  expect(titles.map((h) => h.textContent)).toEqual(["Review"])
}

describe("Review pages", () => {
  afterEach(cleanup)
  beforeEach(() => {
    mocks.state = { data: null, loading: false, error: null }
    mocks.goTo.mockReset().mockReturnValue({ live: null, ended: null, related: [], loading: false })
  })

  describe.each(Object.keys(pages) as (keyof typeof pages)[])("%s", (page) => {
    it("has one title, Review, while it loads", () => {
      mocks.state = { data: null, loading: true, error: null }
      renderPage(page)
      expectOneTitle()
      expect(screen.getByRole("status")).toBeTruthy()
    })

    it("has one title, Review, and says what it could not load", () => {
      mocks.state = { data: null, loading: false, error: "not found" }
      renderPage(page)
      expectOneTitle()
      expect(screen.getByRole("alert").textContent).toBe(`Could not load ${pages[page].what}: not found`)
    })

    it("has one title, Review, once loaded", () => {
      mocks.state = { data: pages[page].data, loading: false, error: null }
      renderPage(page)
      expectOneTitle()
    })
  })

  it("names the tour and the brief under the title", () => {
    mocks.state = { data: tour, loading: false, error: null }
    renderPage("tour")
    expect(screen.getByRole("heading", { level: 2, name: "Auth review" })).toBeTruthy()
    cleanup()
    mocks.state = { data: brief, loading: false, error: null }
    renderPage("brief")
    expect(screen.getByRole("heading", { level: 2, name: "Show briefs without a tour" })).toBeTruthy()
    expect(screen.getByText("Loop closed")).toBeTruthy()
    expect(screen.getByText("Out of the queue")).toBeTruthy()
  })

  it("leads the tour's actions with Go to agent, to its task's live agent", () => {
    mocks.goTo.mockReturnValue({ live: { id: 1, task_id: "T-1", task_title: "Auth", status: "running" }, ended: null, related: [], loading: false })
    mocks.state = { data: tour, loading: false, error: null }
    renderPage("tour")
    expect(mocks.goTo).toHaveBeenCalledWith({ taskId: "T-1" })
    const link = screen.getByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=T-1")
    expect(link.closest("[data-review-actions]")!.firstElementChild).toBe(link)
  })

  it("leads the brief's actions with Go to agent, to the author agent its questions go to", () => {
    mocks.goTo.mockReturnValue({ live: { id: 1, task_id: "T-2_author", task_title: "Briefs", status: "running" }, ended: null, related: [], loading: false })
    mocks.state = { data: { ...brief, agent: { task_id: "T-2_author", state: "working" } }, loading: false, error: null }
    renderPage("brief")
    expect(mocks.goTo).toHaveBeenCalledWith({ taskId: "T-2", agentId: "T-2_author" })
    const link = screen.getByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=T-2_author")
    expect(link.compareDocumentPosition(screen.getByRole("button", { name: "More actions" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it("keeps a disabled Agent ended on the brief once its agent has ended", () => {
    mocks.goTo.mockReturnValue({ live: null, ended: { id: 1, task_id: "T-2", task_title: "Briefs", status: "dead" }, related: [], loading: false })
    mocks.state = { data: brief, loading: false, error: null }
    renderPage("brief")
    expect((screen.getByRole("button", { name: "Agent ended" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("says when there is nothing to review, with one way on", () => {
    mocks.state = { data: [], loading: false, error: null }
    renderPage("queue")
    expect(screen.getByRole("heading", { name: "Nothing to review" })).toBeTruthy()
    expect(screen.getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual([["Open Shipping", "/shipping"]])
  })
})
