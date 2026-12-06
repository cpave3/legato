import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MissionControlPage } from "../MissionControlPage"
import page1 from "../../lib/__tests__/fixtures/mission.json"
import githubBehind from "../../lib/__tests__/fixtures/mission-github-behind.json"
import type { WorkItem, WorkView } from "../../lib/workItems"
import { getRailStateForTests, resetRailState } from "../../lib/railState"
import { queryKeys } from "../../lib/query"

const { apiFetch, summary } = vi.hoisted(() => ({ apiFetch: vi.fn(), summary: { data: { rail: 1, peer_approvals: 0 } } }))
vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useNavigationSummary", () => ({ useNavigationSummary: () => summary }))
vi.mock("../../components/WorkflowTaskInput", () => ({
  WorkflowTaskInput: ({ label, value, onChange }: { label: string; value: string; onChange: (value: string) => void }) =>
    <input aria-label={label} value={value} onChange={(event) => onChange(event.target.value)} />,
}))

const main = page1 as unknown as WorkView
const behind = githubBehind as unknown as WorkView
const at = Date.parse("2026-11-30T05:21:10Z")
const ago = (minutes: number) => new Date(at - minutes * 60_000).toISOString()
const item = (key: string, over: Partial<WorkItem> = {}): WorkItem => ({ task_id: `t-${key}`, key, title: `Work ${key}`, state: "building", lane: "moving", rule: "agent_running", reason: "An agent works",
  last_progress_at: ago(2), unblocks: { count: 0, items: [] }, behind: [], as_of: main.as_of!, ...over })
const decided = (key: string, over: Partial<WorkItem> = {}) => item(key, { state: "ready_to_merge", lane: "needs_you", decision: { id: key, kind: "merge", verb: "Merge #7", target: "https://github.com/acme/widget/pull/7", reason: "#7 is ready to merge", since: ago(18) }, ...over })

function viewOf(items: WorkItem[], over: Partial<WorkView> = {}): WorkView {
  const ids = items.filter((each) => each.lane === "needs_you").map((each) => each.task_id)
  return { ...main, items, blocked: [], untied: [], parked: 0, parked_started: 0, needs_you: { min: ids.length, max: ids.length, certain: true, items: ids, may_need_you: [] }, lanes: {}, ...over }
}

let client: QueryClient
let served: WorkView | Error | "never"

function answer(status: number, body: unknown) {
  return { ok: status < 400, status, json: () => Promise.resolve(body), text: () => Promise.resolve(JSON.stringify(body)) }
}

function open(view: WorkView | Error | "never") {
  served = view
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    if (init?.method === "POST") return Promise.resolve(answer(200, {}))
    if (path !== "/api/work-items") return Promise.resolve(answer(404, {}))
    if (served === "never") return new Promise(() => {})
    if (served instanceof Error) return Promise.resolve(answer(503, { error: served.message }))
    return Promise.resolve(answer(200, served))
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><MemoryRouter><MissionControlPage /></MemoryRouter></QueryClientProvider>)
}

async function serve(view: WorkView | Error) {
  served = view
  await act(async () => {
    await client.invalidateQueries({ queryKey: queryKeys.workItems("") })
    await new Promise((resolve) => setTimeout(resolve, 5))
  })
}

const region = (name: string) => screen.getByRole("region", { name })
const lanes = () => within(screen.getByRole("navigation", { name: "Lanes" }))
const strip = () => Object.fromEntries(["Needs you", "Stalled", "Blocked", "Moving", "Done today"].map((label) => [label, lanes().getByText(label).previousElementSibling!.textContent]))
const posts = () => apiFetch.mock.calls.filter(([, , init]) => init?.method === "POST").map(([, path, init]) => [path, init.body])

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(at)
  resetRailState()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  apiFetch.mockReset()
})

