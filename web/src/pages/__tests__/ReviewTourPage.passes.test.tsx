import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import { ReviewTourPage } from "../ReviewTourPage"

const { mockFetch, tourState } = vi.hoisted(() => ({
  mockFetch: vi.fn(),
  tourState: { loading: false, error: null as string | null, loaded: true },
}))
vi.stubGlobal("fetch", mockFetch)

vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: vi.fn() } }))
vi.mock("@wiremark/core", () => ({ render: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useVoiceEnabled", () => ({ useVoiceEnabled: () => false }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: () => ({ live: null, ended: null, related: [], loading: false }) }))
vi.mock("../../hooks/useReview", () => {
  const oldSteps = [{ id: "S-old", task_id: "T-1", kind: "chapter", commit_sha: "", title: "Old chapter", narration: "", risk: "", reviewed_at: null, orphaned_at: null }]
  const steps = [
    { id: "S-1", task_id: "T-1", kind: "chapter", commit_sha: "", title: "Retry once", narration: "Retries after a timeout.", risk: "high", reviewed_at: null, orphaned_at: null },
    { id: "S-2", task_id: "T-1", kind: "commit", commit_sha: "abcdef1234567890", title: "Commit: retry", narration: "", risk: "", reviewed_at: null, orphaned_at: "2026-01-02" },
  ]
  const data = {
    tour: { id: "rt-task-1", task_id: "T-1", name: "", status: "ready", base_sha: "base", head_sha: "head", summary: "Retry review" },
    passes: [
      { pass: { id: "rp-1", number: 1, status: "superseded", summary: "", guidance: "" }, steps: oldSteps, messages: [], hunk_notes: [], findings: [], plan_requests: [] },
      {
        pass: { id: "rp-2", number: 2, status: "ready", summary: "", guidance: "Look again at retries" },
        steps, messages: [], hunk_notes: [], plan_requests: [],
        findings: [
          { id: "F-1", pass_id: "rp-2", body: "Handle timeouts", file_path: "src/retry.ts", status: "open" },
          { id: "F-2", pass_id: "rp-2", body: "Old fix", status: "resolved" },
        ],
      },
    ],
    steps: [], messages: [], hunk_notes: [],
  }
  return {
    useReviewTour: () => ({
      data: tourState.loaded ? data : null,
      loading: tourState.loading,
      error: tourState.error,
      refresh: vi.fn(),
    }),
  }
})

afterEach(cleanup)
beforeEach(() => {
  Object.assign(tourState, { loading: false, error: null, loaded: true })
  mockFetch.mockReset()
  mockFetch.mockResolvedValue({ ok: true, json: async () => [] })
})

function renderPage() {
  return render(
    <QueryClientProvider client={createQueryClient()}>
      <MemoryRouter initialEntries={["/review/rt-task-1"]}><Routes><Route path="/review/:tourId" element={<ReviewTourPage />} /></Routes></MemoryRouter>
    </QueryClientProvider>,
  )
}

describe("ReviewTourPage with several passes", () => {
  it("titles the tour by its summary when it has no name", () => {
    renderPage()
    expect(screen.getByRole("heading", { name: "Retry review" })).toBeTruthy()
  })

  it("lists earlier passes' steps apart from the current pass's", () => {
    renderPage()

    const first = screen.getByRole("region", { name: "Pass 1" })
    expect(within(first).getByRole("heading", { name: "Pass 1" })).toBeTruthy()
    expect(within(first).getByText("Superseded")).toBeTruthy()
    expect(within(first).getByText("Old chapter")).toBeTruthy()
    const second = screen.getByRole("region", { name: "Pass 2" })
    expect(second.textContent).toContain("Look again at retries")
    expect(within(second).queryByText("Retry once")).toBeNull()
    expect(screen.getByRole("button", { name: "Step 1: Retry once" }).textContent).toContain("Risk: high")
    expect(screen.queryByRole("button", { name: /Old chapter/ })).toBeNull()
  })

  it("marks a rewritten commit and says so when it is open", async () => {
    renderPage()

    fireEvent.click(screen.getByText("Commits (1)"))
    const commit = screen.getByRole("button", { name: "Commit 1: Commit: retry" })
    expect(commit.textContent).toContain("abcdef12")
    expect(commit.textContent).toContain("Rewritten")
    fireEvent.click(commit)

    expect(await screen.findByText("History rewritten — this step is no longer on the current branch.")).toBeTruthy()
    expect(screen.getByText("abcdef123456")).toBeTruthy()
  })

  it("requests a follow-up plan for the chosen open findings", async () => {
    renderPage()
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1))

    expect(screen.getByRole("checkbox", { name: /Old fix/ })).toBeDisabled()
    const request = screen.getByRole("button", { name: "Request follow-up plan" })
    expect(request).toBeDisabled()
    fireEvent.click(screen.getByRole("checkbox", { name: /Handle timeouts/ }))
    fireEvent.click(request)

    await waitFor(() => expect(mockFetch).toHaveBeenCalledWith(
      "/api/review/tours/rt-task-1/request-plan",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ finding_ids: ["F-1"] }) }),
    ))
    expect((await screen.findByRole("status")).textContent).toContain("Follow-up plan requested")
    expect(screen.getByRole("checkbox", { name: /Handle timeouts/ })).not.toBeChecked()
  })

  it("shows why an action failed", async () => {
    renderPage()
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1))
    mockFetch.mockResolvedValueOnce({ ok: false, statusText: "Conflict", text: async () => "repository is gone" })

    fireEvent.click(screen.getByRole("button", { name: "Sync changes" }))

    expect((await screen.findByText("repository is gone")).closest('[role="alert"]')).toBeTruthy()
    expect(screen.getByRole("button", { name: "Sync changes" })).not.toBeDisabled()
  })

  it("shows why a step's diff could not be read", async () => {
    mockFetch.mockResolvedValueOnce({ ok: false, statusText: "Not Found", text: async () => "step diff unavailable" })
    renderPage()

    expect((await screen.findByText("step diff unavailable")).closest('[role="alert"]')).toBeTruthy()
  })

  it("stays on the tour when completing it fails", async () => {
    renderPage()
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1))
    mockFetch.mockResolvedValueOnce({ ok: false, statusText: "Conflict", text: async () => "steps left to review" })

    fireEvent.click(screen.getByRole("button", { name: "Complete review" }))

    expect(await screen.findByText("steps left to review")).toBeTruthy()
    expect(screen.getByRole("button", { name: "Complete review" })).not.toBeDisabled()
  })

  it("says it is loading, and why a tour could not be read", () => {
    Object.assign(tourState, { loading: true, loaded: false })
    const { unmount } = renderPage()
    expect(screen.getByText("Loading the review")).toBeTruthy()
    unmount()

    Object.assign(tourState, { loading: false, error: "tour not found" })
    renderPage()
    expect(screen.getByRole("alert").textContent).toBe("Could not load the review: tour not found")
  })
})
