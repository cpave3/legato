import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import stream from "../../lib/__tests__/fixtures/attention-stream.json"
import type { AttentionItem } from "../../lib/attention"
import { stateText } from "../../lib/mission"
import type { WorkDecision, WorkView } from "../../lib/workItems"
import { AttentionPage } from "../../pages/AttentionPage"
import { MissionControlPage } from "../../pages/MissionControlPage"
import { resetRailState } from "../../lib/railState"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"
import { NeedsYouRail } from "../attention/NeedsYouRail"
import { NeedsYouSheet } from "../attention/NeedsYouSheet"

// The stream reads the state engine (LEG-747): attention-stream.json is one
// set of items as Mission Control and the rail have them
// (TestTheStreamSaysWhatMissionControlSays).

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", async (original) => ({ ...await original<object>(), apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: {} }) }))
vi.mock("../../hooks/usePasskeyDevice", () => ({ usePasskeyDevice: () => undefined }))
vi.mock("../../hooks/useAgentSelection", () => ({ useAgentSelection: () => ({ selectedAgentId: null }) }))

let view: WorkView
let items: AttentionItem[]
let writes: { path: string; body?: Record<string, unknown> }[]
let acted: (id: string) => Response
let reads: string[]

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-11-30T05:21:10Z"))
  window.localStorage.clear()
  resetRailState()
  view = structuredClone(stream.mission) as unknown as WorkView
  items = structuredClone(stream.rail.items) as unknown as AttentionItem[]
  writes = []
  reads = []
  acted = (id) => json({ decision: items.find((each) => each.task_id === id)?.decision, item: view.items.find((each) => each.task_id === id) })
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    if (init?.method) {
      writes.push({ path, body: init.body ? JSON.parse(init.body as string) as Record<string, unknown> : undefined })
      const of = /^\/api\/work-items\/([^/]+)\/act$/.exec(path)
      return Promise.resolve(of ? acted(of[1]) : json({}))
    }
    reads.push(path)
    if (path === "/api/work-items") return Promise.resolve(json(view))
    if (path === "/api/attention") return Promise.resolve(json({ items }))
    if (path.startsWith("/api/attention?view=rail")) return Promise.resolve(json({ ...stream.rail, items: items.filter((each) => each.tier !== "fyi") }))
    if (path.startsWith("/api/approvals")) return Promise.resolve(json({ approvals: [] }))
    if (path === "/api/navigation-summary") return Promise.resolve(json({ approvals: 0 }))
    return Promise.resolve(json({}))
  })
})
afterEach(() => { cleanup(); apiFetch.mockReset(); vi.restoreAllMocks() })

const openRail = (path = "/board") => renderWithQueryClient(<MemoryRouter initialEntries={[path]}><NeedsYouRail /></MemoryRouter>)
const rail = () => screen.getByRole("complementary", { name: "Attention" })
const entries = async () => { await screen.findByRole("article", { name: items[0].title }); return within(rail()).getAllByRole("article") }
const entry = async (key: string) => { const all = await entries(); return all.find((each) => within(each).queryByText(key))! }
const decide = (task: string, over: Partial<WorkDecision>) => {
  items = items.map((each) => each.task_id === task ? { ...each, decision: { ...each.decision!, ...over } } : each)
  view = { ...view, items: view.items.map((each) => each.task_id === task ? { ...each, decision: { ...each.decision!, ...over } } : each) }
}
const ready = (name: string) => waitFor(() => expect(screen.getByLabelText(name)).toBeEnabled())

