import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"
import { ReviewBriefPanel } from "../ReviewBriefPanel"
import type { ReviewBrief, ReviewBriefItem, ReviewBriefMessage } from "../../../lib/review"
import { clock } from "../../../lib/briefItems"
import { pull } from "../../../lib/__tests__/fixtures/pullStatuses"

const { setOutcome, post } = vi.hoisted(() => ({ setOutcome: vi.fn(), post: vi.fn() }))
vi.mock("../../../lib/review", () => ({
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

const message = (id: number, itemId: string, author: "user" | "agent", body: string, at: string, extra: Partial<ReviewBriefMessage> = {}): ReviewBriefMessage => ({
  id, kind: author === "user" ? "question" : "answer", author, body, created_at: at, brief_item_id: itemId, item_key: `k-${itemId}`, ...extra,
})

const folded = (title: string) => [...document.querySelectorAll("details")].find((d) => d.querySelector("summary")?.textContent?.includes(title)) as HTMLDetailsElement | undefined

const card = (title: string) => screen.getByRole("article", { name: `Decision made for you: ${title}` })

describe("ReviewBriefPanel", () => {
  beforeEach(() => { setOutcome.mockReset(); post.mockReset() })

  it("leads with why the item needs you and the recommendation, the check and source after", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Closed loops take a brief", { recommendation: "Acknowledge if `main` is fine." })])} />)
    const one = card("Closed loops take a brief")
    expect(within(one).getByText("Why it needs you")).toBeTruthy()
    expect(one.textContent).toContain("Only you know the product's direction.")
    expect(within(one).getByRole("region", { name: "Recommendation" }).textContent).toContain("Acknowledge if main is fine.")
    expect(within(one).getByText("main").tagName).toBe("CODE")
    expect(one.textContent).toContain("Read the triage's answer.")
    expect(one.textContent).toContain("Triage · triage open question 1")
    expect(one.textContent).toContain("Needs you")
  })

  it("keeps the evidence to one line per anchor, its lines opened on demand", () => {
    const long = Array.from({ length: 30 }, (_, i) => `line ${i + 1}`).join("\n")
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One", { anchors: [{ pr: 12, path: "greet.go", start_line: 3, end_line: 32, head_sha: "bbb222", excerpt: long }] })])} />)
    const evidence = within(card("One")).getByRole("region", { name: "Evidence" })
    expect(within(evidence).getByRole("link", { name: "greet.go:3–32" }).getAttribute("href")).toBe("https://github.com/acme/widget/blob/bbb222/greet.go#L3-L32")
    expect(evidence.textContent).toContain("30 lines")
    expect(evidence.textContent).not.toContain("line 1")
    fireEvent.click(within(evidence).getByRole("button", { name: "Show the lines of greet.go:3–32" }))
    expect(evidence.textContent).toContain("line 12")
    expect(evidence.textContent).not.toContain("line 13")
    fireEvent.click(within(evidence).getByRole("button", { name: "Show all 30 lines" }))
    expect(evidence.textContent).toContain("line 30")
  })

  it("says where its pull requests stand now, with the progress", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One"), item("bi-2", "Two", { outcome: "acknowledged" })], { pull_requests: { "12": pull(["running", "review"]) } })} />)
    const region = screen.getByRole("region", { name: "Review brief" })
    expect(region.textContent).toContain("#12 Checks running (E2E) · Blocked: needs a required review")
    expect(within(region).getByRole("list", { name: "Progress" }).textContent).toBe("1 need you0 waiting on the agent1 settled")
  })

  it("says a stale brief was pushed past and takes nothing on its items", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")], { state: "stale" })} />)
    expect(screen.getByText(/Pushed to since this brief was written/)).toBeTruthy()
    expect(within(card("One")).queryByRole("button", { name: /Acknowledge/ })).toBeNull()
  })

  it("acknowledges in one click, with Undo", async () => {
    const one = item("bi-1", "One")
    setOutcome.mockImplementation(async (_b: string, _id: string, itemId: string, outcome: string) =>
      brief([{ ...one, id: itemId, outcome: outcome as ReviewBriefItem["outcome"], outcome_at: outcome ? "2026-12-03T14:25:00Z" : undefined }]))
    const onChanged = vi.fn()
    render(<ReviewBriefPanel baseUrl="http://legato" brief={brief([one])} onChanged={onChanged} />)
    fireEvent.click(within(card("One")).getByRole("button", { name: /Acknowledge/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("http://legato", "rb-1", "bi-1", "acknowledged", ""))
    expect(onChanged).toHaveBeenCalled()
    expect(within(screen.getByRole("region", { name: "Settled" })).getByRole("article").textContent).toContain("Acknowledged at")
    fireEvent.click(within(screen.getByRole("status")).getByRole("button", { name: "Undo" }))
    await waitFor(() => expect(setOutcome).toHaveBeenLastCalledWith("http://legato", "rb-1", "bi-1", "", ""))
    expect(within(screen.getByRole("region", { name: "Needs you" })).getByRole("article")).toBeTruthy()
  })

  it("asks the agent through a composer of its own, and flags through another", async () => {
    const one = item("bi-1", "One")
    setOutcome.mockImplementation(async () => brief([one]))
    render(<ReviewBriefPanel baseUrl="" brief={brief([one])} agent={{ task_id: "LEG-761", state: "working" }} />)
    fireEvent.click(within(card("One")).getByRole("button", { name: /Ask the agent/ }))
    const ask = screen.getByRole("form", { name: "Ask the agent" })
    const send = within(ask).getByRole("button", { name: /Send question/ }) as HTMLButtonElement
    expect(send.disabled).toBe(true)
    fireEvent.change(within(ask).getByLabelText("Your question to LEG-761's agent"), { target: { value: "Why this way?" } })
    fireEvent.click(send)
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("", "rb-1", "bi-1", "asked", "Why this way?"))
    expect(await screen.findByText("Question sent to LEG-761's agent.")).toBeTruthy()

    fireEvent.click(within(card("One")).getByRole("button", { name: /Flag a change/ }))
    const flag = screen.getByRole("form", { name: "Flag a change" })
    fireEvent.change(within(flag).getByLabelText("What should change?"), { target: { value: "Keep the column." } })
    fireEvent.click(within(flag).getByRole("button", { name: /Flag as blocking/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("", "rb-1", "bi-1", "flagged", "Keep the column."))
  })

  it("asks on GitHub when a person wrote the pull request", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")])} askURL="https://github.com/acme/widget/pull/12" />)
    expect(within(card("One")).getByRole("link", { name: /Ask on GitHub/ }).getAttribute("href")).toBe("https://github.com/acme/widget/pull/12")
  })

  it("acts on the focused item from the keyboard and moves to the next", async () => {
    const one = item("bi-1", "One")
    const two = item("bi-2", "Two")
    setOutcome.mockImplementation(async () => brief([{ ...one, outcome: "acknowledged" }, two]))
    render(<ReviewBriefPanel baseUrl="" brief={brief([one, two])} />)
    fireEvent.keyDown(window, { key: "j" })
    await waitFor(() => expect(screen.getByRole("navigation", { name: "Items" }).querySelector('[aria-current="true"]')?.textContent).toBe("Two"))
    fireEvent.keyDown(window, { key: "k" })
    fireEvent.keyDown(window, { key: "a" })
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("", "rb-1", "bi-1", "acknowledged", ""))
    await waitFor(() => expect(screen.getByRole("navigation", { name: "Items" }).querySelector('[aria-current="true"]')?.textContent).toBe("Two"))
    fireEvent.keyDown(window, { key: "f" })
    expect(within(card("Two")).getByRole("form", { name: "Flag a change" })).toBeTruthy()
  })

  it("shows the server's refusal, such as a flag on an ended loop", async () => {
    setOutcome.mockRejectedValue(new Error("the review loop has ended; request a follow-up plan instead"))
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")])} />)
    fireEvent.click(screen.getByRole("button", { name: /Flag a change/ }))
    fireEvent.click(screen.getByRole("button", { name: /Flag as blocking/ }))
    expect(await screen.findByText(/request a follow-up plan instead/)).toBeTruthy()
  })

  it("draws the question and answer as a thread, the answer as Markdown, and earlier exchanges folded", () => {
    const asked = brief([item("bi-1", "One", { outcome: "asked" })], {
      messages: [
        message(1, "bi-1", "user", "Per pull request?", "2026-12-03T14:02:00Z"),
        message(1, "bi-1", "agent", "Per installation.", "2026-12-03T14:04:00Z"),
        message(2, "bi-1", "user", "Why 10 minutes?", "2026-12-03T14:12:00Z"),
        message(2, "bi-1", "agent", "### Why\n\n| Cap | Calls |\n| --- | --- |\n| 10m | 54 |\n\n```go\nconst maxBackoff = 10 * time.Minute\n```", "2026-12-03T14:19:00Z"),
      ],
    })
    render(<ReviewBriefPanel baseUrl="" brief={asked} agent={{ task_id: "LEG-761", state: "idle" }} />)
    const thread = within(card("One")).getByRole("region", { name: "Questions to the agent" })
    expect(card("One").textContent).toContain("Answered, needs you")
    expect(thread.textContent).toContain("Why 10 minutes?")
    expect(thread.textContent).toContain("LEG-761's agent")
    expect(thread.textContent).toContain("New answer")
    expect(within(thread).getByRole("heading", { name: "Why" })).toBeTruthy()
    expect(within(thread).getByRole("table")).toBeTruthy()
    expect(thread.textContent).toContain("const maxBackoff")
    expect(thread.textContent).not.toContain("Per pull request?")
    fireEvent.click(within(thread).getByRole("button", { name: "Show 1 earlier exchange" }))
    expect(thread.textContent).toContain("Per pull request?")
    expect(within(card("One")).getByRole("button", { name: /Ask again/ })).toBeTruthy()
  })

  it("puts a question still unanswered under Waiting on the agent, saying whether it reached the agent", () => {
    const waiting = brief([item("bi-1", "One", { outcome: "asked" }), item("bi-2", "Two", { outcome: "asked" })], {
      messages: [
        message(1, "bi-1", "user", "Why?", "2026-12-02T09:00:00Z", { delivered_at: "2026-12-03T14:21:00Z" }),
        message(2, "bi-2", "user", "And this?", "2026-12-03T14:22:00Z"),
      ],
    })
    render(<ReviewBriefPanel baseUrl="" brief={waiting} agent={{ task_id: "LEG-761", state: "working" }} />)
    const group = screen.getByRole("region", { name: "Waiting on the agent" })
    expect(within(group).getAllByRole("article")).toHaveLength(2)
    // Delivered when the agent started, not when it was asked.
    expect(card("One").textContent).toContain(`Delivered at ${clock("2026-12-03T14:21:00Z")}, and the agent is working on it`)
    expect(card("Two").textContent).toContain("Queued until the agent starts")
  })

  it("keeps a tour's older questions in the thread", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "One")])}
      messages={[{ id: 1, task_id: "T", step_id: "S", kind: "question", author: "user", body: "Old tour question", delivered_at: null, created_at: "2026-12-01T10:00:00Z", brief_item_id: "bi-1" }]} />)
    expect(within(card("One")).getByRole("region", { name: "Questions to the agent" }).textContent).toContain("Old tour question")
  })

  it("draws settled items as one line, opened again by Change", () => {
    const flagged = item("bi-2", "Flagged one", { outcome: "flagged", outcome_note: "Don't retry on 422.", outcome_at: "2026-12-03T14:30:00Z" })
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Open"), flagged])} />)
    const row = card("Flagged one")
    expect(row.textContent).toContain("sent to the agent as a blocking finding · “Don't retry on 422.”")
    expect(within(row).queryByRole("button", { name: /Acknowledge/ })).toBeNull()
    fireEvent.click(within(row).getByRole("button", { name: /Change/ }))
    expect(within(card("Flagged one")).getByRole("button", { name: /Acknowledge/ })).toBeTruthy()
  })

  it("collapses resolved items and takes no action on them", () => {
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Still here"), item("bi-2", "Gone", { change: "resolved" })], { previous_id: "rb-0", revision: 2 })} />)
    const resolved = folded("Resolved since the last brief")!
    expect(resolved.open).toBe(false)
    fireEvent.click(within(within(resolved).getByRole("article", { name: "Decision made for you: Gone" })).getByRole("button", { name: /Details/ }))
    const gone = within(resolved).getByRole("article", { name: "Decision made for you: Gone" })
    expect(within(gone).getByRole("region", { name: "Evidence" })).toBeTruthy()
    expect(within(gone).queryByRole("button", { name: /Acknowledge/ })).toBeNull()
  })

  // A push past the brief closes its outcomes, not what you read on it.
  it("keeps a settled item's answer and evidence readable once the brief is stale", () => {
    const stale = brief([item("bi-1", "Asked and settled", { outcome: "acknowledged" })], {
      state: "stale",
      messages: [message(1, "bi-1", "user", "Why?", "2026-12-03T14:02:00Z"), message(1, "bi-1", "agent", "Because of the watch.", "2026-12-03T14:04:00Z")],
    })
    render(<ReviewBriefPanel baseUrl="" brief={stale} />)
    expect(within(card("Asked and settled")).queryByRole("button", { name: /Change/ })).toBeNull()
    fireEvent.click(within(card("Asked and settled")).getByRole("button", { name: /Details/ }))
    expect(within(card("Asked and settled")).getByRole("region", { name: "Questions to the agent" }).textContent).toContain("Because of the watch.")
    expect(within(card("Asked and settled")).getByRole("region", { name: "Evidence" })).toBeTruthy()
    expect(within(card("Asked and settled")).queryByRole("button", { name: /Acknowledge/ })).toBeNull()
    fireEvent.click(within(card("Asked and settled")).getByRole("button", { name: "Hide details" }))
    expect(within(card("Asked and settled")).queryByRole("region", { name: "Evidence" })).toBeNull()
  })

  // LEG-775: an item acknowledged in an earlier revision whose subject has
  // not moved comes over acknowledged, in a group of its own; reopening it
  // lets you write a new outcome.
  it("groups items resolved in an earlier revision under Already resolved, still open to change", async () => {
    const carried = item("bi-2", "Seen before", { change: "unchanged", outcome: "acknowledged", outcome_note: "fine", carried_revision: 1 })
    setOutcome.mockResolvedValue(brief([item("bi-1", "Still here"), { ...carried, outcome: "flagged", carried_revision: undefined }], { previous_id: "rb-0", revision: 2 }))
    render(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Still here"), carried], { previous_id: "rb-0", revision: 2 })} />)
    const group = folded("Already resolved")!
    expect(group.open).toBe(false)
    const seen = within(group).getByRole("article", { name: "Decision made for you: Seen before" })
    expect(seen.textContent).toContain("Acknowledged in revision 1 · “fine”")
    fireEvent.click(within(seen).getByRole("button", { name: /Reopen/ }))
    fireEvent.click(within(card("Seen before")).getByRole("button", { name: /Flag a change/ }))
    fireEvent.click(within(card("Seen before")).getByRole("button", { name: /Flag as blocking/ }))
    await waitFor(() => expect(setOutcome).toHaveBeenCalledWith("", "rb-1", "bi-2", "flagged", ""))
    await waitFor(() => expect(folded("Already resolved")).toBeUndefined())
  })

  it("says nothing new needs you when every item was resolved before", () => {
    const carried = item("bi-2", "Seen before", { change: "unchanged", outcome: "acknowledged", carried_revision: 1 })
    render(<ReviewBriefPanel baseUrl="" brief={brief([carried], { previous_id: "rb-0", revision: 2 })} />)
    expect(screen.getByText("Nothing new needs you.")).toBeTruthy()
  })

  it("shows what you did with an item before it changed", () => {
    const reopened = item("bi-1", "Moved on", { change: "changed", prior_outcome: "acknowledged", prior_outcome_note: "fine for now", prior_revision: 2 })
    render(<ReviewBriefPanel baseUrl="" brief={brief([reopened], { previous_id: "rb-0", revision: 3 })} />)
    expect(card("Moved on").textContent).toContain("You acknowledged this in revision 2: “fine for now”. It has changed since.")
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
    expect(screen.queryByRole("button", { name: /Post to PR/ })).toBeNull()
    rerender(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Written now")])} />)
    expect(card("Written now")).toBeTruthy()
    rerender(<ReviewBriefPanel baseUrl="" brief={brief([item("bi-1", "Written now", { outcome: "acknowledged" })])} />)
    expect(card("Written now").textContent).toContain("Acknowledged")
  })
})
