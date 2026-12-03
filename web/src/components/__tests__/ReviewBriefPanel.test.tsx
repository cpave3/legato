import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewBriefPanel } from "../ReviewBriefPanel"
import type { ReviewBrief, ReviewBriefItem } from "../../lib/review"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

const { setOutcome, post } = vi.hoisted(() => ({ setOutcome: vi.fn(), post: vi.fn() }))
vi.mock("../../lib/review", () => ({
  setBriefItemOutcome: setOutcome,
  postReviewBrief: post,
  reviewBriefMarkdown: vi.fn().mockResolvedValue("## Review brief"),
}))

const item = (id: string, title: string, extra: Partial<ReviewBriefItem> = {}): ReviewBriefItem => ({
  id, key: `k-${id}`, kind: "decision", kind_label: "Decision made for you", severity: "high", risk: "high", title,
  why_human: "Only you know the product's direction.", check: "Read the triage's answer.",
  source: { type: "triage", ref: "triage open question 1" },
  anchors: [{ pr: 12, path: "greet.go", start_line: 3, end_line: 5, head_sha: "bbb222", excerpt: "func greet() {}" }],
  change: "new", ...extra,
})

const brief = (items: ReviewBriefItem[], extra: Partial<ReviewBrief> = {}): ReviewBrief => ({
  id: "rb-1", loop_id: "rl-1", revision: 1, state: "ready", nothing_needed: items.length === 0, repo: "acme/widget",
  heads: { "12": "bbb222" }, items, count: items.length, created_at: "2026-11-29T00:00:00Z", ...extra,
})

