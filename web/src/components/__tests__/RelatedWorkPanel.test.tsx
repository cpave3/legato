import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { RelatedWorkPanel } from "../RelatedWorkPanel"
import type { RelatedRun, RelatedWorkItem } from "../../lib/task-activity"
import type { CardDetail } from "../../lib/board-types"
import type { RelatedAgent } from "../../lib/related-agents"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

afterEach(cleanup)

const items: RelatedWorkItem[] = [
  { kind: "review", id: "rt-1", title: "Default review", status: "capturing", href: "/review/rt-1" },
  { kind: "plan", id: "pl-1", title: "Add search", status: "proposed", href: "/plans/pl-1" },
]

const card = {
  id: "AG-10100",
  title: "Complete the Cover section",
  status: "Doing",
  pr_meta: { repo: "acme/site", branch: "cover-blocks", pr_number: 1334, pr_url: "https://github.com/acme/site/pull/1334", state: "OPEN", is_draft: false, review_decision: "APPROVED", check_status: "", status: pull("failing"), comment_count: 12 },
} as unknown as CardDetail

function show(props: Partial<Parameters<typeof RelatedWorkPanel>[0]> = {}) {
  return render(
    <MemoryRouter>
      <RelatedWorkPanel items={items} card={card} cardId="AG-10100" onClose={() => {}} mobile={false} {...props} />
    </MemoryRouter>,
  )
}

