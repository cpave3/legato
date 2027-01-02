import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MissionItemPage } from "../MissionItemPage"
import items from "../../lib/__tests__/fixtures/mission-items.json"
import { invalidationsFor } from "../../lib/querySync"
import type { WorkItemView } from "../../lib/workItem"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

const at = Date.parse("2026-11-30T05:21:10Z")
const fixture = items as unknown as Record<string, WorkItemView>
const of = (key: string, over: Partial<WorkItemView> = {}): WorkItemView => ({ ...fixture[key], ...over })
// An item with nothing but what is given.
const bare = (over: Partial<WorkItemView>): WorkItemView => of("ST-5", { stall: undefined, lifecycle: undefined, prs: [], agents: [], attention: [], history: [], conditions: [], unblocks: { count: 0, items: [] },
  facts: { card: { key: "ST-5", column: "Doing" } }, ...over })

type Served = WorkItemView | { status: number; error: string }
let served: Record<string, Served>
let usage: unknown
let agents: unknown[]
let writes: [string, string, unknown][]
let onWrite: () => { status: number; body: unknown }
let client: QueryClient

const answer = (status: number, body: unknown) => ({ ok: status < 400, status, json: () => Promise.resolve(body) })

function open(taskId: string, view: Served) {
  served = { ...served, [taskId]: view }
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/mission/${taskId}`]}><Routes>
    <Route path="/mission" element={<h1>Mission Control</h1>} /><Route path="/mission/:taskId" element={<MissionItemPage />} />
  </Routes></MemoryRouter></QueryClientProvider>)
}

// told is a push of the engine's write, as the web UI hears it.
async function told(taskIds: string[]) {
  await act(async () => {
    for (const { queryKey, exact } of invalidationsFor({ type: "work_items_changed", task_ids: taskIds, revision: 8 } as Parameters<typeof invalidationsFor>[0], "")) {
      await client.invalidateQueries({ queryKey, exact })
    }
    await new Promise((resolve) => setTimeout(resolve, 5))
  })
}

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(at)
  served = {}
  writes = []
  usage = { totals: { requests: 0 }, rows: [] }
  agents = []
  onWrite = () => ({ status: 200, body: { status: "ok" } })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    if (init?.method) {
      writes.push([init.method, path, init.body ? JSON.parse(init.body as string) : undefined])
      const { status, body } = onWrite()
      return Promise.resolve(answer(status, body))
    }
    if (path.startsWith("/api/report/usage")) return Promise.resolve(answer(200, usage))
    if (path.replace("?shells=1", "") === "/api/agents") return Promise.resolve(answer(200, agents))
    const view = served[decodeURIComponent(path.replace("/api/work-items/", ""))]
    if (!view) return Promise.resolve(answer(404, { error: "no such work item" }))
    return Promise.resolve("error" in view ? answer(view.status, { error: view.error }) : answer(200, view))
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  apiFetch.mockReset()
})

const region = (name: string | RegExp) => screen.getByRole("region", { name })
const rowsOf = (name: string | RegExp) => within(region(name)).getAllByRole("listitem").map((row) => row.textContent)

describe("Go to agent", () => {
  const agent = (task_id: string, status: string) => ({ id: 1, task_id, task_title: "Work", status, activity: "working" })

  it("is in the header while the card's main agent runs, and leads to it", async () => {
    agents = [agent("ST-5_reviewer", "running"), agent("ST-5", "running")]
    open("ST-5", bare({ task_id: "ST-5" }))
    const link = await screen.findByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=ST-5")
    expect(link.closest("header")).not.toBeNull()
  })

  it("stays as a disabled Agent ended once the agent has ended", async () => {
    agents = [agent("ST-5", "dead")]
    open("ST-5", bare({ task_id: "ST-5" }))
    expect(await screen.findByRole("button", { name: "Agent ended" })).toBeDisabled()
    expect(screen.queryByRole("link", { name: "Go to agent" })).toBeNull()
  })
})

describe("an item with a decision", () => {
  it("leads with its sentence, the facts behind it and its three choices, one primary", async () => {
    open("PROP-629", of("PROP-629"))
    const head = await screen.findByRole("region", { name: /The review stopped/ })
    expect(within(head).getByText(/Pass 5: The range fix stands/)).toBeInTheDocument()
    expect(within(head).getByText("Approvals on #2144–#2149, #2203 stand.")).toBeInTheDocument()
    const choices = within(head).getAllByRole("button")
    expect(choices.map((choice) => choice.textContent)).toEqual(["Run another pass", "Message the author", "End the review", "Park…"])
    expect(choices.filter((choice) => choice.className.split(" ").includes("bg-lw-accent"))).toHaveLength(1)
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Mission")
    expect(screen.getAllByRole("heading", { level: 2 })[0]).toHaveTextContent("Advanced editor inspector")
    const band = within(screen.getByRole("heading", { level: 2, name: /^Advanced editor inspector/ }).closest("[data-item-heading]")!)
    expect(band.getByRole("link", { name: "All work items" })).toHaveAttribute("href", "/mission")
    expect(band.getByText("autopilot-dev/autopilot")).toBeInTheDocument()
    expect(band.getByText("Needs you")).toBeInTheDocument()
    expect(band.getByText("for 4h")).toBeInTheDocument()
  })

  it("draws the five passes in order, and its stages with what is ahead", async () => {
    open("PROP-629", of("PROP-629"))
    const passes = (await screen.findByRole("region", { name: "Review loop" }))
    expect(within(passes).getAllByRole("listitem").map((row) => row.textContent!.match(/Pass \d/)![0])).toEqual(["Pass 5", "Pass 4", "Pass 3", "Pass 2", "Pass 1"])
    expect(within(passes).getAllByRole("listitem")[2]).toHaveTextContent("Approved · Approved #2203 at 2ec787d.")
    const stages = within(region("Lifecycle")).getAllByRole("listitem")
    expect(stages.map((stage) => stage.firstElementChild!.textContent)).toEqual(["Done: Built", "Done: Review passes 1–3", "Now: Re-entry, passes 4–5", "Ahead: Brief and ready", "Ahead: Merge"])
    expect(stages[4]).toHaveTextContent("waits for #2149 to merge (PROP-608)")
    expect(stages[2]).toHaveAttribute("aria-current", "step")
  })

  it("names an open loop for what it is, before those that ended", async () => {
    const item = of("PROP-629")
    const [loop] = item.facts!.loops!
    open("PROP-629", { ...item, facts: { ...item.facts!, loops: [{ ...loop, id: "older" }, { ...loop, id: "newer" }, { ...loop, id: "ended", open: false, outcome: "approved" }] } })
    await screen.findAllByRole("region", { name: "Review loop" })
    const titles = screen.getAllByRole("region", { name: /review loop$/i }).map((each) => each.querySelector("h2")!.textContent)
    expect(titles).toEqual(["Review loop", "Review loop", "Earlier review loop"])
  })

  it("has every thread of it", async () => {
    open("PROP-629", of("PROP-629"))
    expect((await screen.findByRole("region", { name: "Pull requests and CI" })).textContent).toContain("GitHub read 42s ago")
    expect(rowsOf("Pull requests and CI")).toEqual([
      "#2203Match the inspector to the prototypeBlocked: needs a required reviewWaits for #2149 to merge",
      "#2204Listing price range and commission rateBlocked: needs a required review",
      "6 PRs of PROP-608, in the same reviewApproved"])
    expect(rowsOf("Agents")).toEqual(["AuthorPROP-629 Claude Codeidle 1h", expect.stringMatching(/^ReviewerClaude Code · 4 beforeended /)])
    expect(rowsOf("Workflow runs")).toEqual([expect.stringMatching(/^Ticket to merged pull request · step: .*(Waiting|Running)/), expect.stringMatching(/^Review loop · step: WatchStuck$/)])
    expect(rowsOf("Links").join()).toMatch(/FreesPROP-608.*Merges after.*PROP-608.*#2149 to merge/)
    expect(rowsOf("Attention")).toEqual(["Review stopped before pass 6open 4h"])
    expect(within(region("Review brief")).getByText("Written once the review approves")).toBeInTheDocument()
    expect(within(region("Card")).getByRole("link", { name: "Open card" })).toHaveAttribute("href", "/board?highlight_task=PROP-629")
    expect(rowsOf("State history")[1]).toContain("Needs your review → In review: #2204 joined the stack · workflow changed")
    const why = screen.getByText("Why this state").closest("details")!
    expect(why).not.toHaveAttribute("open")
    expect(why).toHaveTextContent("Its review stopped and goes on only as the operator chooses. stuck_loop")
    expect(within(why).getByText("Waits for #2149 to merge: #2203 is stacked on it")).toBeInTheDocument()
  })

  it("says a pull request's own read where it is not the section's", async () => {
    const [first, second] = fixture["PROP-629"].prs
    open("PROP-629", of("PROP-629", { prs: [first, { ...second, status: { ...second.status, read_at: "2026-11-30T05:12:10Z" } }] }))
    await screen.findByRole("region", { name: "Pull requests and CI" })
    expect(rowsOf("Pull requests and CI")[1]).toContain("read 9m ago")
  })

  it("shows the other decisions beneath, and one last known only to check", async () => {
    const review = { id: "review:a/b#7", kind: "review", verb: "Review #7", target: "https://github.com/a/b/pull/7", reason: "#7 waits only for a required review" }
    const { unmount } = open("PROP-629", of("PROP-629", { also: [review] }))
    const also = within(await screen.findByRole("list", { name: "Also yours to decide" }))
    expect(also.getByRole("link", { name: "Review #7, in a new tab" })).toHaveAttribute("href", "https://github.com/a/b/pull/7")
    unmount()
    client.clear()
    open("LEG-731", of("LEG-731", { behind: ["github"], decision: { ...fixture["LEG-731"].decision!, last_known: true }, sources: [{ name: "agents" }, { name: "github", read_at: "2026-11-30T04:57:00Z", behind: true }] }))
    const head = await screen.findByRole("region", { name: /#511 is ready/ })
    expect(within(head).getAllByRole("button").map((button) => button.textContent)).toEqual(["Check #511", "Park…"])
    expect(within(head).queryByRole("link")).toBeNull()
    expect(head).toHaveTextContent(/As last known at/)
    expect(screen.getByRole("status")).toHaveTextContent("GitHub was last read at")
  })

  it("leads to GitHub for a merge, with what it rests on", async () => {
    open("LEG-731", of("LEG-731"))
    const merge = await screen.findByRole("link", { name: "Merge #511, in a new tab" })
    expect(merge).toHaveAttribute("href", "https://github.com/cpave3/legato/pull/511")
    expect(screen.getByRole("list", { name: "What it rests on" })).toHaveTextContent(/GitHub: Ready to merge.*Its review approved this head\./)
    expect(screen.getAllByRole("link", { name: "CE-8" })[0]).toHaveAttribute("href", "/mission/CE-8")
  })

  it("clears a declared wait for a choice of a loop of conditions", async () => {
    open("CE-8", of("CE-8", { state: "needs_decision", lane: "needs_you", conditions: [{ id: 9, predicate: "closed", target: "X", label: "X to close", source: "operator" }],
      decision: { id: "cycle:CE-8", kind: "cycle", verb: "Break the loop", target: "/board?highlight_task=CE-8", reason: "Break the loop: A, B", choices: [{ id: "clear_condition:9", label: "Stop waiting for X to close" }] } }))
    onWrite = () => ({ status: 200, body: { decision: {} } })
    fireEvent.click(await screen.findByRole("button", { name: "Stop waiting for X to close" }))
    fireEvent.click(await screen.findByRole("button", { name: "Clear it" }))
    await waitFor(() => expect(writes).toEqual([["POST", "/api/work-items/CE-8/act", expect.objectContaining({ decision: "cycle:CE-8", check: true })], ["DELETE", "/api/work-items/CE-8/conditions/9", undefined]]))
  })
})

describe("the review brief", () => {
  it("is the current one, whichever comes last", async () => {
    const view = structuredClone(of("PROP-629"))
    const brief = (id: string, over: object) => ({ id, loop_id: `rl-${id}`, revision: 1, state: "ready", ...over })
    view.facts!.briefs = [brief("new", { current: true, pending: 2 }), brief("old", { state: "stale" })]
    open("PROP-629", view)
    const section = await screen.findByRole("region", { name: "Review brief" })
    expect(within(section).getAllByRole("link", { name: "Open brief" }).map((link) => link.getAttribute("href"))).toEqual(["/review/brief/rl-new"])
    expect(section).toHaveTextContent("Ready · 2 to work through")
  })
})

describe("a two-card stack loop", () => {
  it("is on the page of the card that shares it, which waits for the other's decision", async () => {
    open("PROP-608", of("PROP-608"))
    expect(await screen.findByText(/shared with/)).toHaveTextContent("shared with PROP-629")
    expect(within(region("Review loop")).getAllByRole("listitem")).toHaveLength(5)
    expect(rowsOf("Pull requests and CI")).toContain("2 PRs of PROP-629, in the same review1 approved")
    expect(within(region("Where it stands")).getByRole("link", { name: "Open PROP-629" })).toHaveAttribute("href", "/mission/PROP-629")
  })
})

describe("an item by its state", () => {
  it("blocked: what it waits for, whose that is, and who says so", async () => {
    open("CE-8", of("CE-8"))
    expect(await screen.findByRole("region", { name: "Where it stands" })).toHaveTextContent("Nothing of this work can go on yet.Waits for LEG-730 to run here")
    expect(screen.getByRole("link", { name: "Open LEG-730" })).toHaveAttribute("href", "/mission/LEG-730")
  })

  it("stalled: Nudge, which says why it failed", async () => {
    open("ST-5", of("ST-5"))
    onWrite = () => ({ status: 502, body: { error: "the agent is gone" } })
    fireEvent.click(await screen.findByRole("button", { name: /^Nudge ST-5/ }))
    expect(await screen.findByRole("alert")).toHaveTextContent("the agent is gone")
    expect(writes).toEqual([["POST", "/api/work-items/ST-5/nudge", undefined]])
  })

  it("stalled and healing: the try to come", async () => {
    open("ST-5", of("ST-5", { state: "stalled_healing", stall: { rule: "step_paused", since: "2026-11-30T05:00:00Z", healing: { try: 2, of: 3, next_at: "2026-11-30T05:23:00Z" } } }))
    expect(await screen.findByText(/^Try 2 of 3 at/)).toBeInTheDocument()
  })

  it.each([["done", "done", "This work is done."], ["parked", "", "Nothing of this work is running."]])("%s: says so, links to the card and leaves out what there is nothing of", async (state, lane, says) => {
    open("ST-5", bare({ state, lane: lane as WorkItemView["lane"], reason: "The card is in Done" }))
    const stands = await screen.findByRole("region", { name: "Where it stands" })
    expect(stands).toHaveTextContent(says)
    expect(within(stands).getByRole("link", { name: "Open card" })).toHaveAttribute("href", "/board?highlight_task=ST-5")
    expect(screen.queryAllByRole("region").map((each) => each.getAttribute("aria-label")).filter(Boolean)).toEqual(["Where it stands", "Card", "Review brief", "Cost"])
    expect(within(region("Cost")).getByText("Not measured")).toBeInTheDocument()
    if (state === "done") expect(screen.queryByRole("button", { name: "Add a wait" })).toBeNull()
  })

  it("unknown: says so, and links to the card", async () => {
    open("nobody", { status: 404, error: "no such work item" })
    expect(await screen.findByRole("heading", { name: "Legato has no work item for nobody" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Open card" })).toHaveAttribute("href", "/board?highlight_task=nobody")
  })

  it("away: as its worker says, at its as-of, with nothing to declare", async () => {
    open("ST-5", bare({ state: "building", lane: "moving", rule: "worker:agent_running", reason: "The agent is working", worker: { instance_id: "i-1", name: "vm-1", as_of: "2026-11-30T05:20:00Z" },
      conditions: [{ predicate: "merged", target: "a/b#1", label: "#1 to merge", source: "stack" }] }))
    expect(await screen.findByText(/^on vm-1, as of/)).toBeInTheDocument()
    expect(within(region("Links")).getByText(/as vm-1 says at/)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Add a wait" })).toBeNull()
  })

  it("a state of a newer Legato is drawn in its own words", async () => {
    open("ST-5", bare({ state: "being_audited", lane: "moving", reason: "An audit runs" }))
    expect(await screen.findByText("being audited")).toBeInTheDocument()
    expect(region("Where it stands")).toHaveTextContent("An audit runs")
  })
})

describe("what it cost", () => {
  it("is the figure by its key, with its breakdown", async () => {
    usage = { totals: { requests: 4, tokens: 1_200_000, subscriptions: [{ id: "claude:work", name: "Claude · Work", requests: 4, tokens: 1_200_000,
      windows: [{ meter: "five_hour", label: "5-hour", percent: 18.2 }, { meter: "weekly", label: "weekly", percent: 3.12 }] }] }, rows: [] }
    open("PROP-629", of("PROP-629"))
    const cost = await screen.findByRole("region", { name: "Cost" })
    // The same words the Usage line draws for these totals (LEG-751): tokens, then each share, never dollars.
    expect(await within(cost).findByRole("link", { name: "1.2M tokens, 18% of Claude · Work 5-hour, 3.1% of Claude · Work weekly" }))
      .toHaveAttribute("href", "/reports/usage?task=PROP-629&group=step&range=all")
    expect(cost).not.toHaveTextContent("$")
    expect(apiFetch.mock.calls.map(([, path]) => path)).toContain("/api/report/usage?group_by=step&task=PROP-629")
  })
})

describe("what it waits for", () => {
  it("is declared, and both items' pages are read again", async () => {
    open("CE-8", of("CE-8"))
    fireEvent.click(await screen.findByRole("button", { name: "Add a wait" }))
    const dialog = within(screen.getByRole("dialog"))
    const add = dialog.getByRole("button", { name: "Add the wait" })
    fireEvent.change(dialog.getByLabelText("Pull request"), { target: { value: "#511" } })
    expect(add).toBeDisabled()
    fireEvent.change(dialog.getByLabelText("Why"), { target: { value: "its schema first" } })
    const repo = fixture["CE-8"].repos[0]
    onWrite = () => {
      served["CE-8"] = of("CE-8", { conditions: [...fixture["CE-8"].conditions!, { id: 4, predicate: "merged", target: `${repo}#511`, label: "#511 to merge", source: "operator", reason: "its schema first", of: { task_id: "LEG-731", key: "LEG-731" } }] })
      return { status: 201, body: { id: 4 } }
    }
    fireEvent.click(add)
    expect(await screen.findByRole("button", { name: "Clear the wait for #511 to merge" })).toBeInTheDocument()
    expect(writes).toEqual([["POST", "/api/work-items/CE-8/conditions", { on: `merged:${repo}#511`, reason: "its schema first" }]])
    expect(rowsOf("Links").join()).toContain("declared by you · its schema first")
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("shows live on the other item's page too, declared and cleared", async () => {
    const freed = { task_id: "CE-9", key: "CE-9", title: "Waits", state: "blocked", lane: "blocked", direct: true }
    open("LEG-730", bare({ task_id: "LEG-730", key: "LEG-730", state: "building", lane: "moving" }))
    await screen.findByRole("region", { name: "Where it stands" })
    expect(screen.queryByRole("region", { name: "Links" })).toBeNull()
    served["LEG-730"] = bare({ task_id: "LEG-730", key: "LEG-730", state: "building", lane: "moving", unblocks: { count: 1, items: [freed] } })
    // Only the item that waits was written: the other's page shows it too.
    await told(["CE-9"])
    expect(rowsOf("Links")).toEqual(["FreesCE-9 WaitsBlocked"])
    served["LEG-730"] = bare({ task_id: "LEG-730", key: "LEG-730", state: "building", lane: "moving" })
    await told(["CE-9"])
    expect(screen.queryByRole("region", { name: "Links" })).toBeNull()
  })

  it("says why it was refused, and keeps the dialog", async () => {
    open("CE-8", of("CE-8"))
    onWrite = () => ({ status: 409, body: { error: "it would close a loop: CE-8, LEG-730" } })
    fireEvent.click(await screen.findByRole("button", { name: "Add a wait" }))
    const dialog = within(screen.getByRole("dialog"))
    fireEvent.change(dialog.getByLabelText("Waits for"), { target: { value: "running" } })
    fireEvent.change(dialog.getByLabelText("Card's key"), { target: { value: "LEG-730" } })
    fireEvent.change(dialog.getByLabelText("Why"), { target: { value: "x" } })
    fireEvent.click(dialog.getByRole("button", { name: "Add the wait" }))
    expect(await dialog.findByRole("alert")).toHaveTextContent("it would close a loop")
    expect(writes[0][2]).toEqual({ on: "running:LEG-730", reason: "x" })
  })
})

