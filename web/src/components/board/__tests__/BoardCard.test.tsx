import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { MemoryRouter } from "react-router-dom"
import { BoardCard } from "../BoardCard"
import type { BoardCard as BoardCardType, PRMetaView } from "../../../lib/board-types"
import type { CardWork } from "../../../lib/card-work-types"
import { stateText } from "../../../lib/mission"
import surfaces from "../../../lib/__tests__/fixtures/work-surfaces.json"
import { leg386, pr as stackPR } from "../../../lib/__tests__/fixtures/prStacks"
import { pull } from "../../../lib/__tests__/fixtures/pullStatuses"

function pr(number: number, overrides: Partial<PRMetaView> = {}): PRMetaView {
  return {
    repo: "acme/app", branch: `branch-${number}`, pr_number: number, pr_url: `https://github.com/acme/app/pull/${number}`,
    state: "OPEN", is_draft: false, review_decision: "", check_status: "", status: pull("ready"), comment_count: 3,
    pinned: false, match_method: "branch", sync_outcome: "linked", sync_error: "",
    ...overrides,
  }
}

function makeCard(overrides: Partial<BoardCardType> = {}): BoardCardType {
  return {
    id: "T-1",
    title: "Test title",
    priority: "High",
    issue_type: "Bug",
    status: "Doing",
    provider: "jira",
    has_warning: false,
    agent_active: true,
    agent_state: "working",
    agent_kind: "claude-code",
    working_seconds: 3661,
    waiting_seconds: 125,
    error_seconds: 0,
    workspace_id: null, workspace_name: "Default",
    workspace_color: "#ff0000",
    pull_requests: [pr(42)],
    ...overrides,
  }
}

function renderCard(card: BoardCardType, props: Partial<Parameters<typeof BoardCard>[0]> = {}) {
  return render(<MemoryRouter><BoardCard card={card} selected={false} column="Doing" showWorkspace={false} onClick={() => {}} {...props} /></MemoryRouter>)
}

function strip() {
  return screen.getByTestId("agent-strip")
}

