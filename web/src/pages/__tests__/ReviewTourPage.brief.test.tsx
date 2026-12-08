import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import { ReviewTourPage } from "../ReviewTourPage"

const { mockFetch } = vi.hoisted(() => ({ mockFetch: vi.fn() }))
vi.stubGlobal("fetch", mockFetch)

vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: vi.fn() } }))
vi.mock("@wiremark/core", () => ({ render: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useVoiceEnabled", () => ({ useVoiceEnabled: () => false }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: () => ({ live: null, ended: null, related: [], loading: false }) }))
vi.mock("../../hooks/useReview", () => {
  const steps = [{ id: "S-1", task_id: "T-1", kind: "chapter", commit_sha: "", title: "The new header", narration: "Sticky.", risk: "medium", reviewed_at: null, orphaned_at: null }]
  const brief = {
    id: "rb-1", loop_id: "rl-1", revision: 1, state: "ready", nothing_needed: false, repo: "acme/widget", heads: { "12": "bbb222" }, count: 1, created_at: "x",
    items: [{ id: "bi-1", key: "k", kind: "irreversible", kind_label: "Irreversible or wide", severity: "high", risk: "high", title: "Migration 168",
      why_human: "It cannot be undone once released.", check: "Read the migration.", source: { type: "path_rule", ref: "migration" }, anchors: [], change: "new" }],
  }
  return {
    useReviewTour: () => ({
      data: {
        tour: { id: "rt-task-1", task_id: "T-1", name: "Header review", status: "ready", base_sha: "base", head_sha: "head", summary: "" },
        passes: [{ pass: { id: "rp-1", number: 1, status: "ready", summary: "", guidance: "" }, steps, messages: [], hunk_notes: [], findings: [], plan_requests: [] }],
        steps, messages: [], hunk_notes: [], brief,
      },
      loading: false, error: null, refresh: vi.fn(),
    }),
  }
})

afterEach(cleanup)
beforeEach(() => {
  mockFetch.mockReset()
  mockFetch.mockResolvedValue({ ok: true, json: async () => [] })
})

describe("ReviewTourPage with a review brief", () => {
  it("opens on the brief, with the remaining changes a view away", async () => {
    render(
      <QueryClientProvider client={createQueryClient()}>
        <MemoryRouter initialEntries={["/review/rt-task-1"]}><Routes><Route path="/review/:tourId" element={<ReviewTourPage />} /></Routes></MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByRole("region", { name: "Review brief" })).toBeTruthy()
    expect(screen.getByRole("article", { name: "Irreversible or wide: Migration 168" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "Brief (1)" }).getAttribute("aria-pressed")).toBe("true")
    // The Brief view is a document: the header's row sits on its column (LEG-869).
    const column = () => screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")
    expect(screen.getByRole("region", { name: "Review brief" }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    expect(column()).toBe("list")
    fireEvent.click(screen.getByRole("button", { name: "Remaining changes" }))
    expect(screen.queryByRole("region", { name: "Review brief" })).toBeNull()
    // The diff is a workspace: the header runs the full width again.
    expect(column()).toBe("full")
    expect(await screen.findByRole("button", { name: /Step 1: The new header/ })).toBeTruthy()
  })
})