describe("while its states are late", () => {
  const late = [{ name: "agents", read_at: "2026-11-30T05:00:00Z", behind: true }, { name: "runs", read_at: "2026-11-30T05:00:00Z", behind: true }]

  it("every button is off, those of an open dialog too", async () => {
    const declared = { id: 4, predicate: "merged", target: "a/b#1", label: "#1 to merge", source: "operator" }
    open("PROP-629", of("PROP-629", { conditions: [declared] }))
    fireEvent.click(await screen.findByRole("button", { name: "Clear the wait for #1 to merge" }))
    served["PROP-629"] = of("PROP-629", { conditions: [declared], sources: late })
    await told(["PROP-629"])
    const dialog = within(screen.getByRole("dialog"))
    expect(dialog.getByRole("button", { name: "Clear it" })).toBeDisabled()
    expect(dialog.getByText(/off until Legato works out states again/)).toBeInTheDocument()
    fireEvent.click(dialog.getByRole("button", { name: "Cancel" }))
    for (const name of ["Run another pass", "Message the author", "End the review", "Add a wait"]) expect(screen.getByRole("button", { name })).toBeDisabled()
    expect(screen.getByRole("alert")).toHaveTextContent("Legato stopped working out states")
    expect(writes).toEqual([])
  })

  it("and when Legato no longer answers, over what it last said", async () => {
    open("ST-5", of("ST-5"))
    await screen.findByRole("button", { name: /^Nudge/ })
    served["ST-5"] = { status: 503, error: "work items unavailable" }
    await told(["ST-5"])
    expect(await screen.findByRole("alert")).toHaveTextContent("Legato is not answering.")
    expect(screen.getByRole("button", { name: /^Nudge/ })).toHaveAttribute("aria-disabled", "true")
    fireEvent.click(screen.getByRole("button", { name: /^Nudge/ }))
    expect(writes).toEqual([])
  })
})

describe("on a phone", () => {
  it("the secondary sections are rows that open, each with its summary", async () => {
    open("PROP-629", of("PROP-629"))
    await screen.findByRole("region", { name: "Workflow runs" })
    for (const [title, summary] of [["Card", "Review"], ["Workflow runs", "2"], ["Review brief", "not written yet"], ["Attention", "1 open"], ["Cost", "not measured"], ["State history", "4 changes"]]) {
      const row = within(region(title)).getByRole("button", { name: `${title}${summary}` })
      expect(row).toHaveAttribute("aria-expanded", "false")
      fireEvent.click(row)
      expect(row).toHaveAttribute("aria-expanded", "true")
      expect(document.getElementById(row.getAttribute("aria-controls")!)).not.toHaveClass("hidden")
    }
  })
})