describe("BoardCard", () => {
  beforeEach(() => localStorage.clear())
  afterEach(cleanup)

  it.each([
    [{ provider: "", id: "f41p6uf0" }, "local · f41p6uf0"],
    [{ provider: "jira", id: "k3x9", remote_id: "AG-7467" }, "Jira · AG-7467"],
    [{ provider: "burnlite", id: "k3x9q2ma", remote_id: "LEG-386" }, "Burnlite · LEG-386"],
    [{ provider: "burnlite-copy", id: "w-1", remote_id: "LEG-374", handoff_from: { main: "erebus", main_task_id: "K7Q2M9XA" } }, "Burnlite · LEG-374 ← erebus"],
  ])("names the source and the ticket's key: %j", (overrides, text) => {
    renderCard(makeCard(overrides as Partial<BoardCardType>))
    expect(within(screen.getByTestId("card-source")).getByText(text)).toBeTruthy()
  })

  it("leaves out a worker's workspace named after its main", () => {
    renderCard(makeCard({ provider: "burnlite-copy", remote_id: "LEG-374", workspace_name: "erebus", handoff_from: { main: "erebus", main_task_id: "K7Q2M9XA" } }), { showWorkspace: true })
    expect(within(screen.getByTestId("card-meta")).queryByText("erebus")).toBeNull()
  })

  it("tags a Burnlite Milestone in the header, not the meta line", () => {
    renderCard(makeCard({ provider: "burnlite", remote_id: "LEG-386", issue_type: "Milestone", priority: "" }))
    expect(within(screen.getByTestId("card-source")).getByText("Milestone")).toBeTruthy()
    expect(screen.queryByTestId("card-meta")).toBeNull()
  })

  it("says what blocks a Burnlite task, its milestone and its labels", () => {
    renderCard(makeCard({ provider: "burnlite", remote_id: "LEG-406", priority: "", issue_type: "Work", blocked_by: ["LEG-405"], milestone: "LEG-404", labels: ["ui", "enhancement"] }))
    const meta = screen.getByTestId("card-meta")
    expect(meta.textContent).toBe("Work·Blocked by LEG-405·LEG-404·ui·enhancement")
    expect(within(meta).getByText("Blocked by LEG-405").className).toContain("text-lw-error")
  })

  it("lets a long title wrap anywhere, and stops it at three lines on a phone", () => {
    renderCard(makeCard({ title: "a-very-long-branch-name-without-any-spaces-at-all" }))
    const title = screen.getByRole("button", { name: /a-very-long/ })
    expect(title.className).toContain("[overflow-wrap:anywhere]")
    expect(title.className).toContain("max-md:line-clamp-3")
  })

  it("says a running agent is working and how long it has worked, its tool only in the tooltip", () => {
    renderCard(makeCard())
    expect(within(strip()).getByText("Working")).toBeTruthy()
    expect(within(strip()).queryByText(/Claude Code/)).toBeNull()
    expect(strip().getAttribute("title")).toBe("Claude Code")
    expect(within(strip()).getByText("1h 1m")).toBeTruthy()
  })

  it.each([
    ["waiting", "Waiting", "2m"],
    ["error", "Error", ""],
    ["background", "Working · background", ""],
    ["mixed", "Agents disagree", ""],
    ["", "Idle", "1h 3m"],
  ])("says what an agent in state %j is doing", (state, label, time) => {
    renderCard(makeCard({ agent_state: state }))
    expect(within(strip()).getByText(label)).toBeTruthy()
    expect(within(strip()).queryByText(/Running|Needs you/)).toBeNull()
    if (time) expect(within(strip()).getByText(time)).toBeTruthy()
  })

  // The fixture items every surface is drawn from, as the API serves them.
  it.each(Object.entries(surfaces.cards))("says the state and the reason of %s as the engine has them", (id, work) => {
    const { container } = renderCard(makeCard({ id, work: work as CardWork }))
    const shown = within(screen.getByTestId("work-strip"))
    expect(shown.getByText(stateText(work as CardWork))).toBeTruthy()
    expect(shown.getByText(work.reason)).toBeTruthy()
    // Its agent's own activity stays.
    expect(within(strip()).getByText("Working")).toBeTruthy()
    const order = Array.from(container.querySelectorAll("[data-testid$='-strip']")).map(each => each.getAttribute("data-testid"))
    expect(order).toEqual(["work-strip", "agent-strip"])
    const decision = (work as CardWork).decision
    expect(shown.queryAllByRole("link").map(link => link.textContent)).toEqual(decision ? [decision.verb] : [])
  })

  it("shows a stuck steward, which no field of the card named", () => {
    renderCard(makeCard({ work: surfaces.cards.steward as CardWork }))
    const work = screen.getByTestId("work-strip")
    expect(work.dataset.lane).toBe("needs_you")
    expect(work.textContent).toContain("The review stopped: the steward ran out of re-entries")
    expect(within(work).getByRole("link", { name: "Decide" }).getAttribute("href")).toBe("/workflows/runs/wr-steward")
    expect((screen.getByText("Test title").closest("[data-card]") as HTMLElement).dataset.edge).toBe("needs")
  })

  it("opens a pull request's decision on GitHub, and one that may not stand to check it", () => {
    const work = surfaces.cards["LEG-731"] as CardWork
    renderCard(makeCard({ work }))
    const merge = screen.getByRole("link", { name: "Merge #511" })
    expect([merge.getAttribute("href"), merge.getAttribute("target")]).toEqual(["https://github.com/cpave3/legato/pull/511", "_blank"])
    cleanup()
    renderCard(makeCard({ work: { ...work, behind: ["github"], decision: { ...work.decision!, last_known: true } } }))
    expect(screen.getByRole("link", { name: "Check #511" })).toBeTruthy()
    expect(screen.getByTestId("work-strip").textContent).toContain("last known")
  })

  it("shows no strip for a parked card, one done before today, or an older server's, whatever the older fields say", () => {
    const needs_you = { items: { question: 1 }, approvals: { count: 1, id: "a", label: "x" }, plans: { count: 1, plan_id: "p" }, slots: [{ slot: "reviewer" }] } as BoardCardType["needs_you"]
    const done = { ...surfaces.cards.done, lane: undefined } as unknown as CardWork
    for (const more of [{ needs_you }, { glance: "needs_you", agent_state: "waiting" }, { work: done }]) {
      renderCard(makeCard(more))
      expect(screen.queryByTestId("work-strip")).toBeNull()
      expect(document.body.textContent).not.toContain("Needs you")
      cleanup()
    }
  })

  it("leaves a slot's agent on its chip, doing what it does", () => {
    renderCard(makeCard({ agent_state: "working", slot_agents: [{ slot: "reviewer", state: "waiting" }] }))
    expect(within(strip()).getByText("reviewer ◇ waiting")).toBeTruthy()
  })

  it("counts those that work of several agents", () => {
    renderCard(makeCard({ agent_state: "mixed", agent_kind: "codex", needs_you: { working_agents: 1 } }))
    expect(within(strip()).getByText("1 working")).toBeTruthy()
    expect(strip().getAttribute("title")).toBe("Codex")
    expect(screen.queryByText("Agents disagree")).toBeNull()
  })

  it("offers to resume an interrupted agent", async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify({ task_id: "T-1", resumed: true })))
    vi.stubGlobal("fetch", fetch)
    renderCard(makeCard({ agent_active: false, agent_state: "", needs_you: { interrupted: { agent_kind: "claude-code", resumable: true } } }))
    const needs = screen.getByTestId("interrupted-strip")
    expect(within(needs).getByText("Interrupted · Claude Code")).toBeTruthy()
    fireEvent.click(within(needs).getByRole("button", { name: "Resume" }))
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit]
    expect(String(url)).toContain("/api/agents/T-1/resume")
    expect(init.method).toBe("POST")
    vi.unstubAllGlobals()
  })

  it("draws the state of the work above what runs", () => {
    const { container } = renderCard(makeCard({ work: surfaces.cards.asks as CardWork, review_ready: true, review_unreviewed: 4, review_tour_id: "tour-1" }))
    const strips = Array.from(container.querySelectorAll("[data-testid$='-strip']")).map(strip => strip.getAttribute("data-testid"))
    expect(strips).toEqual(["work-strip", "review-strip", "agent-strip"])
    expect(within(screen.getByTestId("review-strip")).getByRole("link", { name: "Review" }).getAttribute("href")).toBe("/review/tour-1")
  })

  it("has no agent strip without a running agent, and shows the time agents spent instead", () => {
    renderCard(makeCard({ agent_active: false, agent_state: "", working_seconds: 3600, waiting_seconds: 600 }))
    expect(screen.queryByTestId("agent-strip")).toBeNull()
    expect(screen.getByText("1h 10m")).toBeTruthy()
  })

  it("asks for a review when a ready tour has unreviewed changes, and links to it", () => {
    renderCard(makeCard({ agent_active: false, review_ready: true, review_unreviewed: 5, review_tour_id: "tour-9" }))
    const review = screen.getByTestId("review-strip")
    expect(within(review).getByText("5 changes to review")).toBeTruthy()
    expect(within(review).getByRole("link", { name: "Review" }).getAttribute("href")).toBe("/review/tour-9")
  })

  it("says a ready tour with nothing left is reviewed", () => {
    renderCard(makeCard({ review_ready: true, review_unreviewed: 0 }))
    expect(screen.queryByTestId("review-strip")).toBeNull()
    expect(screen.getByText("Reviewed")).toBeTruthy()
  })

  it("describes the pull request in one line: its linked number, one word for its state and a detail", () => {
    renderCard(makeCard({ pull_requests: [pr(191, { status: pull("review", { read_at: undefined }), comment_count: 2 })] }))
    const line = screen.getByLabelText("Pull request #191")
    expect(line.textContent).toBe("#191Blocked: needs a required review·2 comments")
    expect(within(line).getByRole("link", { name: "#191" }).getAttribute("href")).toBe("https://github.com/acme/app/pull/191")
  })

  it.each([
    [{ state: "MERGED", status: pull("merged") }, "Merged"],
    [{ state: "CLOSED", status: pull("closed") }, "Closed, not merged"],
    [{ is_draft: true, status: pull("draft") }, "Draft"],
    [{ status: pull("running") }, "Checks running (E2E)"],
    [{ comment_count: 0 }, "Ready to merge"],
  ])("words a PR %j as %j, with no button", (overrides, word) => {
    renderCard(makeCard({ pull_requests: [pr(42, overrides)] }))
    const line = screen.getByLabelText("Pull request #42")
    expect(within(line).getByText(word)).toBeTruthy()
    expect(within(line).queryByRole("button")).toBeNull()
    expect(screen.queryByText("ready to merge")).toBeNull()
  })

  it("strikes through a closed PR's number", () => {
    renderCard(makeCard({ pull_requests: [pr(42, { state: "CLOSED" })] }))
    expect(screen.getByRole("link", { name: "#42" }).className).toContain("line-through")
  })

  it("says a failing PR in one line, and claims nothing", () => {
    renderCard(makeCard({ pull_requests: [pr(200, { status: pull("failing"), comment_count: 6 })] }))
    const line = screen.getByLabelText("Pull request #200")
    expect(line.textContent).toContain("CI failing: go·6 comments")
    expect(screen.queryByRole("button", { name: /^Start / })).toBeNull()
    expect(line.textContent).toMatch(/as of /)
  })

  it("folds a stack: its counts, a bar bottom first, the layer that holds the rest and the run that can merge", () => {
    renderCard(makeCard({ pull_requests: leg386() }))
    const stack = screen.getByTestId("pr-stack")
    expect(within(stack).getByText("Stack of 13 PRs")).toBeTruthy()
    expect(within(stack).getByText("2 merged")).toBeTruthy()
    const bar = within(stack).getByRole("img")
    expect(bar.getAttribute("aria-label")).toBe("2 merged, 4 ready to merge, 1 failing, 1 with checks running, 5 waiting on a layer below")
    expect(Array.from(bar.children).map(seg => seg.getAttribute("data-segment"))).toEqual(["merged", "merged", "ready", "ready", "ready", "ready", "failing", "held", "held", "running", "held", "held", "held"])
    expect(within(stack).getByTestId("stack-holder").textContent).toBe("#200CI failing: go·holds back 6 above it")
    expect(stack.textContent).toContain("#196–#199 ready to merge, bottom first")
    expect(screen.queryAllByLabelText(/^Pull request #/)).toEqual([])
  })

  it("opens a stack bottom first on a rail, dashed above the failing layer, and remembers it", () => {
    renderCard(makeCard({ id: "T-open", pull_requests: leg386() }))
    fireEvent.click(screen.getByRole("button", { name: "Show all 13" }))
    const rows = screen.getAllByRole("listitem")
    expect(rows.map(row => row.getAttribute("aria-label"))).toEqual(leg386().map(pr => `Pull request #${pr.pr_number}`))
    expect(within(rows[0]).getByText("Merged")).toBeTruthy()
    expect(within(rows[6]).getByText("CI failing: go")).toBeTruthy()
    expect(within(rows[7]).getByText("Waits on a layer below")).toBeTruthy()
    expect(rows.slice(7).every(row => row.hasAttribute("data-held"))).toBe(true)
    expect(rows.slice(0, 7).some(row => row.hasAttribute("data-held"))).toBe(false)
    expect(within(rows[2]).getByRole("link", { name: "#196" }).getAttribute("href")).toContain("/pull/196")
    expect(screen.getByText("cpave3/legato · main")).toBeTruthy()
    expect(screen.queryByTestId("stack-holder")).toBeNull()
    cleanup()
    renderCard(makeCard({ id: "T-open", pull_requests: leg386() }))
    expect(screen.getByRole("button", { name: "Show less" }).getAttribute("aria-expanded")).toBe("true")
    fireEvent.click(screen.getByRole("button", { name: "Show less" }))
    expect(screen.getByRole("button", { name: "Show all 13" })).toBeTruthy()
  })

  it("groups a stack by repo, indents a fork and strikes through a closed layer", () => {
    renderCard(makeCard({ id: "T-fork", pull_requests: [
      stackPR(10, "merged", "main", { repo: "acme/api" }),
      stackPR(11, "closed", "main", { repo: "acme/api" }),
      stackPR(12, "approved", "b10", { repo: "acme/api" }),
      stackPR(13, "run", "b10", { repo: "acme/api" }),
      stackPR(4, "draft", "main", { repo: "acme/web" }),
    ] }))
    expect(screen.getByText("5 PRs in 2 repos")).toBeTruthy()
    expect(screen.getByText("1 merged · 1 closed")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Show all 5" }))
    expect(screen.getAllByRole("list").map(list => list.getAttribute("aria-label"))).toEqual(["acme/api pull requests", "acme/web pull requests"])
    expect(screen.getByText("acme/web · main")).toBeTruthy()
    const rows = screen.getAllByRole("listitem")
    expect(rows.filter(row => row.hasAttribute("data-fork")).map(row => row.getAttribute("aria-label"))).toEqual(["Pull request #12", "Pull request #13"])
    expect(within(rows[1]).getByRole("link", { name: "#11" }).className).toContain("line-through")
    expect(within(rows[1]).getByText("Closed, not merged")).toBeTruthy()
  })

  it("says a fully merged stack in one line", () => {
    renderCard(makeCard({ pull_requests: [stackPR(1, "merged", "main"), stackPR(2, "merged", "main"), stackPR(3, "merged", "main")] }))
    expect(screen.getByTestId("pr-stack").textContent).toBe("✓Stack of 3 PRs, all merged")
    expect(screen.queryByRole("button", { name: /Show all/ })).toBeNull()
  })

  it("says a stack of drafts is drafts, with no layer that needs you", () => {
    renderCard(makeCard({ pull_requests: [stackPR(1, "draft", "main"), stackPR(2, "draft", "b1"), stackPR(3, "draft", "b2")] }))
    expect(screen.getByText("3 drafts")).toBeTruthy()
    expect(screen.getByText("Drafts. CI passing on all 3.")).toBeTruthy()
    expect(screen.queryByTestId("stack-needs-you")).toBeNull()
  })

  it("omits the pull request lines without one", () => {
    renderCard(makeCard({ pull_requests: undefined }))
    expect(screen.queryByLabelText(/Pull request/)).toBeNull()
  })

  it("lists priority, type, workspace and swarm progress under the title", () => {
    renderCard(makeCard({ swarm_stats: { total: 5, done: 2, in_review: 1, building: 1, queued: 1, rejected: 0 } }), { showWorkspace: true })
    const meta = screen.getByTestId("card-meta")
    for (const text of ["High", "Bug", "Default", "2/5 workers"]) expect(within(meta).getByText(text)).toBeTruthy()
  })

  it("leaves the workspace out when the board shows one workspace", () => {
    renderCard(makeCard())
    expect(screen.queryByText("Default")).toBeNull()
  })

  it("warns when the last push to the provider failed", () => {
    renderCard(makeCard({ has_warning: true }))
    const source = screen.getByTestId("card-source")
    expect(within(source).getByText("Sync failed")).toBeTruthy()
    expect(source.textContent).not.toContain("⚠")
  })

  it("marks the selected card, and gives an imported card a highlight ring it scrolls to", () => {
    const scrollIntoView = vi.fn()
    Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scrollIntoView })
    renderCard(makeCard(), { selected: true, highlighted: true })
    const root = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    expect(root.dataset.selected).toBe("true")
    expect(root.dataset.highlightedTask).toBe("true")
    expect(root.className).toContain("lw-highlight")
    expect(scrollIntoView).toHaveBeenCalledWith({ behavior: "smooth", block: "center", inline: "nearest" })
  })

  it("steps a Done card's title down to secondary ink without fading the card", () => {
    renderCard(makeCard(), { column: "Done" })
    const root = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    expect(root.className).not.toContain("opacity")
    expect(screen.getByRole("button", { name: "Test title" }).className).toContain("text-lw-text-2")
  })

  it("traces the edge only while an agent works, unless animation is off", () => {
    renderCard(makeCard({ agent_state: "working" }))
    const working = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    expect(working.className.split(" ")).toContain("lw-trace")
    // The ring alone says "working": no glow under it (clean-ui V4, LEG-855).
    expect(working.className).not.toContain("lw-trace-working")
    cleanup()
    for (const state of ["", "waiting", "error", "background", "mixed"]) {
      renderCard(makeCard({ agent_state: state }))
      expect((screen.getByText("Test title").closest("[data-card]") as HTMLElement).className).not.toContain("lw-trace")
      cleanup()
    }
    localStorage.setItem("legato:animated-agent-activity", "false")
    renderCard(makeCard())
    expect((screen.getByText("Test title").closest("[data-card]") as HTMLElement).className).not.toContain("lw-trace")
  })

  it.each([
    [{ work: surfaces.cards.asks }, "needs", "border-lw-needs"],
    [{ work: surfaces.cards["ST-5"] }, "error", "border-lw-error"],
    [{ work: surfaces.cards["CE-7"] }, undefined, "border-lw-line"],
    [{ work: surfaces.cards.building }, undefined, "border-lw-line"],
    [{ agent_state: "waiting" }, undefined, "border-lw-line"],
    [{ agent_state: "error" }, undefined, "border-lw-line"],
  ])("gives a card its work's steady edge: case %#", (overrides, edge, border) => {
    renderCard(makeCard(overrides as Partial<BoardCardType>))
    const root = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    expect(root.dataset.edge).toBe(edge)
    expect(root.className).toContain(border)
  })

  it("opens the action menu from its button and from a right click", () => {
    const onActionMenu = vi.fn()
    const onContextMenu = vi.fn()
    renderCard(makeCard(), { onActionMenu, onContextMenu })
    fireEvent.click(screen.getByRole("button", { name: "Open actions for Test title" }))
    expect(onActionMenu).toHaveBeenCalledTimes(1)
    const card = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    const event = new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 120, clientY: 80 })
    card.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(true)
    expect(onContextMenu).toHaveBeenCalledWith({ x: 120, y: 80 })
  })

  it("offers a keyboard primary action without nesting the menu or review link", async () => {
    const user = userEvent.setup()
    const onClick = vi.fn()
    const onDoubleClick = vi.fn()
    const onActionMenu = vi.fn()
    renderCard(makeCard({ review_unreviewed: 1, review_tour_id: "tour" }), { onClick, onDoubleClick, onActionMenu })
    const primary = screen.getByRole("button", { name: "Test title" })
    expect(primary.querySelector("button, a")).toBeNull()
    primary.focus()
    await user.keyboard("{Enter}")
    expect(onDoubleClick).toHaveBeenCalledTimes(1)
    await user.keyboard(" ")
    expect(onClick).toHaveBeenCalledTimes(1)
    await user.click(screen.getByRole("button", { name: "Open actions for Test title" }))
    expect(onActionMenu).toHaveBeenCalledTimes(1)
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it("opens with Enter by a click when there is no double-click action", async () => {
    const user = userEvent.setup()
    const onClick = vi.fn()
    renderCard(makeCard(), { onClick })
    screen.getByRole("button", { name: "Test title" }).focus()
    await user.keyboard("{Enter}")
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it("has no action button or menu without the handlers, and does not cancel a right click", () => {
    renderCard(makeCard())
    expect(screen.queryByRole("button", { name: /Open actions/ })).toBeNull()
    const card = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    const event = new MouseEvent("contextmenu", { bubbles: true, cancelable: true })
    card.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(false)
  })

  it("keeps a selected away card in view, can't be dragged, and keeps clicks on its actions to them", () => {
    const scrollIntoView = vi.fn()
    Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scrollIntoView })
    const onClick = vi.fn()
    const away = { worker_instance_id: "s", worker: "vm-1", handoff_id: "h", worker_task_id: "w", purpose: "make-change", kind: "new-branch", repo: "acme/app", branch: "b", left_column: "Doing", handed_off_at: "2026-11-05T09:00:00Z", state: "working" }
    renderCard(makeCard({ away } as Partial<BoardCardType>), { selected: true, onClick, actions: <button type="button">Recall</button> })
    expect(scrollIntoView).toHaveBeenCalledWith({ block: "nearest" })
    const root = screen.getByText("Test title").closest("[data-card]") as HTMLElement
    expect(root.getAttribute("draggable")).toBe("false")
    expect(screen.getByTestId("away-strip")).toBeTruthy()
    expect(screen.queryByTestId("agent-strip")).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Recall" }))
    expect(onClick).not.toHaveBeenCalled()
  })

  it("names a handed-off task's main and its task in the source's tooltip, and tags a Milestone", () => {
    renderCard(makeCard({ provider: "burnlite", issue_type: "Milestone", handoff_from: { main: "erebus", main_task_id: "K7" } } as Partial<BoardCardType>))
    expect(within(screen.getByTestId("card-source")).getByTitle("erebus · K7")).toBeTruthy()
    expect(within(screen.getByTestId("card-source")).getByText("Milestone")).toBeTruthy()
    expect(screen.getByText("Test title").closest("[data-card]")?.getAttribute("draggable")).toBe("true")
  })

  it("lists nothing under the title when the task has nothing to say", () => {
    renderCard(makeCard({ priority: "", issue_type: "" }))
    expect(screen.queryByTestId("card-meta")).toBeNull()
  })

  it("opens on a double click", () => {
    const onDoubleClick = vi.fn()
    renderCard(makeCard(), { onDoubleClick })
    fireEvent.doubleClick(screen.getByText("Test title"))
    expect(onDoubleClick).toHaveBeenCalledTimes(1)
  })
})

describe("BoardCard in a long column", () => {
  afterEach(cleanup)

  it("keeps its own height, so a column with many cards scrolls instead of squeezing them", () => {
    const { container } = renderCard(makeCard())
    // Columns lay their cards out as a flex column; a card that may shrink is
    // squeezed to a sliver once they no longer fit.
    expect((container.firstElementChild as HTMLElement).className).toMatch(/\bshrink-0\b/)
  })

  it("shows a chip for each running named slot beside the main agent", () => {
    renderCard(makeCard({ slot_agents: [{ slot: "reviewer", state: "working" }] }))
    const strip = screen.getByTestId("agent-strip")
    expect(strip.textContent).toContain("Working")
    expect(within(strip).getByText("reviewer ● working")).toBeTruthy()
  })
})
