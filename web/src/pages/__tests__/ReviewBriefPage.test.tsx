import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewBriefPage } from "../ReviewBriefPage"
import type { ReviewBriefEntry, ReviewBriefLayerDiff } from "../../lib/review"

const mocks = vi.hoisted(() => ({
  complete: vi.fn(),
  remove: vi.fn(),
  setOutcome: vi.fn(),
  refresh: vi.fn(),
  diffEnabled: [] as boolean[],
  entry: null as unknown,
  diff: null as unknown,
  diffError: null as string | null,
}))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato.test" }) }))

vi.mock("../../lib/review", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/review")>(),
  completeReviewBrief: mocks.complete,
  bulkRemoveReviewBriefs: mocks.remove,
  setBriefItemOutcome: mocks.setOutcome,
}))

vi.mock("../../hooks/useReview", () => ({
  useReviewBriefEntry: () => ({ data: mocks.entry, loading: false, error: null, refresh: mocks.refresh }),
  useReviewBriefDiff: (_loop: string, _brief: string, enabled: boolean) => {
    mocks.diffEnabled.push(enabled)
    return { data: enabled ? mocks.diff : null, loading: false, error: enabled ? mocks.diffError : null, refresh: vi.fn() }
  },
}))

function entry(extra: Partial<ReviewBriefEntry> = {}): ReviewBriefEntry {
  return {
    loop_id: "rl-1", loop_state: "open", repo: "acme/widget", task_id: "fmbvfq0i", title: "Show briefs without a tour", summary: "PR #484: 1 thing needs you",
    agent_author: true, prs: [{ number: 484, url: "https://github.com/acme/widget/pull/484", head: "bbb222" }], queue_done: false,
    brief: {
      id: "rb-1", loop_id: "rl-1", revision: 1, state: "ready", nothing_needed: false, repo: "acme/widget", heads: { "484": "bbb222" }, count: 1, created_at: "x",
      items: [{ id: "bi-1", key: "k1", kind: "decision", kind_label: "Decision made for you", severity: "high", risk: "high", title: "Closed loops", why_human: "Only you know.",
        check: "Read it.", source: { type: "triage" }, anchors: [], change: "new" }],
      messages: [],
    },
    ...extra,
  }
}

const layers: ReviewBriefLayerDiff[] = [{ pr: 484, title: "Briefs", head: "bbb222", files: [{ old_path: "a.go", new_path: "a.go", status: "modified",
  hunks: [{ header: "@@ -1 +1 @@", anchor: "h1", lines: [{ kind: "add", old_no: 0, new_no: 1, text: "package a" }] }] }] }]

function page() {
  return <MemoryRouter initialEntries={["/review/brief/rl-1"]}>
    <Routes>
      <Route path="/review/brief/:loopId" element={<ReviewBriefPage />} />
      <Route path="/review" element={<p>The queue</p>} />
    </Routes>
  </MemoryRouter>
}

const renderPage = () => render(page())

