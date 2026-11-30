import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { ShippingPage } from "../ShippingPage"
import type { ShippingLoop } from "../../lib/shipping"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

const { apiFetch, refresh, reload, shipping, state } = vi.hoisted(() => ({ apiFetch: vi.fn(), refresh: vi.fn(), reload: vi.fn(), shipping: { loops: [] as unknown[] },
  state: { refreshing: false, refreshErrors: [] as unknown[], updatedAt: 0 } }))

vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useTokenUsage", () => ({ useLoopUsage: (ids: string[]) => ids.includes("rl-1") ? { "rl-1": { key: "rl-1", label: "LEG-7", requests: 4, tokens: 2_500_000, subscriptions: [{ id: "codex", name: "Codex", requests: 4, tokens: 2_500_000, windows: [{ meter: "weekly", label: "weekly", percent: 0.04 }] }] } } : {} }))
vi.mock("../../hooks/useShipping", () => ({ useShipping: () => ({ data: shipping, loading: false, error: null, refresh, reload, githubReadAt: 0, ...state }) }))

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString()

const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "child_run", caller: "ticket-to-merged-pr", caller_title: "LEG-7 to a merged pull request", run_id: "wr-child", step: "steward[0]/watch",
  link: "/workflows/runs/wr-child", task: { id: "LEG-7", title: "Fix login" }, repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", title: "Fix the login form", state: "open", draft: false, status: pull("ready") }],
  phase: "watching", summary: "Stewarding", pass: 1, max_passes: 5, checks: "passing",
  steward: { held: false, last_wake: "pushed", last_wake_at: minutesAgo(5), reentries: 1, max_reentries: 3 },
  author: { task: "LEG-7", title: "Fix login", state: "working" }, reviewer: "codex:high", actions: ["stop_watching", "end"],
  needs_you: false, open: true, ready: true, read_at: minutesAgo(2), ...over,
})

const watching = loop({})
const reviewing = loop({ loop_id: "rl-2", task: { id: "board-2", title: "Add dark mode" }, phase: "reviewing", pass: 2, max_passes: 5, steward: undefined, actions: [], run_id: "wr-2", step: "",
  caller: "review-loop", kind: "run", layers: [
    { number: 21, url: "https://github.com/acme/widget/pull/21", title: "Theme tokens", state: "open", draft: false, status: pull("running") },
    { number: 22, url: "https://github.com/acme/widget/pull/22", title: "Dark palette", state: "open", draft: true, status: pull("draft") },
  ] })
const held = loop({ loop_id: "rl-3", task: { id: "board-3", title: "Retry uploads" }, phase: "held", needs_you: true, actions: ["watch_again", "end"], run_id: "wr-3", step: "steward[0]/watch",
  steward: { held: true, reentries: 0, max_reentries: 3 } })
const failing = loop({ loop_id: "rl-4", task: { id: "board-4", title: "Cache headers" }, needs_you: true, checks: "failing", run_id: "wr-4",
  layers: [{ number: 40, url: "https://github.com/acme/widget/pull/40", state: "open", draft: false, failing_checks: ["go"], status: pull(["failing", "behind"]) }] })
const merged = loop({ loop_id: "rl-5", task: { id: "board-5", title: "Old work" }, phase: "ended", summary: "Merged", outcome: "merged", open: false, actions: [], closed_at: minutesAgo(60) })

function open(loops: ShippingLoop[]) {
  shipping.loops = loops
  render(<MemoryRouter><ShippingPage /></MemoryRouter>)
}
const rowOf = (title: string) => screen.getAllByRole("listitem").find(item => within(item).queryByRole("link", { name: title }))!

afterEach(() => {
  cleanup(); apiFetch.mockReset(); refresh.mockReset(); reload.mockReset()
  state.refreshing = false; state.refreshErrors = []; state.updatedAt = 0
})

