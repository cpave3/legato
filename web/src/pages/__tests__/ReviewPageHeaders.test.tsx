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
}))

vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => [] })))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useVoiceEnabled", () => ({ useVoiceEnabled: () => false }))
vi.mock("../../hooks/useRunningAgent", () => ({ useRunningAgent: () => ({ agent: null, loading: false }) }))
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
  beforeEach(() => { mocks.state = { data: null, loading: false, error: null } })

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

  it("says when there is nothing to review, with one way on", () => {
    mocks.state = { data: [], loading: false, error: null }
    renderPage("queue")
    expect(screen.getByRole("heading", { name: "Nothing to review" })).toBeTruthy()
    expect(screen.getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual([["Open Shipping", "/shipping"]])
  })
})