describe("ReviewBriefPage", () => {
  afterEach(cleanup)
  beforeEach(() => {
    mocks.complete.mockReset().mockResolvedValue(undefined)
    mocks.remove.mockReset().mockResolvedValue(1)
    mocks.setOutcome.mockReset()
    mocks.refresh.mockReset()
    mocks.diffEnabled.length = 0
    mocks.entry = entry()
    mocks.diff = layers
    mocks.diffError = null
  })

  it("opens on the brief with its pull requests and progress, and asks the agent without a tour", async () => {
    mocks.setOutcome.mockResolvedValue(entry().brief)
    mocks.entry = entry({ agent: { task_id: "fmbvfq0i", state: "working" } })
    renderPage()
    expect(screen.getByRole("heading", { name: "Show briefs without a tour" })).toBeTruthy()
    expect(within(screen.getByRole("list", { name: "Pull requests" })).getByRole("link", { name: /#484/ }).getAttribute("href")).toBe("https://github.com/acme/widget/pull/484")
    expect(screen.getByRole("list", { name: "Progress" }).textContent).toBe("1 need you0 waiting on the agent0 settled")
    expect(screen.getByRole("tab", { name: /Brief/ }).textContent).toBe("Brief1 need you")
    expect(screen.getByText("1 open item is acknowledged")).toBeTruthy()
    expect(mocks.diffEnabled.every((enabled) => !enabled)).toBe(true)
    const card = screen.getByRole("article", { name: "Decision made for you: Closed loops" })
    fireEvent.click(within(card).getByRole("button", { name: /Ask the agent/ }))
    fireEvent.change(within(card).getByLabelText("Your question to fmbvfq0i's agent"), { target: { value: "Why?" } })
    fireEvent.click(within(card).getByRole("button", { name: /Send question/ }))
    await waitFor(() => expect(mocks.setOutcome).toHaveBeenCalledWith("http://legato.test", "rb-1", "bi-1", "asked", "Why?"))
  })

  it("centres the brief on the page's column, under the header's band (LEG-869)", () => {
    mocks.entry = entry()
    renderPage()
    const brief = screen.getByRole("region", { name: "Review brief" })
    expect(brief.closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
    expect(screen.getByRole("heading", { level: 2, name: "Show briefs without a tour" }).closest("[data-item-heading]")).toBeTruthy()
  })

  it("asks on GitHub when a person wrote the pull requests", () => {
    mocks.entry = entry({ agent_author: false })
    renderPage()
    expect(screen.getByRole("link", { name: /Ask on GitHub/ }).getAttribute("href")).toBe("https://github.com/acme/widget/pull/484")
  })

  it("shows the loop's changes under Changes with their size, or why they cannot be read", () => {
    renderPage()
    fireEvent.click(screen.getByRole("tab", { name: /Changes/ }))
    expect(screen.getByRole("region", { name: "PR #484 changes" })).toBeTruthy()
    expect(screen.getByText("package a")).toBeTruthy()
    expect(screen.getByRole("tab", { name: /Changes/ }).textContent).toBe("Changes1 PR+1 −0")
    cleanup()
    mocks.diff = null
    mocks.diffError = "the review loop's changes are not on this machine"
    renderPage()
    fireEvent.click(screen.getByRole("tab", { name: /Changes/ }))
    expect(screen.getByText(/not on this machine/)).toBeTruthy()
  })

  it("marks an empty brief and completes it back to the queue", async () => {
    mocks.entry = entry({ summary: "PR #484: nothing needs you", brief: { ...entry().brief, items: [], count: 0, nothing_needed: true } })
    renderPage()
    expect(screen.getByText("Nothing needs you.")).toBeTruthy()
    expect(screen.getByText("Takes the brief out of your queue")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: /Complete/ }))
    await waitFor(() => expect(mocks.complete).toHaveBeenCalledWith("http://legato.test", "rl-1", ""))
    expect(await screen.findByText("The queue")).toBeTruthy()
  })

  it("lists the open items before it acknowledges them, and changes nothing until confirmed", async () => {
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: /Complete/ }))
    const dialog = within(screen.getByRole("dialog"))
    expect(dialog.getByRole("heading", { name: "Complete with 1 open?" })).toBeTruthy()
    expect(dialog.getByRole("list", { name: "Open items" }).textContent).toContain("Closed loops")
    fireEvent.click(dialog.getByRole("button", { name: "Keep reviewing" }))
    expect(mocks.complete).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: /Complete/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Acknowledge 1 and complete" }))
    await waitFor(() => expect(mocks.complete).toHaveBeenCalledWith("http://legato.test", "rl-1", "rb-1"))
    expect(await screen.findByText("The queue")).toBeTruthy()
  })

  it("confirms the brief it asked about, though a newer one arrives meanwhile", async () => {
    const { rerender } = renderPage()
    fireEvent.click(screen.getByRole("button", { name: /Complete/ }))
    const first = entry().brief
    mocks.entry = entry({ brief: { ...first, id: "rb-2", items: [...first.items, { ...first.items[0], id: "bi-2", title: "Unseen" }] } })
    rerender(page())
    expect((await screen.findAllByText("Unseen")).length).toBeGreaterThan(0)
    const dialog = within(screen.getByRole("dialog"))
    expect(dialog.getByRole("heading", { name: "Complete with 1 open?" })).toBeTruthy()
    fireEvent.click(dialog.getByRole("button", { name: "Acknowledge 1 and complete" }))
    await waitFor(() => expect(mocks.complete).toHaveBeenCalledWith("http://legato.test", "rl-1", "rb-1"))
  })

  it("keeps a brief its gate waits on in the queue when Remove takes none out", async () => {
    mocks.remove.mockResolvedValue(0)
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(screen.getByRole("menuitem", { name: /Remove from the queue/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }))
    expect(await screen.findByText(/The review loop waits on this brief's items/)).toBeTruthy()
    expect(screen.queryByText("The queue")).toBeNull()
  })

  it("removes a closed loop's brief from the queue after asking", async () => {
    mocks.entry = entry({ loop_state: "closed" })
    renderPage()
    expect(screen.getByText("Loop closed")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(screen.getByRole("menuitem", { name: /Remove from the queue/ }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }))
    await waitFor(() => expect(mocks.remove).toHaveBeenCalledWith("http://legato.test", ["rl-1"]))
    expect(await screen.findByText("The queue")).toBeTruthy()
  })
})