describe("RelatedWorkPanel", () => {
  it("lists what is still under way first", () => {
    show()
    const progress = screen.getByRole("group", { name: "In progress" })
    const review = within(progress).getByRole("link", { name: /Default review/ })
    expect(review.getAttribute("href")).toBe("/review/rt-1")
    // Review capture is a quiet line beside the work.
    expect(review.textContent).toContain("Recording changes")
    expect(review.getAttribute("title")).toContain("Moves to Review when the agent finishes")
  })

  it("links the agent's card, its pull request and the rest of its work", () => {
    show()
    const linked = screen.getByRole("group", { name: "Linked" })
    const cardLink = within(linked).getByRole("link", { name: /Card · AG-10100/ })
    expect(cardLink.getAttribute("href")).toBe("/board?highlight_task=AG-10100")
    expect(screen.getByRole("link", { name: /Mission Control/ }).getAttribute("href")).toBe("/mission/AG-10100")
    expect(cardLink.textContent).toContain("Doing")
    expect(cardLink.textContent).toContain("Complete the Cover section")

    const pr = within(linked).getByRole("link", { name: /Pull request · #1334/ })
    expect(pr.getAttribute("href")).toBe("https://github.com/acme/site/pull/1334")
    expect(pr.textContent).toContain("CI failing: go")
    expect(pr.textContent).toContain("12 comments")

    expect(within(linked).getByRole("link", { name: /Add search/ }).getAttribute("href")).toBe("/plans/pl-1")
  })

  it("lists the task's designs with their status and revision, the one waiting for a decision first", () => {
    show({
      items: [
        { kind: "design", id: "dz-new", title: "Checkout", status: "proposed", revision: 2, href: "/designs/dz-new" },
        { kind: "design", id: "dz-done", title: "Cart", status: "completed", revision: 3, href: "/designs/dz-done" },
      ],
    })
    const linked = screen.getByRole("group", { name: "Linked" })
    const proposed = within(linked).getByRole("link", { name: /Checkout/ })
    expect(proposed.getAttribute("href")).toBe("/designs/dz-new")
    expect(proposed.textContent).toContain("Design · r2")
    expect(proposed.textContent).toContain("proposed")
    const completed = within(linked).getByRole("link", { name: /Cart/ })
    expect(completed.getAttribute("href")).toBe("/designs/dz-done")
    expect(completed.textContent).toContain("Design · r3")
    expect(completed.textContent).toContain("completed")
    expect(proposed.compareDocumentPosition(completed) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it("still links the card before its details have loaded, and says where new work will appear", () => {
    show({ items: [], card: null })
    expect(screen.queryByRole("group", { name: "In progress" })).toBeNull()
    expect(screen.getByRole("link", { name: /Card · AG-10100/ }).getAttribute("href")).toBe("/board?highlight_task=AG-10100")
    expect(screen.getByText("Plans, designs, reviews and PRs this agent creates appear here.")).toBeTruthy()
  })

  it("lists a review loop's reviewer with its pass and the loop's state, and opens it while it runs", () => {
    const onOpenAgent = vi.fn()
    const reviewer: RelatedAgent = {
      agent_id: "AG-10100_reviewer", task_id: "AG-10100", slot: "reviewer", title: "Complete the Cover section", role: "reviewer", pass: 2,
      status: "running", activity: "working", loop: { kind: "handoff", task_id: "AG-10100", phase: "reviewing", link: "/board?highlight_task=AG-10100" },
    }
    show({ agents: [reviewer], onOpenAgent })
    const group = screen.getByRole("group", { name: "Agents" })
    const row = within(group).getByRole("button", { name: /Reviewer · pass 2/ })
    expect(row.textContent).toContain("reviewing")
    fireEvent.click(row)
    expect(onOpenAgent).toHaveBeenCalledWith("AG-10100_reviewer")
  })

  it("keeps an ended reviewer as a link to its loop, never selecting it", () => {
    const onOpenAgent = vi.fn()
    const reviewer: RelatedAgent = {
      agent_id: "o7_reviewer", task_id: "o7", slot: "reviewer", title: "Review loop", role: "reviewer", pass: 1,
      status: "ended", loop: { kind: "workflow", task_id: "o7", phase: "waiting_for_author", run_id: "wr-1", link: "/workflows/runs/wr-1" },
    }
    show({ agents: [reviewer], onOpenAgent })
    const group = screen.getByRole("group", { name: "Agents" })
    expect(within(group).queryByRole("button")).toBeNull()
    const row = within(group).getByRole("link", { name: /Reviewer · pass 1/ })
    expect(row.textContent).toContain("waiting for author")
    expect(row.textContent).toContain("ended")
    expect(row.getAttribute("href")).toBe("/workflows/runs/wr-1")
    fireEvent.click(row)
    expect(onOpenAgent).not.toHaveBeenCalled()
  })

  it("lists a reviewer's author, and a linked task with no agent as a link to the board", () => {
    const onOpenAgent = vi.fn()
    const author: RelatedAgent = {
      agent_id: "LEG-423", task_id: "LEG-423", slot: "main", title: "Related sidebar", role: "author", status: "running", activity: "working",
      loop: { kind: "workflow", task_id: "o7ooq1l4", phase: "reviewing", run_id: "wr-9b9973c2af81", link: "/workflows/runs/wr-9b9973c2af81" },
    }
    const linked: RelatedAgent = {
      task_id: "LEG-500", slot: "main", title: "Another card", role: "linked_task", status: "none",
      loop: { kind: "workflow", task_id: "o8", phase: "reviewing", run_id: "wr-2", link: "/workflows/runs/wr-2" },
    }
    show({ agents: [author, linked], onOpenAgent })
    const group = screen.getByRole("group", { name: "Agents" })
    const row = within(group).getByRole("button", { name: /Author/ })
    expect(row.textContent).toContain("Related sidebar")
    expect(row.textContent).toContain("working")
    fireEvent.click(row)
    expect(onOpenAgent).toHaveBeenCalledWith("LEG-423")
    const task = within(group).getByRole("link", { name: /Linked task · LEG-500/ })
    expect(task.getAttribute("href")).toBe("/board?highlight_task=LEG-500")
  })

  describe("workflow runs", () => {
    const steps = (...statuses: string[]) => statuses.map((status, i) => ({ step_id: `s${i}`, title: ["Plan", "Author fixes", "Close"][i] ?? `Step ${i}`, status }))
    let minute = 0
    const run = (id: string, workflow: string, over: Partial<RelatedRun> = {}): RelatedWorkItem => {
      const r: RelatedRun = { id, title: `AG-10100 ${workflow}`, workflow, status: "running", created_at: `2026-12-03 10:${String(minute++).padStart(2, "0")}:00`, steps: steps("succeeded", "waiting"), current_step_id: "s1", ...over }
      return { kind: "workflow_run", id, title: r.title, status: r.status, href: `/workflows/runs/${id}`, run: r }
    }
    // Autopilot fix from Slack → One-off task → Review loop, newest first.
    const chain = () => [
      run("wr-loop", "Review loop", { parent_run_id: "wr-oneoff", parent_step_path: "s1", steps: steps("succeeded", "waiting_agent", "pending") }),
      run("wr-oneoff", "One-off task", { parent_run_id: "wr-slack", parent_step_path: "s1" }),
      run("wr-slack", "Autopilot fix from Slack", { title: "Autopilot fix from Slack" }),
    ]

    it("draws a run and the runs it started as one card with one state, the innermost saying what it does", () => {
      show({ items: chain() })
      const progress = screen.getByRole("group", { name: "In progress" })
      const cards = within(progress).getAllByRole("article")
      expect(cards).toHaveLength(1)
      const work = cards[0]
      expect(work.getAttribute("aria-label")).toBe("Autopilot fix from Slack")
      expect(within(work).getAllByText("Running")).toHaveLength(1)
      expect(work.textContent).toContain("3 runs")
      // Each run inside is named by its workflow and opens its run.
      expect(within(work).getByRole("link", { name: "One-off task" }).getAttribute("href")).toBe("/workflows/runs/wr-oneoff")
      const loop = within(work).getByRole("link", { name: "Review loop, running" })
      expect(loop.getAttribute("href")).toBe("/workflows/runs/wr-loop")
      expect(loop.getAttribute("title")).toBe("AG-10100 Review loop")
      expect(work.textContent).toContain("An agent is working on “Author fixes”")
      expect(within(work).getByRole("img", { name: "Step 2 of 3" })).toBeTruthy()
    })

    it("puts what a run inside asks of the operator on the card, with the way to it", () => {
      const items = chain().map((item) => item.id === "wr-oneoff" ? { ...item, run: { ...item.run!, needs_attention: true, attention_reason: "manual action required: Merge" } } : item)
      show({ items })
      const work = within(screen.getByRole("group", { name: "In progress" })).getByRole("article")
      expect(within(work).getByText("Needs you")).toBeTruthy()
      expect(work.textContent).toContain("“Merge” waits for you to run it")
      expect(within(work).getByRole("link", { name: "Open run" }).getAttribute("href")).toBe("/workflows/runs/wr-oneoff")
    })

    it("folds a run's finished runs into one line that opens", () => {
      show({
        items: [
          run("wr-build", "Build", { parent_run_id: "wr-top" }),
          run("wr-b", "Design first", { parent_run_id: "wr-top", status: "succeeded" }),
          run("wr-a", "Refine the plan", { parent_run_id: "wr-top", status: "succeeded" }),
          run("wr-top", "Ticket to merged PR"),
        ],
      })
      const work = within(screen.getByRole("group", { name: "In progress" })).getByRole("article")
      expect(within(work).queryByRole("link", { name: /Refine the plan/ })).toBeNull()
      const fold = within(work).getByRole("button", { name: /2 finished runs/ })
      expect(fold.getAttribute("aria-expanded")).toBe("false")
      fireEvent.click(fold)
      expect(within(work).getByRole("link", { name: "Refine the plan, done" })).toBeTruthy()
      expect(within(work).getByRole("link", { name: "Design first, done" })).toBeTruthy()
    })

    it("lists a finished piece of work once under Linked, its runs inside on request", () => {
      const done = chain().map((item) => ({ ...item, status: "succeeded", run: { ...item.run!, status: "succeeded", steps: steps("succeeded") } }))
      show({ items: done })
      expect(screen.queryByRole("group", { name: "In progress" })).toBeNull()
      const linked = screen.getByRole("group", { name: "Linked" })
      const row = within(linked).getByRole("link", { name: /Autopilot fix from Slack/ })
      expect(row.getAttribute("href")).toBe("/workflows/runs/wr-slack")
      expect(row.textContent).toContain("Workflow · 3 runs")
      expect(within(linked).queryByRole("link", { name: /Review loop/ })).toBeNull()
      fireEvent.click(within(linked).getByRole("button", { name: "Runs inside" }))
      expect(within(linked).getByRole("link", { name: "Review loop, done" })).toBeTruthy()
    })
  })

  it("closes", () => {
    const onClose = vi.fn()
    show({ onClose })
    fireEvent.click(screen.getByRole("button", { name: "Close related work" }))
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("covers the screen on a phone", () => {
    show({ mobile: true })
    expect(screen.getByRole("dialog", { name: "Related work" })).toBeTruthy()
  })
})