describe("the stream", () => {
  it("says what Mission Control says of each item, in its order, once each", async () => {
    renderWithQueryClient(<MemoryRouter><MissionControlPage /></MemoryRouter>)
    const rows = within(await screen.findByRole("region", { name: "Needs you" })).getAllByRole("listitem")
    const onMission = rows.map((row) => row.textContent ?? "")
    const buttons = within(screen.getByRole("region", { name: "Needs you" })).getAllByLabelText(/: /).map((each) => each.getAttribute("aria-label"))
    cleanup()
    openRail()
    const all = await entries()
    await ready("Merge #511: LEG-731, in a new tab")
    expect(all.map((each) => each.getAttribute("aria-label"))).toEqual(items.map((each) => each.title))
    const work = items.filter((each) => each.decision)
    expect(new Set(work.map((each) => each.task_id)).size).toBe(work.length)
    expect(work.filter((each) => each.producer === "work" && each.signal_kind !== "work_question").map((each) => each.task_id)).toEqual(
      view.needs_you.items.filter((id) => !["asks", "away"].includes(id)))
    for (const item of work.filter((each) => each.producer === "work")) {
      const row = all[items.indexOf(item)]
      const of = view.items.find((each) => each.task_id === item.task_id)!
      expect(stateText(item.work!)).toBe(stateText(of))
      const mission = onMission.find((text) => text.includes(of.title!))!
      expect(mission).toContain(of.decision!.reason)
      expect(row).toHaveTextContent(of.decision!.reason)
      const name = within(row).getAllByLabelText(/: /)[0].getAttribute("aria-label")
      expect(buttons).toContain(name)
    }
  })

  it("links an entry to its item's page, and has no Dismiss on a decision", async () => {
    openRail()
    const merge = await entry("LEG-731")
    expect(within(merge).getByRole("link", { name: "Make the timing-dependent Go tests deterministic" })).toHaveAttribute("href", "/mission/LEG-731")
    expect(merge).toHaveTextContent("Unblocks 2")
    expect(within(await entry("asks")).getByRole("link", { name: "asks" })).toHaveAttribute("href", "/mission/asks")
    for (const item of items.filter((each) => each.no_dismiss)) expect(within((await entries())[items.indexOf(item)]).queryByRole("button", { name: "Dismiss" })).toBeNull()
    const alert = (await entries()).at(-1)!
    expect(within(alert).getByText("Alert")).toBeInTheDocument()
    expect(within(alert).getByRole("button", { name: "Dismiss" })).toBeInTheDocument()
  })

  it("acts as Mission Control does, and reads both again", async () => {
    openRail()
    await entries()
    await ready("Merge #511: LEG-731, in a new tab")
    reads = []
    acted = () => {
      decide("LEG-731", { waiting: { id: 1, since: "", until: "", text: "Opened on GitHub. This row leaves when GitHub says #511 is merged." } })
      return json({ decision: items.find((each) => each.task_id === "LEG-731")!.decision, item: {} })
    }
    fireEvent.click(screen.getByLabelText("Merge #511: LEG-731, in a new tab"))
    await waitFor(() => expect(writes[0]).toMatchObject({ path: "/api/work-items/LEG-731/act", body: { decision: "merge:cpave3/legato#511", verb: "Merge #511" } }))
    const row = await entry("LEG-731")
    expect(await within(row).findByText(/This row leaves when GitHub says #511 is merged/)).toBeInTheDocument()
    expect(within(row).getByLabelText("Waiting for GitHub: LEG-731")).toHaveAttribute("aria-disabled", "true")
    for (const path of ["/api/work-items", "/api/attention?view=rail", "/api/navigation-summary"]) expect(reads).toContain(path)
  })

  it("acting on Mission Control clears the entry", async () => {
    renderWithQueryClient(<MemoryRouter initialEntries={["/board"]}><MissionControlPage /><NeedsYouRail /></MemoryRouter>)
    await entries()
    const mission = within(screen.getByRole("region", { name: "Needs you" }))
    acted = () => {
      items = items.filter((each) => each.task_id !== "LEG-731")
      view = { ...view, needs_you: { ...view.needs_you, items: view.needs_you.items.filter((id) => id !== "LEG-731") }, items: view.items.map((each) => each.task_id === "LEG-731" ? { ...each, lane: "done", state: "done", decision: undefined } : each) }
      return json({ error: "#511 merged", item: view.items.find((each) => each.task_id === "LEG-731") }, 409)
    }
    fireEvent.click(mission.getByLabelText("Merge #511: LEG-731, in a new tab"))
    await waitFor(() => expect(within(rail()).queryByText("LEG-731")).toBeNull())
    await waitFor(() => expect(mission.queryByText("LEG-731")).toBeNull())
  })

  it("answering a question reads the work again", async () => {
    items[0].actions = [{ id: "option_1", label: "The old one", kind: "execute" }]
    openRail()
    const row = (await entries())[0]
    await waitFor(() => expect(reads).toContain("/api/work-items"))
    reads = []
    fireEvent.click(within(row).getByRole("button", { name: "The old one" }))
    await waitFor(() => expect(reads).toEqual(expect.arrayContaining(["/api/work-items", "/api/attention?view=rail"])))
  })

  it("checks a decision that is last known, and says when it was", async () => {
    decide("LEG-731", { last_known: true })
    openRail()
    const row = await entry("LEG-731")
    expect(within(row).getByText("Last known")).toBeInTheDocument()
    await waitFor(() => expect(within(row).getByRole("button", { name: "Check #511: LEG-731" })).toBeEnabled())
    expect(row).toHaveTextContent(/At \d\d:\d\d: #511 is ready to merge/)
    expect(within(row).queryByRole("link", { name: /Merge #511/ })).toBeNull()
  })

  it("has its buttons off, and says so, while Legato works out no states", async () => {
    view.sources = view.sources.map((source) => ({ ...source, behind: true }))
    openRail()
    const row = await entry("PROP-629")
    expect(await within(rail()).findByText(/Buttons are off until it answers/)).toBeInTheDocument()
    expect(within(row).getByRole("button", { name: "Decide: PROP-629" })).toBeDisabled()
    expect(within(await entry("LEG-731")).queryByRole("link", { name: /Merge/ })).toBeNull()
    // What needs no state is answered all the same.
    expect(within((await entries())[0]).getByRole("link", { name: "Open agent" })).toBeInTheDocument()
  })

  it("decides in place, over the page", async () => {
    openRail()
    await entries()
    await ready("Decide: PROP-629")
    fireEvent.click(screen.getByLabelText("Decide: PROP-629"))
    const dialog = await screen.findByRole("dialog", { name: "PROP-629: Decide" })
    expect(within(dialog).getByRole("button", { name: "Run another pass" })).toBeInTheDocument()
  })

  it("opens the item's page for a decision whose work could not be read", async () => {
    items = items.map((each) => each.producer === "work" ? { ...each, decision: undefined, work: undefined, work_href: undefined, task_key: undefined } : each)
    openRail()
    const row = (await entries())[2]
    expect(within(row).getAllByRole("link").map((each) => [each.textContent, each.getAttribute("href")])).toEqual([["Open LEG-731", "/mission/LEG-731"]])
    expect(within(row).queryByRole("button", { name: "Dismiss" })).toBeNull()
    expect(reads).not.toContain("/api/work-items")
  })

  it("draws the items of an older server, which are no decisions", async () => {
    items = items.slice(0, 2).map((each, i) => ({ ...each, rank: undefined, decision: undefined, work: undefined, no_dismiss: undefined, task_key: undefined, work_href: undefined, producer: "workflows", signal_kind: "workflow_gate", updated_at: `2026-11-2${i}T00:00:00Z` })) as AttentionItem[]
    openRail()
    await screen.findByRole("article", { name: items[0].title })
    const all = within(rail()).getAllByRole("article")
    expect(all.map((each) => each.getAttribute("aria-label"))).toEqual([items[1].title, items[0].title])
    expect(within(all[0]).getByRole("button", { name: "Dismiss" })).toBeInTheDocument()
    expect(reads).not.toContain("/api/work-items")
  })

  it("reads no work while it is folded", async () => {
    openRail("/mission")
    await screen.findByRole("complementary", { name: "Attention, folded" })
    expect(await screen.findByRole("button", { name: "Merge: Make the timing-dependent Go tests deterministic" })).toBeInTheDocument()
    expect(reads).not.toContain("/api/work-items")
  })

  it("is the same list in a phone's sheet, whose dialogs close before it", async () => {
    const onClose = vi.fn()
    renderWithQueryClient(<MemoryRouter><NeedsYouSheet onClose={onClose} /></MemoryRouter>)
    const sheet = screen.getByRole("dialog", { name: "Attention" })
    await within(sheet).findByRole("article", { name: items[0].title })
    expect(within(sheet).getAllByRole("article").map((each) => each.getAttribute("aria-label"))).toEqual(items.map((each) => each.title))
    await ready("Decide: PROP-629")
    fireEvent.click(within(sheet).getByLabelText("Decide: PROP-629"))
    await screen.findByRole("dialog", { name: "PROP-629: Decide" })
    fireEvent.keyDown(document.activeElement!, { key: "Escape" })
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "PROP-629: Decide" })).toBeNull())
    expect(onClose).not.toHaveBeenCalled()
  })
})

describe("the list of every item", () => {
  const openAll = () => renderWithQueryClient(<MemoryRouter><AttentionPage /></MemoryRouter>)

  it("has the served order in its parts, with what is for information last, once each", async () => {
    items.push({ ...items.at(-1)!, id: "att-tour", producer: "reviews", signal_kind: "review_ready", tier: "fyi", rank: 10, title: "A tour is ready", source_key: "rt-1" })
    openAll()
    const asked = await screen.findByRole("region", { name: /Asked now/ })
    const titles = (name: RegExp) => within(screen.getByRole("region", { name })).getAllByRole("listitem").map((each) => within(each).getByRole("heading").textContent)
    expect(within(asked).getAllByRole("listitem")).toHaveLength(2)
    expect(titles(/Decisions/)).toEqual(items.slice(2, 8).map((each) => each.title))
    expect(titles(/Alerts/)).toEqual(["A restart was rolled back"])
    expect(titles(/For information/)).toEqual(["A tour is ready"])
    expect(screen.queryByRole("region", { name: /Also waiting/ })).toBeNull()
    expect(screen.getAllByRole("listitem")).toHaveLength(items.length)
  })

  it("makes a decision as Mission Control does, with no Dismiss", async () => {
    openAll()
    const row = (await screen.findByRole("heading", { name: "Make the timing-dependent Go tests deterministic" })).closest("li")!
    expect(within(row).getByRole("link", { name: "Make the timing-dependent Go tests deterministic" })).toHaveAttribute("href", "/mission/LEG-731")
    expect(within(row).queryByRole("button", { name: "Dismiss" })).toBeNull()
    await ready("Merge #511: LEG-731, in a new tab")
    fireEvent.click(within(row).getByLabelText("Merge #511: LEG-731, in a new tab"))
    await waitFor(() => expect(writes[0]?.path).toBe("/api/work-items/LEG-731/act"))
  })

  it("says a question is not answered rather than dismissed, where it is a decision", async () => {
    items[0].actions = [{ id: "dismiss", label: "Dismiss", kind: "execute" }]
    openAll()
    const row = (await screen.findByRole("heading", { name: "Which key?" })).closest("li")!
    expect(within(row).queryByRole("button", { name: "Dismiss" })).toBeNull()
    fireEvent.click(within(row).getByRole("button", { name: "Don't answer" }))
    await waitFor(() => expect(writes[0]?.path).toBe("/api/attention/att-oi-asks/actions/dismiss"))
  })
})
