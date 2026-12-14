import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ShippingPage } from "../ShippingPage"
import type { ShippingLoop } from "../../lib/shipping"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"
import type { CardWork } from "../../lib/card-work-types"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

const { apiFetch, refresh, reload, shipping, state } = vi.hoisted(() => ({ apiFetch: vi.fn(), refresh: vi.fn(), reload: vi.fn(), shipping: { loops: [] as unknown[] },
  state: { refreshing: false, refreshErrors: [] as unknown[], updatedAt: 0 } }))

vi.mock("../../lib/api", async (original) => ({ ...await original<object>(), apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useTokenUsage", () => ({ useLoopUsage: (ids: string[]) => ids.includes("rl-1") ? { "rl-1": { key: "rl-1", label: "LEG-7", requests: 4, tokens: 2_500_000, subscriptions: [{ id: "codex", name: "Codex", requests: 4, tokens: 2_500_000, windows: [{ meter: "weekly", label: "weekly", percent: 0.04 }] }] } } : {} }))
vi.mock("../../hooks/useShipping", () => ({ useShipping: () => ({ data: shipping, loading: false, error: null, refresh, reload, githubReadAt: 0, ...state }) }))

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString()

const work = (state: string, lane: CardWork["lane"], over: Partial<CardWork> = {}): CardWork => ({ task_id: "LEG-7", key: "LEG-7", state, lane, reason: "", behind: [], as_of: new Date().toISOString(), ...over })
const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "child_run", caller: "ticket-to-merged-pr", caller_title: "LEG-7 to a merged pull request", run_id: "wr-child", step: "steward[0]/watch",
  link: "/workflows/runs/wr-child", task: { id: "LEG-7", title: "Fix login" }, repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", title: "Fix the login form", state: "open", draft: false, status: pull("ready") }],
  phase: "watching", summary: "Stewarding", pass: 1, max_passes: 5, checks: "passing",
  steward: { held: false, last_wake: "pushed", last_wake_at: minutesAgo(5), reentries: 1, max_reentries: 3 },
  author: { task: "LEG-7", title: "Fix login", state: "working" }, reviewer: "codex:high", actions: ["stop_watching", "end"],
  needs_you: false, open: true, ready: false, read_at: minutesAgo(2), work: work("landing", "moving"), ...over,
})

const watching = loop({})
const reviewing = loop({ loop_id: "rl-2", work: work("in_review", "moving", { pass: 2 }), task: { id: "board-2", title: "Add dark mode" }, phase: "reviewing", pass: 2, max_passes: 5, steward: undefined, actions: [], run_id: "wr-2", step: "",
  caller: "review-loop", kind: "run", layers: [
    { number: 21, url: "https://github.com/acme/widget/pull/21", title: "Theme tokens", state: "open", draft: false, status: pull("running") },
    { number: 22, url: "https://github.com/acme/widget/pull/22", title: "Dark palette", state: "open", draft: true, status: pull("draft") },
  ] })
const held = loop({ loop_id: "rl-3", task: { id: "board-3", title: "Retry uploads" }, phase: "held", needs_you: true, work: work("needs_decision", "needs_you", { reason: "The agent asks: which port?" }), actions: ["watch_again", "end"], run_id: "wr-3", step: "steward[0]/watch",
  steward: { held: true, reentries: 0, max_reentries: 3 } })
const failing = loop({ loop_id: "rl-4", task: { id: "board-4", title: "Cache headers" }, checks: "failing", work: work("building", "moving"), run_id: "wr-4",
  layers: [{ number: 40, url: "https://github.com/acme/widget/pull/40", state: "open", draft: false, failing_checks: ["go"], status: pull(["failing", "behind"]) }] })
const merged = loop({ loop_id: "rl-5", task: { id: "board-5", title: "Old work" }, phase: "ended", summary: "Merged", outcome: "merged", open: false, work: undefined, actions: [], closed_at: minutesAgo(60) })

function open(loops: ShippingLoop[]) {
  shipping.loops = loops
  renderWithQueryClient(<MemoryRouter><ShippingPage /></MemoryRouter>)
}
const answer = (status: number, body: string) => apiFetch.mockImplementation((_: string, path: string) => Promise.resolve(new Response(path === "/api/work-items" ? "{}" : body, { status: path === "/api/work-items" ? 503 : status })))
const actions = () => apiFetch.mock.calls.filter(([, path]) => String(path).endsWith("/action"))
// A row of the page; its passes, steps and layers are lists of their own.
const rowOf = (title: string) => [...document.querySelectorAll<HTMLElement>("li[data-place]")].find(item => within(item).queryByRole("link", { name: title }))!

beforeEach(() => answer(200, "{}"))
afterEach(() => {
  cleanup(); apiFetch.mockReset(); refresh.mockReset(); reload.mockReset()
  state.refreshing = false; state.refreshErrors = []; state.updatedAt = 0
})

describe("the Shipping page", () => {
  it("says a loop waits for its author to come back, and what Legato put right", () => {
    open([loop({ phase: "author_away", work: work("in_review", "moving", { pass: 1 }), steward: undefined, author: { task: "LEG-7", state: "stopped" }, author_away: { since: minutesAgo(5), why: "agent LEG-7 has not bound its native endpoint" },
      fixes: [{ at: minutesAgo(4), text: "Resumed the author LEG-7, which had been interrupted" }] })])
    const row = rowOf("Fix login")
    expect(row).toHaveTextContent("Waiting for the author to come back")
    expect(row).not.toHaveTextContent("Needs you")
    expect(row).toHaveTextContent("Away 5m: agent LEG-7 has not bound its native endpoint")
    expect(row).toHaveTextContent("Resumed the author LEG-7, which had been interrupted · 4m ago")
  })

  it("shows each loop's task, pull requests, state, why, passes and the steps left", () => {
    open([watching, reviewing])
    const row = rowOf("Fix login")
    expect(within(row).getByRole("link", { name: "Fix login" })).toHaveAttribute("href", "/board?highlight_task=LEG-7")
    expect(within(row).getByRole("link", { name: "#12" })).toHaveAttribute("href", "https://github.com/acme/widget/pull/12")
    expect(row).toHaveTextContent("acme/widget")
    // Its item's state on Mission Control, beside its own look.
    expect(row).toHaveAttribute("data-place", "moving")
    expect(row).toHaveTextContent("Landing")
    expect(within(row).getByRole("link", { name: "LEG-7 on Mission Control" })).toHaveAttribute("href", "/mission/LEG-7")
    expect(row).toHaveTextContent("Steward watching")
    expect(row).toHaveTextContent("as of 2 min ago")
    expect(within(row).getByRole("list", { name: "Left before ready" })).toHaveTextContent("Review: done")
    expect(within(row).getByRole("link", { name: "Open run" })).toHaveAttribute("href", "/workflows/runs/wr-child")

    // A stack lists every layer in merge order, and whether it can merge.
    const stack = rowOf("Add dark mode")
    expect(stack).toHaveTextContent("Reviewing · pass 2 of 5")
    expect(stack).toHaveTextContent("The reviewer posts what it finds.")
    const layers = within(stack).getByRole("list", { name: "Stack, in merge order" })
    expect(within(layers).getAllByRole("link").map(link => link.textContent)).toEqual(["#21", "#22"])
    expect(layers).toHaveTextContent("Merges first")
    expect(stack).toHaveTextContent("The stack can't merge yet: #21 Checks running (E2E) · #22 Draft")
  })

  it("names the loop's review preset, and marks one that changed between passes", () => {
    open([loop({ preset: "careful", preset_digest: "sha256:two", passes: [{ pass: 1, state: "posted", digest: "sha256:one" }] }),
      loop({ loop_id: "rl-2", task: { id: "board-2", title: "Add dark mode" }, preset: "legato-v1", passes: [{ pass: 1, state: "posted", digest: "sha256:one" }, { pass: 2, state: "reviewing", digest: "sha256:two", preset_changed: { from: "sha256:one" } }] })])
    expect(rowOf("Fix login")).toHaveTextContent("Preset careful")
    expect(rowOf("Fix login")).not.toHaveTextContent("changed since an earlier pass")
    expect(rowOf("Add dark mode")).toHaveTextContent("Preset legato-v1 (changed since an earlier pass)")
  })

  it("notes a check failing on the base too, which is not the pull request's", () => {
    open([loop({ layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", title: "Fix the login form", state: "open", draft: false, checks_on_base: ["docs"], status: pull("ready", { notes: ["Also failing on main: docs"] }) }] })])
    expect(rowOf("Fix login")).toHaveTextContent("Also failing on main: docs")
  })

  it("warns when a pull request could not be turned into a draft", () => {
    open([loop({ phase: "reviewing", steward: undefined, layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, draft_problem: "the author App cannot turn #12 into a draft: Resource not accessible by integration" }] })])
    expect(rowOf("Fix login")).toHaveTextContent("Not a draft: the author App cannot turn #12 into a draft: Resource not accessible by integration")
  })

  it("lists what waits for you, what is ready, what is in progress and what ended, with a count of each", () => {
    const ready = loop({ loop_id: "rl-9", task: { id: "board-9", title: "Ship it" }, ready: true, work: work("ready_to_merge", "needs_you") })
    open([watching, reviewing, held, failing, merged, ready])
    expect(screen.getAllByRole("heading", { level: 2 }).map(heading => heading.textContent)).toEqual(["Waiting for you", "Ready to merge", "In progress", "Merged in the last 7 days"])
    expect(screen.getByRole("link", { name: "1 waits for you" })).toHaveAttribute("href", "#shipping-you")
    expect(screen.getByRole("link", { name: "1 ready to merge" })).toHaveAttribute("href", "#shipping-ready")
    expect(screen.getByRole("link", { name: "3 in progress" })).toHaveAttribute("href", "#shipping-progress")
    expect(screen.getByRole("link", { name: "1 ended this week" })).toHaveAttribute("href", "#shipping-ended")

    const you = within(screen.getByRole("list", { name: "Waiting for you" }))
    expect(you.getByRole("link", { name: "Retry uploads" })).toBeInTheDocument()
    expect(rowOf("Retry uploads")).toHaveTextContent("Waiting for you")
    expect(rowOf("Retry uploads")).toHaveTextContent("The agent asks: which port?")
    expect(within(screen.getByRole("list", { name: "Ready to merge" })).getByRole("link", { name: "Ship it" })).toBeInTheDocument()
    expect(rowOf("Ship it")).toHaveAttribute("data-place", "ready")
    // What fails is said, and needs no one by itself.
    expect(rowOf("Cache headers")).toHaveAttribute("data-place", "moving")
    expect(rowOf("Cache headers")).toHaveTextContent("CI failing")
    expect(rowOf("Cache headers")).toHaveTextContent("The agent is fixing it.")
    expect(rowOf("Old work")).toHaveTextContent("Merged")
    expect(within(rowOf("Old work")).queryByRole("button")).toBeNull()
  })

  it("takes a loop's actions through its waiting step, End only once confirmed", async () => {
    open([watching])
    fireEvent.click(screen.getByRole("button", { name: "Stop watching" }))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("", "/api/workflow-runs/wr-child/steps/steward%5B0%5D%2Fwatch/action", expect.objectContaining({ method: "POST", body: JSON.stringify({ action: "stop_watching" }) })))
    await waitFor(() => expect(reload).toHaveBeenCalled())

    fireEvent.click(screen.getByRole("button", { name: "End" }))
    const dialog = await screen.findByRole("dialog", { name: "End the steward?" })
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }))
    expect(actions()).toHaveLength(1)
    fireEvent.click(screen.getByRole("button", { name: "End" }))
    fireEvent.click(within(await screen.findByRole("dialog", { name: "End the steward?" })).getByRole("button", { name: "End" }))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("", "/api/workflow-runs/wr-child/steps/steward%5B0%5D%2Fwatch/action", expect.objectContaining({ body: JSON.stringify({ action: "end" }) })))
  })

  it("says why an action was refused", async () => {
    answer(409, "the loop is closed")
    open([held])
    fireEvent.click(screen.getByRole("button", { name: "Watch again" }))
    expect(await within(rowOf("Retry uploads")).findByRole("alert")).toHaveTextContent("the loop is closed")
  })

  it("puts a brief first, loudest, with how many things wait, the first of them, and the way in", () => {
    const decision = { id: "brief:rb-1", kind: "brief", verb: "Work through brief", target: "/review/brief/rl-7", reason: "The review waits for you to work through its brief: 5 things", since: minutesAgo(25) }
    const brief = loop({ loop_id: "rl-7", task: { id: "board-7", title: "Group agents by stage" }, phase: "approved", needs_you: true, steward: undefined,
      work: work("needs_decision", "needs_you", { task_id: "board-7", key: "LEG-781", decision }),
      brief: { id: "rb-1", link: "/review/brief/rl-7", pending: 5, items: [{ kind: "decision", severity: "high", title: "Keep the old grouping?" }, { kind: "unverified", title: "The idle group is not tested" }, { kind: "deviation", title: "The sort is in the client" }] } })
    open([held, brief])
    const card = screen.getByRole("listitem", { name: "Brief for Group agents by stage: 5 things" })
    expect(within(screen.getByRole("list", { name: "Waiting for you" })).getAllByRole("listitem", { name: /^Brief/ })[0]).toBe(card)
    expect(card).toHaveTextContent("Waiting for you: brief, 5 things")
    expect(within(card).getByRole("list", { name: "In the brief" })).toHaveTextContent("Decision made for you")
    expect(card).toHaveTextContent("Keep the old grouping?")
    expect(card).toHaveTextContent("2 more in the brief")
    expect(card).toHaveTextContent("After the brief:")
    expect(card).toHaveTextContent("Waiting 25m")
    // The item's decision is the way in; off here, where Legato says no states.
    expect(within(card).getByLabelText("Work through brief: LEG-781")).toBeInTheDocument()
    cleanup()

    // A server that knows no states still links the brief.
    open([{ ...brief, work: undefined }])
    expect(screen.getByRole("link", { name: "Work through brief" })).toHaveAttribute("href", "/review/brief/rl-7")
  })

  it("keeps a decision's own button when a brief waits too but does not lead", () => {
    const decision = { id: "question:ex-1", kind: "question", verb: "Answer", target: "/agents?task=board-7", reason: "The agent asks: which port?", since: minutesAgo(3) }
    open([loop({ loop_id: "rl-7", task: { id: "board-7", title: "Group agents by stage" }, needs_you: true, work: work("needs_decision", "needs_you", { task_id: "board-7", key: "LEG-781", decision }),
      brief: { id: "rb-1", link: "/review/brief/rl-7", pending: 2, items: [{ kind: "decision", title: "Keep the old grouping?" }] } })])
    expect(screen.queryByRole("listitem", { name: /^Brief for/ })).toBeNull()
    const row = rowOf("Group agents by stage")
    expect(row).toHaveTextContent("Waiting for you: question")
    expect(within(row).getByLabelText("Answer: LEG-781")).toBeInTheDocument()
  })

  it("explains a second approval and a step back to draft in the loop's history", () => {
    open([loop({ phase: "watching", pass: 2, layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: true, drafted_by_legato: "2026-11-30T05:01:40Z", status: pull(["draft", "running"], { head: "5e20b3f" }) }],
      passes: [{ pass: 1, state: "posted", verdict: "clean", head: "a71c0d2", started_at: "2026-11-30T05:01:00Z" }, { pass: 2, state: "posted", verdict: "clean", head: "5e20b3f", started_at: "2026-11-30T05:02:00Z" }] })])
    const row = rowOf("Fix login")
    expect(within(row).getByRole("list", { name: "Passes" }).children).toHaveLength(5)
    expect(within(row).queryByRole("list", { name: "History" })).toBeNull()
    fireEvent.click(within(row).getByRole("button", { name: "History" }))
    const history = within(row).getByRole("list", { name: "History" })
    expect(history).toHaveTextContent("Legato made it a draft for review")
    expect(history).toHaveTextContent("The approval was for a71c0d2, so the change is reviewed again.")
    expect(history).toHaveTextContent("Pass 2: approved again")
  })

  it("shows Refresh working, when the list was read, and why GitHub was not read", () => {
    state.updatedAt = Date.now() - 12_000
    state.refreshErrors = [{ repo: "acme/widget", code: "unreachable", message: "GitHub answered 502: Bad Gateway" }]
    open([watching])
    expect(screen.getByText("Updated 12 s ago")).toBeInTheDocument()
    expect(screen.getByRole("alert")).toHaveTextContent("Couldn't reach GitHub for acme/widget: GitHub answered 502: Bad Gateway")
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    expect(refresh).toHaveBeenCalledTimes(1)
    cleanup()

    state.refreshing = true
    open([watching])
    const button = screen.getByRole("button", { name: "Refreshing" })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute("aria-busy", "true")
    expect(screen.getByText("Reading GitHub…")).toBeInTheDocument()
  })

  it("says when nothing is open", () => {
    open([])
    expect(screen.getByText("No review loops are open.")).toBeInTheDocument()
  })
})