describe("page 1 of the design", () => {
  it("draws the lanes, whose counts are their rows", async () => {
    open(main)
    await screen.findByRole("heading", { level: 2, name: "Needs you" })
    expect(strip()).toEqual({ "Needs you": "4", Stalled: "2", Blocked: "3", Moving: "0", "Done today": "0" })
    expect(lanes().getByRole("link", { name: /Stalled/ })).toHaveAttribute("href", "#mission-stalled")
    expect(within(region("Stalled")).getAllByRole("listitem")).toHaveLength(2)
    expect(within(region("Blocked")).getAllByRole("link")).toHaveLength(3)
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Mission")
  })

  it("ranks Needs you in an ordered list, each row with one button", async () => {
    open(main)
    const rows = within(await screen.findByRole("region", { name: "Needs you" })).getAllByRole("listitem")
    expect(rows).toHaveLength(4)
    expect(rows[0].closest("ol")).not.toBeNull()
    expect(rows[0]).toHaveTextContent("1LEG-731Make the timing-dependent Go tests deterministic")
    expect(rows[0]).toHaveTextContent("Unblocks 2LEG-730CE-8")
    expect(rows[2]).toHaveTextContent("Unblocks nothing else")
    const merge = within(rows[0]).getByRole("link", { name: /^Merge #511: LEG-731/ })
    expect(merge).toHaveAttribute("href", "https://github.com/cpave3/legato/pull/511")
    expect(merge).toHaveAttribute("target", "_blank")
    expect(within(rows[1]).getByRole("button", { name: "Decide: PROP-629" })).toBeEnabled()
    expect(within(rows[1]).getAllByRole("button")).toHaveLength(1)
    expect(within(rows[0]).getByRole("link", { name: /Make the timing/ })).toHaveAttribute("href", "/mission/LEG-731")
  })

  // LEG-788: a brief is the most common thing that waits for the operator,
  // and says so as loudly here as on Shipping.
  it("sets a brief apart, with the way into it", async () => {
    const brief = item("LEG-781", { state: "needs_decision", lane: "needs_you", decision: { id: "brief:rb-1", kind: "brief", verb: "Work through brief", target: "/review/brief/rl-7",
      reason: "The review waits for you to work through its brief: 7 things", since: ago(25) } })
    open(viewOf([brief, decided("LEG-1")]))
    const rows = within(await screen.findByRole("region", { name: "Needs you" })).getAllByRole("listitem")
    const row = rows.find((each) => within(each).queryByText("LEG-781"))!
    expect(row).toHaveAttribute("data-decision", "brief")
    expect(within(row).getByText("Brief")).toBeInTheDocument()
    expect(row).toHaveTextContent("The review waits for you to work through its brief: 7 things")
    expect(within(row).getByRole("link", { name: "Work through brief: LEG-781" })).toHaveAttribute("href", "/review/brief/rl-7")
    expect(rows.find((each) => each !== row)).not.toHaveAttribute("data-decision", "brief")
  })

  it("says what heals itself and what needs a nudge, and nudges", async () => {
    open(main)
    const rows = within(await screen.findByRole("region", { name: "Stalled" })).getAllByRole("listitem")
    expect(rows[0]).toHaveTextContent("ST-5")
    expect(rows[0]).toHaveTextContent("Needs a nudge")
    expect(rows[1]).toHaveTextContent(/CE-7.*Healing itself.*try \d of 3 at \d\d:\d\d/)
    expect(within(rows[1]).queryByRole("button")).toBeNull()
    const button = within(rows[0]).getByRole("button", { name: /^Nudge ST-5/ })
    button.focus()
    fireEvent.click(button)
    expect(button).toHaveAttribute("aria-disabled", "true")
    expect(button).not.toBeDisabled()
    await waitFor(() => expect(posts()).toEqual([["/api/work-items/ST-5/nudge", undefined]]))
    await serve({ ...main, items: main.items.map((each) => each.key === "ST-5" ? { ...each, stall: { ...each.stall!, nudge: { ...each.stall!.nudge!, offered: false, again_at: ago(-15) } } } : each) })
    const again = screen.getByRole("button", { name: /^Nudge ST-5/ })
    expect(again.parentElement).toHaveTextContent(/Nudged, again at \d\d:36/)
    fireEvent.click(again)
    expect(posts()).toHaveLength(1)
  })

  it("says why a nudge was refused", async () => {
    open(main)
    const row = within(await screen.findByRole("region", { name: "Stalled" })).getAllByRole("listitem")[0]
    apiFetch.mockResolvedValue(answer(409, { error: "it moved meanwhile" }))
    fireEvent.click(within(row).getByRole("button", { name: /^Nudge/ }))
    expect(await within(row).findByRole("alert")).toHaveTextContent("it moved meanwhile")
  })

  it("groups the blocked by what clears them, through-items beneath", async () => {
    open(main)
    const groups = within(await screen.findByRole("region", { name: "Blocked" }))
    expect(groups.getByText("#511 to merge").closest("div")).toHaveTextContent("Needs youLEG-731: #511 to mergeunblocks 2")
    expect(groups.getByText("CE-8").closest("li")).toHaveTextContent("Waits for LEG-730 to run here")
  })

  it("counts the parked cards, and ties what is tied to no work to a card", async () => {
    open(main)
    const parked = await screen.findByRole("link", { name: "7 cards in Doing or Review with nothing running" })
    expect(parked).toHaveAttribute("href", "/board")
    expect(parked.parentElement).toBe(screen.getByRole("region", { name: "Not tied to any work" }).parentElement)
    const untied = within(region("Not tied to any work"))
    expect(untied.getAllByRole("listitem")).toHaveLength(2)
    for (const [name, path, body] of [
      ["Choose a card for Run wr-9", "/api/work-items/LEG-1/threads", { kind: "run", thread_id: "wr-9" }],
      ["Choose a card for Pull request cpave3/legato#505", "/api/tasks/LEG-1/link-pr", { owner: "cpave3", repo: "legato", pr_number: 505 }],
    ] as const) {
      fireEvent.click(untied.getByRole("button", { name }))
      const dialog = within(screen.getByRole("dialog", { name: "Choose a card" }))
      expect(dialog.getByRole("button", { name: "Tie to this card" })).toBeDisabled()
      fireEvent.change(dialog.getByLabelText("Card"), { target: { value: "LEG-1" } })
      fireEvent.click(dialog.getByRole("button", { name: "Tie to this card" }))
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
      expect(posts().at(-1)).toEqual([path, JSON.stringify(body)])
    }
  })

  it("chooses no card for a thread whose card is archived", async () => {
    open({ ...main, untied: main.untied.map((thread, i) => i ? thread : { ...thread, archived: true }) })
    const [archived, other] = within(await screen.findByRole("region", { name: "Not tied to any work" })).getAllByRole("listitem")
    expect(archived).toHaveTextContent("its card is archived")
    expect(within(archived).queryByRole("button")).toBeNull()
    expect(within(other).getByRole("button", { name: /Choose a card/ })).toBeInTheDocument()
  })

  it("ties nothing from a dialog opened before the states stopped, until they are worked out again", async () => {
    open(main)
    const untied = within(await screen.findByRole("region", { name: "Not tied to any work" }))
    fireEvent.click(untied.getByRole("button", { name: "Choose a card for Run wr-9" }))
    const dialog = within(screen.getByRole("dialog", { name: "Choose a card" }))
    fireEvent.change(dialog.getByLabelText("Card"), { target: { value: "LEG-1" } })
    const tie = dialog.getByRole("button", { name: "Tie to this card" })
    expect(tie).toBeEnabled()
    await serve({ ...main, as_of: ago(11), sources: main.sources.map((source) => ({ ...source, behind: true })) })
    await waitFor(() => expect(tie).toBeDisabled())
    expect(dialog.getByText(/off until/)).toBeInTheDocument()
    fireEvent.click(tie)
    expect(posts()).toHaveLength(0)
    await serve(main)
    await waitFor(() => expect(tie).toBeEnabled())
    expect(dialog.getByLabelText("Card")).toHaveValue("LEG-1")
  })

  it("says the load, as of when, and when GitHub was read", async () => {
    open(main)
    expect(await screen.findByText(/agents working/)).toHaveTextContent("5 agents working, 2 of them reviewers")
    expect(screen.getByText(/As of/)).toHaveTextContent(/As of \d\d:21:08/)
    expect(screen.getByText("GitHub read 42s ago")).toBeInTheDocument()
  })

  it("opens the Needs you sheet from the bell", async () => {
    open(main)
    fireEvent.click(await screen.findByRole("button", { name: "Attention: 1" }))
    expect(getRailStateForTests().opens).toBe(1)
  })
})

describe("what moves and what is done", () => {
  it("says its state in words, and when it last moved, and since when a clock of it runs, slow from half its threshold", async () => {
    open(viewOf([item("A-1", { slow: { since: ago(2), at: ago(-5) } }), item("A-2", { state: "in_review", pass: 2, last_progress_at: ago(3), slow: { since: ago(31), at: ago(9) }, worker: { instance_id: "w", name: "legato-1" } })]))
    const rows = within(await screen.findByRole("region", { name: "Moving" })).getAllByRole("listitem")
    expect(rows[0]).toHaveTextContent(/Building · An agent works.*2m$/)
    expect(rows[0]).not.toHaveTextContent("slow")
    expect(rows[1]).toHaveTextContent(/on legato-1.*Review pass 2.*slow 31m$/)
  })

  it("lists five done, newest first, and the rest when asked", async () => {
    open(viewOf(Array.from({ length: 7 }, (_, i) => item(`D-${i}`, { state: "done", lane: "done", last_progress_at: ago(60 - i) }))))
    const done = within(await screen.findByRole("region", { name: "Done today" }))
    expect(done.getAllByRole("listitem").map((row) => /D-\d/.exec(row.textContent!)![0])).toEqual(["D-6", "D-5", "D-4", "D-3", "D-2"])
    fireEvent.click(done.getByRole("button", { name: "2 more" }))
    expect(done.getAllByRole("listitem")).toHaveLength(7)
    expect(done.getByRole("button", { name: "Show fewer" })).toHaveAttribute("aria-expanded", "true")
  })
})

it("folds lists past eight on a busy day, and counts every row", async () => {
  open(viewOf([
    ...Array.from({ length: 11 }, (_, i) => decided(`N-${i}`)),
    ...Array.from({ length: 10 }, (_, i) => item(`M-${i}`)),
    ...Array.from({ length: 9 }, (_, i) => item(`B-${i}`, { lane: "blocked", state: "blocked" })),
  ]))
  const needs = within(await screen.findByRole("region", { name: "Needs you" }))
  expect(needs.getAllByRole("listitem")).toHaveLength(8)
  expect(strip()).toMatchObject({ "Needs you": "11", Moving: "10", Blocked: "9" })
  fireEvent.click(needs.getByRole("button", { name: "3 more" }))
  expect(needs.getAllByRole("listitem")).toHaveLength(11)
  expect(within(region("Moving")).getByRole("button", { name: "2 more" })).toBeInTheDocument()
  expect(within(region("Blocked")).getByRole("button", { name: "1 more" })).toBeInTheDocument()
})

describe("the states of the page", () => {
  it("shows skeletons and dashes while it loads", () => {
    open("never")
    expect(screen.getByRole("status")).toHaveTextContent("Reading agents, runs and GitHub…")
    expect(strip()).toEqual({ "Needs you": "–", Stalled: "–", Blocked: "–", Moving: "–", "Done today": "–" })
    expect(screen.getByTestId("mission-skeleton")).toHaveAttribute("aria-hidden", "true")
  })

  it("says nothing needs the operator only when it is sure, with what likely will next", async () => {
    const quiet = viewOf([item("A-1", { state: "in_review", pass: 2 })])
    quiet.needs_you.next = { task_id: "t-A-1", key: "A-1", text: "merge A-1, after review pass 2" }
    open(quiet)
    expect(await screen.findByText("Nothing needs you")).toBeInTheDocument()
    expect(screen.getByText("Next likely: merge A-1, after review pass 2.")).toBeInTheDocument()
    for (const name of ["github", "tickets", "worker", "agents", "runs"]) {
      await serve({ ...quiet, needs_you: { ...quiet.needs_you, certain: false }, sources: [{ name, read_at: ago(40), behind: true }] })
      expect(screen.queryByText("Nothing needs you")).toBeNull()
      expect(screen.getByText(/None known/)).toBeInTheDocument()
      expect(strip()["Needs you"]).toBe("0+")
    }
    // Nor when the last read failed.
    await serve(quiet)
    await screen.findByText("Nothing needs you")
    await serve(new Error("gone"))
    await waitFor(() => expect(screen.queryByText("Nothing needs you")).toBeNull())
  })

  it("sets apart what is last known while GitHub is behind", async () => {
    open(behind)
    const may = within(await screen.findByRole("region", { name: "May need you" }))
    expect(strip()["Needs you"]).toBe("1–4")
    expect(screen.getByText(/^GitHub was last read at \d\d:57\.$/)).toBeInTheDocument()
    expect(screen.getByText(/GitHub read 24m ago, behind/)).toBeInTheDocument()
    const rows = may.getAllByRole("listitem")
    expect(rows).toHaveLength(3)
    expect(rows[2]).toHaveTextContent(/LEG-731.*At \d\d:57: #511 is ready to merge.*Last known/)
    expect(within(rows[2]).getByRole("button", { name: "Check #511: LEG-731" })).toBeEnabled()
    expect(within(region("Needs you")).getAllByRole("listitem")).toHaveLength(1)
  })

  it("turns the buttons off while the engine does not answer, and tries again", async () => {
    const late = { ...main, sources: main.sources.map((source) => source.name === "github" ? source : { ...source, behind: true }), as_of: ago(11),
      needs_you: { min: 0, max: 4, certain: false, items: [], may_need_you: main.needs_you.items } }
    open(late)
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent(/Legato stopped working out states at \d\d:10\..*Buttons are off until it answers/)
    expect(screen.getByText("11m ago")).toBeInTheDocument()
    for (const name of [/^Check #511/, /^Choose a card for Run/]) expect(screen.getByRole("button", { name })).toBeDisabled()
    const nudge = screen.getByRole("button", { name: /^Nudge ST-5/ })
    expect(nudge).toHaveAttribute("aria-disabled", "true")
    fireEvent.click(nudge)
    expect(posts()).toEqual([])
    expect(screen.queryByRole("link", { name: /^Check/ })).toBeNull()
    served = main
    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull())
    expect(screen.getByRole("link", { name: /^Merge #511/ })).toBeInTheDocument()
  })

  it("keeps what it had while Legato does not answer", async () => {
    open(main)
    await screen.findByRole("region", { name: "Needs you" })
    await serve(new Error("unavailable"))
    expect(await screen.findByRole("alert")).toHaveTextContent("Legato is not answering.")
    expect(screen.getByRole("button", { name: /^Merge #511/ })).toBeDisabled()
  })

  it("takes an answer that is over two minutes old for none, and asks again as it opens", async () => {
    const { unmount } = open(viewOf([]))
    await screen.findByText("Nothing needs you")
    unmount()
    served = "never"
    vi.mocked(Date.now).mockReturnValue(at + 3 * 60_000)
    render(<QueryClientProvider client={client}><MemoryRouter><MissionControlPage /></MemoryRouter></QueryClientProvider>)
    expect(screen.getByRole("alert")).toHaveTextContent("Legato is not answering.")
    expect(screen.queryByText("Nothing needs you")).toBeNull()
    expect(apiFetch.mock.calls.filter(([, path]) => path === "/api/work-items")).toHaveLength(2)
  })

  it("says what failed when there is nothing to show", async () => {
    open(new Error("work items unavailable"))
    expect(await screen.findByRole("alert")).toHaveTextContent("work items unavailable")
    served = main
    fireEvent.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByRole("region", { name: "Needs you" })).toBeInTheDocument()
  })
})

describe("as rows move", () => {
  it("keeps the focus on a row that moves in its lane or to another, and the scroll", async () => {
    const [a, b, c] = ["A", "B", "C"].map((key) => decided(key))
    open(viewOf([a, b, c]))
    const merge = await screen.findByRole("link", { name: /^Merge #7: C/ })
    merge.focus()
    const box = merge.closest<HTMLElement>(".overflow-y-auto")!
    box.scrollTop = 120
    await serve(viewOf([c, a, b]))
    expect(screen.getByRole("link", { name: /^Merge #7: C/ })).toHaveFocus()
    expect(box.scrollTop).toBe(120)
    await serve(viewOf([a, b, { ...c, lane: "moving", state: "landing", decision: undefined }]))
    expect(screen.getByRole("link", { name: "Work C" })).toHaveFocus()
    // Focus elsewhere stays there.
    const title = screen.getByRole("link", { name: "Work A" })
    title.focus()
    await serve(viewOf([b, a]))
    expect(screen.getByRole("link", { name: "Work A" })).toHaveFocus()
  })
})