describe("ReviewBriefPanel", () => {
  beforeEach(() => { setOutcome.mockReset(); post.mockReset() })

  it("draws each item with its why, check, source and anchored lines", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Closed loops take a brief")])} />)
    const card = screen.getByRole("article", { name: "Decision made for you: Closed loops take a brief" })
    expect(card.textContent).toContain("Only you know the product's direction.")
    expect(card.textContent).toContain("Read the triage's answer.")
    expect(card.textContent).toContain("triage open question 1")
    expect(card.textContent).toContain("func greet() {}")
    expect(within(card).getByRole("link", { name: "greet.go:3–5" }).getAttribute("href")).toBe("https://github.com/acme/widget/blob/bbb222/greet.go#L3-L5")
  })

  it("says where its pull requests stand now", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")], { pull_requests: { "12": pull(["running", "review"]) } })} />)
    expect(screen.getByRole("region", { name: "Review brief" }).textContent).toContain("#12 Checks running (E2E) · Blocked: needs a required review")
  })

  it("says a stale brief was pushed past and takes nothing on its items", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")], { state: "stale" })} />)
    expect(screen.getByText(/Pushed to since this brief was written/)).toBeTruthy()
    expect(screen.getByRole("article", { name: "Decision made for you: One" })).toBeTruthy()
    expect(screen.queryByRole("button")).toBeNull()
  })

  it("acknowledges, asks with the note as the question, and flags through the API", async () => {
    const one = item("bi-1", "One")
    setOutcome.mockImplementation(async (_b: string, _id: string, itemId: string, outcome: string) => brief([{ ...one, id: itemId, outcome } as ReviewBriefItem]))
    const onChanged = vi.fn()
    render(<ReviewBriefPanel baseUrl="http://legato" brief={brief([one])} onChanged={onChanged} />)
    const card = screen.getByRole("article", { name: "Decision made for you: One" })
    expect((within(card).getByRole("button", { name: /Ask/ }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(within(card).getByRole("button", { name: /Acknowledge/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("http://legato", "rb-1", "bi-1", "acknowledged", ""))
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
    const after = screen.getByRole("article", { name: "Decision made for you: One" })
    fireEvent.change(within(after).getByRole("textbox"), { target: { value: "Why this way?" } })
    fireEvent.click(within(after).getByRole("button", { name: /Ask/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("http://legato", "rb-1", "bi-1", "asked", "Why this way?"))
    fireEvent.click(within(screen.getByRole("article", { name: "Decision made for you: One" })).getByRole("button", { name: /Flag change/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("http://legato", "rb-1", "bi-1", "flagged", ""))
    expect(await screen.findByText(/sent it as a blocking finding/)).toBeTruthy()
  })

  it("shows the server's refusal, such as a flag on an ended loop", async () => {
    setOutcome.mockRejectedValue(new Error("the review loop has ended; request a follow-up plan instead"))
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")])} />)
    fireEvent.click(screen.getByRole("button", { name: /Flag change/ }))
    expect(await screen.findByText(/request a follow-up plan instead/)).toBeTruthy()
  })

  it("collapses resolved items and takes no action on them", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Still here"), item("bi-2", "Gone", { change: "resolved" })], { previous_id: "rb-0", revision: 2 })} />)
    const resolved = screen.getByText("Resolved since the last brief (1)").closest("details") as HTMLDetailsElement
    expect(resolved.open).toBe(false)
    const gone = within(resolved).getByRole("article", { name: "Decision made for you: Gone" })
    expect(within(gone).queryByRole("button")).toBeNull()
    expect(screen.getByRole("article", { name: "Decision made for you: Still here" }).textContent).toContain("New")
  })

  // LEG-775: an item acknowledged in an earlier revision whose subject has
  // not moved comes over acknowledged, in a group of its own; changing it
  // writes a new outcome.
  it("groups items resolved in an earlier revision under Already resolved, still open to change", async () => {
    const carried = item("bi-2", "Seen before", { change: "unchanged", outcome: "acknowledged", outcome_note: "fine", carried_revision: 1 })
    setOutcome.mockResolvedValue(brief([item("bi-1", "Still here"), { ...carried, outcome: "flagged", carried_revision: undefined }], { previous_id: "rb-0", revision: 2 }))
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Still here"), carried], { previous_id: "rb-0", revision: 2 })} />)
    const group = screen.getByText("Already resolved (1)").closest("details") as HTMLDetailsElement
    expect(group.open).toBe(false)
    const seen = within(group).getByRole("article", { name: "Decision made for you: Seen before" })
    expect(seen.textContent).toContain("Acknowledged in revision 1")
    expect(within(screen.getByRole("region", { name: "Review brief" })).getAllByRole("article").filter((a) => !group.contains(a)).map((a) => a.getAttribute("aria-label")))
      .toEqual(["Decision made for you: Still here"])
    fireEvent.click(within(seen).getByRole("button", { name: /Flag change/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("", "rb-1", "bi-2", "flagged", ""))
    await waitFor(() => expect(screen.queryByText("Already resolved (1)")).toBeNull())
  })

  it("says nothing new needs you when every item was resolved before", () => {
    const carried = item("bi-2", "Seen before", { change: "unchanged", outcome: "acknowledged", carried_revision: 1 })
    render(<ReviewBriefPanel baseUrl="" brief={brief([carried], { previous_id: "rb-0", revision: 2 })} />)
    expect(screen.getByText("Nothing new needs you.")).toBeTruthy()
    expect(screen.getByText("Already resolved (1)")).toBeTruthy()
  })

  it("shows what you did with an item before it changed", () => {
    const reopened = item("bi-1", "Moved on", { change: "changed", prior_outcome: "acknowledged", prior_outcome_note: "fine for now", prior_revision: 2 })
    render(<ReviewBriefPanel baseUrl="" brief={brief([reopened], { previous_id: "rb-0", revision: 3 })} />)
    expect(screen.getByRole("article", { name: "Decision made for you: Moved on" }).textContent)
      .toContain("You acknowledged this in revision 2: “fine for now”. It has changed since.")
  })

  it("says when nothing needs you, and posts to the PR", async () => {
    post.mockResolvedValue({ posts: [{ pr: 12, comment_id: 7, posted_at: "x" }] })
    render(<ReviewBriefPanel baseUrl="" brief={brief([])} />)
    expect(screen.getByText("Nothing needs you.")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: /Post to PR/ }))
    expect(await screen.findByText("Posted to #12.")).toBeTruthy()
  })

  // The same brief, refreshed by the parent: written since, and an outcome
  // set in another browser. The panel shows what the parent hands down.
  it("follows the parent's refreshed brief of the same ID", () => {
    const { rerender } = render(<ReviewBriefPanel baseUrl="" brief={brief([], { state: "briefing" })} />)
    expect(screen.getByText("The briefer is writing the brief.")).toBeTruthy()
    rerender(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Written now")])} />)
    expect(screen.getByRole("article", { name: "Decision made for you: Written now" })).toBeTruthy()
    rerender(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Written now", { outcome: "acknowledged" })])} />)
    expect(screen.getByRole("article", { name: "Decision made for you: Written now" }).textContent).toContain("Acknowledged")
  })

  it("shows the author's answer beside the item asked about", () => {
    const messages = [
      { id: 1, task_id: "T", step_id: "S", kind: "question" as const, author: "user" as const, body: "Why?", delivered_at: null, created_at: "x", brief_item_id: "bi-1" },
      { id: 2, task_id: "T", step_id: "S", kind: "answer" as const, author: "agent" as const, body: "Because.", delivered_at: null, created_at: "x", brief_item_id: "bi-1" },
    ]
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")])} messages={messages} />)
    const list = within(screen.getByRole("article", { name: "Decision made for you: One" })).getByRole("list", { name: "Questions" })
    expect(list.textContent).toContain("You asked: Why?")
    expect(list.textContent).toContain("The author: Because.")
  })

  // With no tour, the brief keeps its own questions: they follow the item
  // by its key, so an earlier revision's question shows on this one.
  it("shows the brief's own questions beside the item they are about", () => {
    const own = brief([item("bi-9", "One")], {
      messages: [
        { id: 1, kind: "question", author: "user", body: "Why no tour?", created_at: "x", brief_item_id: "bi-9", item_key: "k-bi-1" },
        { id: 1, kind: "answer", author: "agent", body: "Reviews are off.", created_at: "x", brief_item_id: "bi-9", item_key: "k-bi-1" },
      ],
    })
    render(<ReviewBriefPanel baseUrl="" brief={own} messages={[{ id: 1, task_id: "T", step_id: "S", kind: "question", author: "user", body: "Old tour question", delivered_at: null, created_at: "x", brief_item_id: "bi-9" }]} />)
    const list = within(screen.getByRole("article", { name: "Decision made for you: One" })).getByRole("list", { name: "Questions" })
    expect(list.textContent).toContain("You asked: Old tour question")
    expect(list.textContent).toContain("You asked: Why no tour?")
    expect(list.textContent).toContain("The author: Reviews are off.")
  })

  it("says the brief is being written", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([], { state: "briefing" })} />)
    expect(screen.getByText("The briefer is writing the brief.")).toBeTruthy()
    expect(screen.queryByRole("button", { name: /Post to PR/ })).toBeNull()
  })
})