describe("the Shipping page", () => {
  it("says a loop waits for its author to come back, and what Legato put right", () => {
    open([loop({ phase: "author_away", ready: false, steward: undefined, author: { task: "LEG-7", state: "stopped" }, author_away: { since: minutesAgo(5), why: "agent LEG-7 has not bound its native endpoint" },
      fixes: [{ at: minutesAgo(4), text: "Resumed the author LEG-7, which had been interrupted" }] })])
    const row = rowOf("Fix login")
    expect(row).toHaveTextContent("Waiting for the author to come back")
    expect(row).not.toHaveTextContent("Needs you")
    expect(row).toHaveTextContent("Away 5m: agent LEG-7 has not bound its native endpoint")
    expect(row).toHaveTextContent("Resumed the author LEG-7, which had been interrupted · 4m ago")
  })

  it("shows each loop's task, pull requests, phase, CI, steward, author and reviewer", () => {
    open([watching, reviewing])
    const row = rowOf("Fix login")
    expect(within(row).getByRole("link", { name: "Fix login" })).toHaveAttribute("href", "/board?highlight_task=LEG-7")
    expect(within(row).getByRole("link", { name: "#12" })).toHaveAttribute("href", "https://github.com/acme/widget/pull/12")
    expect(row).toHaveTextContent("acme/widget")
    // Its author is at work: a push is coming, so it is not ready to merge.
    expect(row).toHaveAttribute("data-status", "agent")
    expect(row).toHaveTextContent("Agent working")
    expect(row).toHaveTextContent("Steward watching")
    expect(row).toHaveTextContent("Ready to merge")
    expect(row).toHaveTextContent("as of 2 min ago")
    expect(row).toHaveTextContent("Last woke: a push · 5m ago")
    expect(row).toHaveTextContent("Author: LEG-7 · working")
    expect(row).toHaveTextContent("Reviewer: codex:high")
    expect(row).toHaveTextContent("ticket-to-merged-pr")
    expect(within(row).getByRole("link", { name: "2.5M tokens · <0.1% of Codex weekly" })).toHaveAttribute("href", "/reports/usage?loop=rl-1&group=execution&range=all")
    expect(within(row).getByRole("link", { name: "Open run" })).toHaveAttribute("href", "/workflows/runs/wr-child")

    // A stack lists every layer, bottom first.
    const stack = rowOf("Add dark mode")
    expect(within(stack).getAllByRole("link", { name: /^#\d+$/ }).map(link => link.textContent)).toEqual(["#21", "#22"])
    expect(stack).toHaveTextContent("In review · pass 2 of 5")
  })

  it("notes a check failing on the base too, which is not the pull request's", () => {
    open([loop({ layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", title: "Fix the login form", state: "open", draft: false, checks_on_base: ["docs"], status: pull("ready", { notes: ["Also failing on main: docs"] }) }] })])
    expect(rowOf("Fix login")).toHaveTextContent("Ready to merge · Also failing on main: docs")
  })

  // Draft until approved (LEG-712): why a pull request could not be turned
  // into a draft.
  it("warns when a pull request could not be turned into a draft", () => {
    open([loop({ phase: "reviewing", steward: undefined, layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, draft_problem: "the author App cannot turn #12 into a draft: Resource not accessible by integration" }] })])
    expect(rowOf("Fix login")).toHaveTextContent("Not a draft: the author App cannot turn #12 into a draft: Resource not accessible by integration")
  })

  it("filters by Needs you, Active and Recently ended, with counts", () => {
    open([watching, reviewing, held, failing, merged])
    const active = screen.getByRole("button", { name: "Active 4" })
    expect(active).toHaveAttribute("aria-pressed", "true")
    expect(screen.queryByRole("link", { name: "Old work" })).toBeNull()

    fireEvent.click(screen.getByRole("button", { name: "Needs you 2" }))
    expect(screen.getAllByRole("listitem")).toHaveLength(2)
    expect(rowOf("Retry uploads")).toHaveTextContent("Needs you · steward held")
    expect(rowOf("Cache headers")).toHaveTextContent("Needs you · CI failing: go")
    expect(rowOf("Cache headers")).toHaveTextContent("CI failing: go · Behind its base")

    fireEvent.click(screen.getByRole("button", { name: "Recently ended 1" }))
    expect(screen.getAllByRole("listitem")).toHaveLength(1)
    expect(rowOf("Old work")).toHaveTextContent("Merged")
    expect(within(rowOf("Old work")).queryByRole("button")).toBeNull()
  })

  it("takes a loop's actions through its waiting step, End only once confirmed", async () => {
    apiFetch.mockResolvedValue(new Response("{}", { status: 200 }))
    open([watching])
    fireEvent.click(screen.getByRole("button", { name: "Stop watching" }))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("", "/api/workflow-runs/wr-child/steps/steward%5B0%5D%2Fwatch/action", expect.objectContaining({ method: "POST", body: JSON.stringify({ action: "stop_watching" }) })))
    await waitFor(() => expect(reload).toHaveBeenCalled())

    apiFetch.mockClear()
    fireEvent.click(screen.getByRole("button", { name: "End" }))
    const dialog = await screen.findByRole("dialog", { name: "End the steward?" })
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }))
    expect(apiFetch).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: "End" }))
    fireEvent.click(within(await screen.findByRole("dialog", { name: "End the steward?" })).getByRole("button", { name: "End" }))
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("", "/api/workflow-runs/wr-child/steps/steward%5B0%5D%2Fwatch/action", expect.objectContaining({ body: JSON.stringify({ action: "end" }) })))
  })

  it("says why an action was refused", async () => {
    apiFetch.mockResolvedValue(new Response("the loop is closed", { status: 409 }))
    open([held])
    fireEvent.click(screen.getByRole("button", { name: "Watch again" }))
    expect(await within(rowOf("Retry uploads")).findByRole("alert")).toHaveTextContent("the loop is closed")
  })

  it("leads each row with its status, ready to merge first and tinted", () => {
    const ready = loop({ loop_id: "rl-9", task: { id: "board-9", title: "Ship it" }, author: { task: "board-9", state: "idle" } })
    open([reviewing, held, watching, ready])
    const rows = screen.getAllByRole("listitem")
    expect(rows.map(row => row.getAttribute("data-status"))).toEqual(["ready", "needs", "agent", "review"])
    expect(rows[0]).toHaveTextContent("Ready to merge")
    expect(rows[0].className).toContain("bg-lw-live-soft")
    expect(screen.getByRole("button", { name: "Ready to merge 1" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Ready to merge 1" }))
    expect(screen.getAllByRole("listitem")).toHaveLength(1)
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
