import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MissionControlPage } from "../MissionControlPage"
import { MissionItemPage } from "../MissionItemPage"
import page1 from "../../lib/__tests__/fixtures/mission.json"
import items from "../../lib/__tests__/fixtures/mission-items.json"
import { invalidationsFor } from "../../lib/querySync"
import { getRailStateForTests, resetRailState } from "../../lib/railState"
import type { WorkItemView } from "../../lib/workItem"
import type { WorkDecision, WorkItem, WorkView } from "../../lib/workItems"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", async (original) => ({ ...await original<object>(), apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useNavigationSummary", () => ({ useNavigationSummary: () => ({}) }))

const at = Date.parse("2026-11-30T05:21:10Z")
const main = page1 as unknown as WorkView
const LEG731 = "LEG-731"
const waiting = { id: 4, since: "2026-11-30T05:21:08Z", until: "2026-11-30T05:31:08Z", text: "Opened on GitHub. This row leaves when GitHub says #511 is merged." }

// What the fake Legato has: the items of both pages, and what it answers a
// write with, none for its own answer.
let view: WorkView
let gets: Record<string, unknown>
let writes: [string, string, unknown][]
type Answer = { status: number; body: unknown }
let answers: Record<string, Answer | ((body: Record<string, unknown>) => Answer)>
let clients: QueryClient[]

const answer = (status: number, body: unknown) => ({ ok: status < 400, status, json: () => Promise.resolve(body), text: () => Promise.resolve(typeof body === "string" ? body : JSON.stringify(body)) })

const itemOf = (key: string) => view.items.find((each) => each.task_id === key)!
function change(key: string, over: (item: WorkItem) => Partial<WorkItem>) {
  view = { ...view, items: view.items.map((each) => each.task_id === key ? { ...each, ...over(each) } : each) }
}
const decide = (key: string, decision: Partial<WorkDecision>) => change(key, (item) => ({ decision: { ...item.decision!, ...decision } }))
function leaves(key: string, over: Partial<WorkItem>) {
  change(key, () => ({ decision: undefined, as_of: "2026-11-30T05:21:30Z", ...over }))
  view = { ...view, needs_you: { ...view.needs_you, items: view.needs_you.items.filter((each) => each !== key) } }
}

function Where() {
  const { pathname, search } = useLocation()
  return <output data-testid="where">{pathname + search}</output>
}

// open is one client: a browser with its own cache.
function open(path = "/mission") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  clients.push(client)
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Where /><Routes>
    <Route path="/mission" element={<MissionControlPage />} /><Route path="/mission/:taskId" element={<MissionItemPage />} /><Route path="*" element={<p>Elsewhere</p>} />
  </Routes></MemoryRouter></QueryClientProvider>)
}

// told is a push of a write, as every client hears it.
async function told() {
  await act(async () => {
    for (const client of clients) {
      for (const { queryKey, exact } of invalidationsFor({ type: "work_items_changed", resync: true, revision: 8 } as Parameters<typeof invalidationsFor>[0], "")) await client.invalidateQueries({ queryKey, exact })
    }
    await new Promise((resolve) => setTimeout(resolve, 5))
  })
}

const rowOf = async (key: string) => (await screen.findByText(key, { selector: "li *" })).closest("li")!
const late = () => { view = { ...view, sources: view.sources.map((source) => ({ ...source, behind: true })) } }
const actsOf = () => writes.filter(([, path]) => path.includes("/act"))

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(at)
  resetRailState()
  view = structuredClone(main)
  gets = {}
  writes = []
  answers = {}
  clients = []
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    if (init?.method) {
      writes.push([init.method, path, init.body ? JSON.parse(init.body as string) : undefined])
      const given = answers[`${init.method} ${path}`] ?? answers[path]
      if (given) {
        const { status, body } = typeof given === "function" ? given(JSON.parse(init.body as string) as Record<string, unknown>) : given
        return Promise.resolve(answer(status, body))
      }
      const acted = /^\/api\/work-items\/([^/]+)\/act$/.exec(path)
      if (!acted) return Promise.resolve(answer(200, { status: "ok" }))
      // As the server does: a press of a merge, or of a choice, waits from now.
      const item = itemOf(acted[1])
      const body = JSON.parse(init.body as string) as { check?: boolean; choice?: string }
      if (!body.check) decide(item.task_id, { waiting: body.choice ? { ...waiting, choice: body.choice, text: "Run another pass: sent. This row leaves when the review goes on." } : waiting })
      return Promise.resolve(answer(200, { decision: itemOf(item.task_id).decision, item: itemOf(item.task_id) }))
    }
    if (path === "/api/work-items") return Promise.resolve(answer(200, view))
    const one = /^\/api\/work-items\/([^/]+)$/.exec(path)
    if (one) {
      const own = (items as unknown as Record<string, WorkItemView>)[one[1]]
      return Promise.resolve(answer(200, { ...own, ...itemOf(one[1]), sources: view.sources }))
    }
    if (path in gets) return Promise.resolve(answer(200, gets[path]))
    return Promise.resolve(answer(404, { error: "none" }))
  })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  apiFetch.mockReset()
})

describe("Merge", () => {
  let opened: ReturnType<typeof vi.spyOn>
  // What a click on a link asked of the browser: to go there itself, or
  // nothing.
  let followed: string[]
  const follow = (event: MouseEvent) => {
    const link = (event.target as Element).closest("a")
    if (link?.target !== "_blank") return
    if (!event.defaultPrevented) followed.push(link.href)
    event.preventDefault()
  }
  const there = "https://github.com/cpave3/legato/pull/511"
  beforeEach(() => {
    opened = vi.spyOn(window, "open")
    followed = []
    window.addEventListener("click", follow)
  })
  // No popup, which a blocker refuses and the desktop app opens for it.
  afterEach(() => {
    window.removeEventListener("click", follow)
    expect(opened).not.toHaveBeenCalled()
  })

  it("is a link to GitHub, reads beside it, and waits until GitHub says it merged", async () => {
    open()
    const row = await rowOf(LEG731)
    const merge = within(row).getByRole("link", { name: /^Merge #511: LEG-731/ })
    expect(merge).toHaveAttribute("rel", "noopener noreferrer")
    fireEvent.click(merge)
    // In the click itself, before anything is answered.
    expect(followed).toEqual([there])
    await waitFor(() => expect(writes).toEqual([["POST", "/api/work-items/LEG-731/act", { decision: "merge:cpave3/legato#511", revision: itemOf(LEG731).revision, verb: "Merge #511" }]]))
    expect(await within(row).findByText(waiting.text)).toBeInTheDocument()
    expect(within(row).getByRole("button", { name: "Waiting for GitHub: LEG-731" })).toHaveAttribute("aria-disabled", "true")
    // Back on the page, nothing moved.
    expect(within(screen.getByRole("region", { name: "Needs you" })).getAllByRole("listitem")[0]).toBe(row)
    fireEvent.click(within(row).getByRole("button", { name: /^Waiting/ }))
    expect(writes).toHaveLength(1)
    const again = within(row).getByRole("link", { name: "Open #511 again" })
    expect(again).toHaveAttribute("href", there)
    expect(again).toHaveAttribute("rel", "noopener noreferrer")
    // Merged: it leaves by what the engine says alone.
    leaves(LEG731, { state: "done", lane: "done", reason: "#511 merged" })
    await told()
    expect(within(screen.getByRole("region", { name: "Needs you" })).queryByText(LEG731)).toBeNull()
    fireEvent.click(screen.getByRole("tab", { name: /^Done today\b/ }))
    expect(screen.getByRole("region", { name: "Done today" })).toHaveTextContent("LEG-731")
  })

  it("is as it was once it waited long enough, the press unmade", async () => {
    open()
    const row = await rowOf(LEG731)
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    await within(row).findByText(waiting.text)
    decide(LEG731, { waiting: undefined })
    await told()
    expect(within(row).getByRole("link", { name: /^Merge #511/ })).toBeInTheDocument()
    expect(row).toHaveTextContent("Ready")
  })

  it("says why, and what it is now, when it no longer holds", async () => {
    answers["/api/work-items/LEG-731/act"] = { status: 409, body: { error: "#511 changed: checks running (go)", item: { ...itemOf(LEG731), state: "building", lane: "moving", decision: undefined } } }
    open()
    const row = await rowOf(LEG731)
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    expect(await within(row).findByText("#511 changed: checks running (go)")).toBeInTheDocument()
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    expect(writes).toHaveLength(1)
    leaves(LEG731, { state: "building", lane: "moving", reason: "#511 is open: Checks running (go)" })
    await told()
    fireEvent.click(screen.getByRole("tab", { name: /^Moving\b/ }))
    expect(screen.getByRole("region", { name: "Moving" })).toHaveTextContent("Checks running (go)")
    // What happened to it stays to be read.
    const note = screen.getByText("#511 changed: checks running (go)").closest("p")!
    expect(note).toHaveAttribute("role", "status")
    expect(note).toHaveTextContent("LEG-731#511 changed")
    fireEvent.click(within(note).getByRole("button", { name: /^Close/ }))
    expect(screen.queryByText("#511 changed: checks running (go)")).toBeNull()
  })

  it("says so when the check fails, and does not wait", async () => {
    answers["/api/work-items/LEG-731/act"] = { status: 502, body: { error: "GitHub could not be read: unavailable" } }
    open()
    const row = await rowOf(LEG731)
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    expect(await within(row).findByRole("alert")).toHaveTextContent("GitHub could not be read: unavailable")
    expect(within(row).getByRole("link", { name: /^Merge #511/ })).toBeInTheDocument()
    delete answers["/api/work-items/LEG-731/act"]
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    expect(await within(row).findByText(waiting.text)).toBeInTheDocument()
    expect(within(row).queryByRole("alert")).toBeNull()
  })

  it("is the browser's own link to a click that asks for that", async () => {
    open()
    const merge = within(await rowOf(LEG731)).getByRole("link", { name: /^Merge #511/ })
    fireEvent.click(merge, { ctrlKey: true })
    expect(followed).toEqual([there])
    await waitFor(() => expect(writes).toHaveLength(1))
  })

  it("is pressed once while it is read", async () => {
    open()
    const merge = within(await rowOf(LEG731)).getByRole("link", { name: /^Merge #511/ })
    fireEvent.click(merge)
    fireEvent.click(merge)
    await screen.findByText(waiting.text)
    expect(followed).toEqual([there])
    expect(writes).toHaveLength(1)
  })

  it("is shown as waiting to another client, on the page and on the item's own, and after a reload", async () => {
    const first = open()
    const second = open(`/mission/${LEG731}`)
    const merge = await within(second.container).findByRole("link", { name: "Merge #511, in a new tab" })
    fireEvent.click(merge)
    await within(second.container).findByText(waiting.text)
    await told()
    expect(within(first.container).getByText(waiting.text)).toBeInTheDocument()
    expect(within(second.container).getByRole("button", { name: "Waiting for GitHub" })).toBeInTheDocument()
    first.unmount()
    const reloaded = open()
    expect(await within(reloaded.container).findByText(waiting.text)).toBeInTheDocument()
  })

  it("opens nothing but what the engine gave, and nothing that is no https address", async () => {
    decide(LEG731, { target: "javascript:alert(1)" })
    open()
    const row = await rowOf(LEG731)
    expect(within(row).queryByRole("link", { name: /^Merge/ })).toBeNull()
    fireEvent.click(within(row).getByRole("button", { name: /^Merge #511/ }))
    expect(followed).toEqual([])
  })

  it("still opens GitHub from a server that has no act", async () => {
    answers["/api/work-items/LEG-731/act"] = { status: 404, body: { error: "not_found" } }
    open()
    const row = await rowOf(LEG731)
    fireEvent.click(within(row).getByRole("link", { name: /^Merge #511/ }))
    await waitFor(() => expect(writes).toHaveLength(1))
    expect(followed).toEqual([there])
    expect(within(row).queryByRole("alert")).toBeNull()
  })
})

it("checks a last-known row, which moves as the engine says", async () => {
  const opened = vi.spyOn(window, "open")
  decide(LEG731, { last_known: true })
  view = { ...view, needs_you: { ...view.needs_you, items: view.needs_you.items.filter((each) => each !== LEG731), may_need_you: [LEG731] } }
  open()
  const may = await screen.findByRole("region", { name: "May need you" })
  fireEvent.click(within(may).getByRole("button", { name: "Check #511: LEG-731" }))
  await waitFor(() => expect(actsOf()).toEqual([["POST", "/api/work-items/LEG-731/act", { decision: "merge:cpave3/legato#511", revision: itemOf(LEG731).revision, verb: "Merge #511", check: true }]]))
  expect(opened).not.toHaveBeenCalled()
  decide(LEG731, { last_known: false })
  view = { ...view, needs_you: { ...view.needs_you, items: [LEG731, ...view.needs_you.items], may_need_you: [] } }
  await told()
  expect(within(screen.getByRole("region", { name: "Needs you" })).getByRole("link", { name: /^Merge #511/ })).toBeInTheDocument()
})

describe("Decide", () => {
  const stuck = { run_id: "wr-629", step: "watch" }
  beforeEach(() => {
    decide("PROP-629", { on: { loop_id: "rl-629", ...stuck } })
    gets["/api/workflow-runs/wr-629"] = { run: { id: "wr-629" }, steps: [], attempts: [], details: { watch: { phase: "stuck", steward: undefined } } }
  })
  const dialog = async () => within(await screen.findByRole("dialog"))

  it("reads first, then offers the thread's own choices in place, each through its own endpoint", async () => {
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("button", { name: "Decide: PROP-629" }))
    const shown = await dialog()
    expect(writes).toEqual([["POST", "/api/work-items/PROP-629/act", expect.objectContaining({ check: true })]])
    expect(shown.getAllByRole("button").map((button) => button.textContent)).toEqual(expect.arrayContaining(["Run another pass", "Message the author", "End the review", "Park…"]))
    fireEvent.click(shown.getByRole("button", { name: "Run another pass" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(writes.slice(1)).toEqual([
      ["POST", "/api/work-items/PROP-629/act", expect.objectContaining({ choice: "another_pass" })],
      ["POST", "/api/workflow-runs/wr-629/steps/watch/action", { action: "another_pass" }]])
    // No optimism: it waits, in its row, until the engine moves it.
    expect(within(await rowOf("PROP-629")).getByText(/This row leaves when the review goes on/)).toBeInTheDocument()
    expect(within(await rowOf("PROP-629")).getByRole("button", { name: "Decide: PROP-629" })).toBeEnabled()
  })

  it("asks before it ends a review, in the words of its run's page, and sends a message", async () => {
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "End the review" }))
    const ask = await dialog()
    const end = await ask.findByRole("button", { name: "End" })
    await waitFor(() => expect(end).toBeEnabled())
    expect(ask.getByRole("heading", { name: "End the review loop as stuck?" })).toBeInTheDocument()
    fireEvent.click(ask.getByRole("button", { name: "Cancel" }))
    expect(writes).toEqual([])
    fireEvent.click(screen.getByRole("button", { name: "Message the author" }))
    const write = await dialog()
    expect(write.getByRole("button", { name: "Send" })).toBeDisabled()
    fireEvent.change(write.getByLabelText("Message to the author"), { target: { value: " Use the old API " } })
    fireEvent.click(write.getByRole("button", { name: "Send" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(writes.at(-1)).toEqual(["POST", "/api/workflow-runs/wr-629/steps/watch/action", { action: "message", text: "Use the old API" }])
  })

  it("sends a message once, however slow its endpoint and however it ends", async () => {
    const action = "/api/workflow-runs/wr-629/steps/watch/action"
    const serve = apiFetch.getMockImplementation()!
    let end: (answered: Answer) => void = () => {}
    apiFetch.mockImplementation((base: string, path: string, init?: RequestInit) => {
      if (path !== action) return serve(base, path, init)
      writes.push([init!.method!, path, JSON.parse(init!.body as string)])
      return new Promise((resolve) => { end = ({ status, body }) => resolve(answer(status, body)) })
    })
    const sent = () => writes.filter(([, path]) => path === action).length
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Message the author" }))
    const write = await dialog()
    fireEvent.change(write.getByLabelText("Message to the author"), { target: { value: "Go on" } })
    const send = write.getByRole("button", { name: "Send" })
    fireEvent.click(send)
    await waitFor(() => expect(sent()).toBe(1))
    await told()
    expect(send).toBeDisabled()
    expect(send).toHaveAttribute("aria-busy", "true")
    fireEvent.submit(send.closest("form")!)
    await told()
    expect([sent(), writes.length]).toEqual([1, 2])
    end({ status: 409, body: "the author is not an agent" })
    expect(await write.findByText("the author is not an agent")).toBeInTheDocument()
    // The press is taken back before it can be sent again.
    expect(writes.at(-1)).toEqual(["DELETE", "/api/work-items/PROP-629/act/4", undefined])
    await waitFor(() => expect(send).toBeEnabled())
    fireEvent.click(send)
    await waitFor(() => expect(sent()).toBe(2))
    end({ status: 200, body: { status: "ok" } })
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("takes a press back when its endpoint refuses, and says why", async () => {
    answers["/api/workflow-runs/wr-629/steps/watch/action"] = { status: 409, body: "the review is not stuck" }
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Run another pass" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("the review is not stuck")
    await waitFor(() => expect(writes.at(-1)).toEqual(["DELETE", "/api/work-items/PROP-629/act/4", undefined]))
  })

  it("makes nothing of a choice whose decision no longer holds", async () => {
    answers["/api/work-items/PROP-629/act"] = { status: 409, body: { error: "No longer: the review goes on", item: itemOf("PROP-629") } }
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Run another pass" }))
    expect((await screen.findAllByText("No longer: the review goes on")).length).toBeGreaterThan(0)
    expect(writes).toHaveLength(1)
  })

  it("is off, open dialogs too, once states are not worked out, and says when its decision ended", async () => {
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("button", { name: "Decide: PROP-629" }))
    const shown = await dialog()
    fireEvent.click(shown.getByRole("button", { name: "Message the author" }))
    const write = await dialog()
    fireEvent.change(write.getByLabelText("Message to the author"), { target: { value: "Go on" } })
    expect(write.getByRole("button", { name: "Send" })).toBeEnabled()
    const before = view
    late()
    await told()
    expect(write.getByRole("button", { name: "Send" })).toBeDisabled()
    expect(write.getByText(/off until/)).toBeInTheDocument()
    fireEvent.submit(write.getByRole("button", { name: "Send" }).closest("form")!)
    view = before
    await told()
    expect(write.getByRole("button", { name: "Send" })).toBeEnabled()
    expect(write.getByLabelText("Message to the author")).toHaveValue("Go on")
    leaves("PROP-629", { state: "in_review", lane: "moving" })
    await told()
    expect(write.getByRole("button", { name: "Send" })).toBeDisabled()
    expect(write.getByText("This no longer waits for you.")).toBeInTheDocument()
    expect(writes.filter(([, path]) => path.endsWith("/action"))).toEqual([])
  })

  it("takes a gate's choice, as its run has them", async () => {
    decide("PROP-629", { id: "gate:wr-629:ask", kind: "gate", verb: "Ship it?", choices: undefined, on: { run_id: "wr-629", step: "ask" } })
    gets["/api/workflow-runs/wr-629"] = { run: { id: "wr-629" }, attempts: [], steps: [{ step_id: "ask", path: "ask", title: "Ship it?", status: "waiting", executor_type: "gate", definition_json: "{}" }], details: { ask: { title: "Ship it?", body: "Look at the preview.", options: ["Ship", "Hold"] } } }
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("button", { name: "Ship it?: PROP-629" }))
    const shown = await dialog()
    fireEvent.click(await shown.findByRole("button", { name: "Hold" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(writes.slice(1)).toEqual([
      ["POST", "/api/work-items/PROP-629/act", expect.objectContaining({ choice: "choose:Hold" })],
      ["POST", "/api/workflow-runs/wr-629/steps/ask/action", { action: "choose:Hold" }]])
  })

  it("takes a stall's own actions, and stops an agent only once asked", async () => {
    decide("PROP-629", { id: "stall:agent_quiet|ex|m", kind: "stall", on: { task_id: "PROP-629", slot: "main" }, choices: [{ id: "open_agent", label: "Open agent" }, { id: "stop_agent", label: "Stop agent" }] })
    gets["/api/agents?task=PROP-629"] = [{ task_id: "PROP-629", role: "conductor" }]
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("button", { name: "Decide: PROP-629" }))
    const shown = await dialog()
    expect(shown.getByRole("link", { name: "Open agent" })).toHaveAttribute("href", "/agents?task=PROP-629")
    fireEvent.click(shown.getByRole("button", { name: "Stop agent" }))
    const ask = await dialog()
    await ask.findByText(/kills the conductor and all workers/)
    expect(writes).toHaveLength(1)
    fireEvent.click(ask.getByRole("button", { name: "Cancel swarm" }))
    await waitFor(() => expect(writes.at(-1)).toEqual(["POST", "/api/agents/kill", { task_id: "PROP-629" }]))
  })

  it("says when what it asks about can't be read, and makes nothing of it", async () => {
    gets = {}
    decide("PROP-629", { id: "stall:agent_quiet|ex|m", kind: "stall", on: { task_id: "PROP-629", slot: "main" }, choices: [{ id: "stop_agent", label: "Stop agent" }] })
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Stop agent" }))
    expect(await (await dialog()).findByRole("alert")).toHaveTextContent("none")
    expect((await dialog()).getByRole("button", { name: "Stop agent" })).toBeDisabled()
    cleanup()
    decide("PROP-629", { on: stuck, choices: [{ id: "end", label: "End the review" }, { id: "retry", label: "Retry" }] })
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "End the review" }))
    expect(await (await dialog()).findByRole("alert")).toHaveTextContent("none")
    fireEvent.click((await dialog()).getByRole("button", { name: "Cancel" }))
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    expect(await (await dialog()).findByRole("alert")).toHaveTextContent("none")
    cleanup()
    gets["/api/workflow-runs/wr-629"] = { run: { id: "wr-629" }, steps: [], attempts: [] }
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }))
    expect(await (await dialog()).findByText("The run has no such step now.")).toBeInTheDocument()
    expect((await dialog()).queryByRole("button", { name: /Retry/ })).toBeNull()
  })

  it("holds a steward's watch where it stands", async () => {
    decide("PROP-629", { id: "stall:checks_failing|rl|m", kind: "stall", on: stuck, choices: [{ id: "stop_watching", label: "Stop watching" }] })
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Stop watching" }))
    await waitFor(() => expect(writes.at(-1)).toEqual(["POST", "/api/workflow-runs/wr-629/steps/watch/action", { action: "stop_watching" }]))
  })

  it("reads before it clears a wait, and not once the loop is broken", async () => {
    const clear = { id: "clear_condition:4", label: "Stop waiting for #12 to merge" }
    decide("PROP-629", { id: "cycle:PROP-629", kind: "cycle", on: undefined, choices: [clear] })
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: clear.label }))
    const asked = await dialog()
    expect(writes).toEqual([["POST", "/api/work-items/PROP-629/act", expect.objectContaining({ decision: "cycle:PROP-629", check: true })]])
    expect(asked.getByRole("button", { name: "Clear it" })).toBeEnabled()
    leaves("PROP-629", { state: "building", lane: "moving" })
    await told()
    expect(asked.getByText("This no longer waits for you.")).toBeInTheDocument()
    expect(asked.getByRole("button", { name: "Clear it" })).toBeDisabled()
    cleanup()
    view = structuredClone(main)
    decide("PROP-629", { id: "cycle:PROP-629", kind: "cycle", on: undefined, choices: [clear] })
    answers["/api/work-items/PROP-629/act"] = { status: 409, body: { error: "No longer: building", item: itemOf("PROP-629") } }
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: clear.label }))
    expect((await screen.findAllByText("No longer: building")).length).toBeGreaterThan(0)
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("leads to another slot's agent, which a stop by task would not stop", async () => {
    decide("PROP-629", { id: "stall:agent_quiet|ex|m", kind: "stall", target: "/agents?task=PROP-629", on: { task_id: "PROP-629", slot: "triage" }, choices: [{ id: "stop_agent", label: "Stop agent" }] })
    open("/mission/PROP-629")
    expect(await screen.findByRole("link", { name: "Stop agent" })).toHaveAttribute("href", "/agents?task=PROP-629")
  })

  it("opens a plan once it was read, and not one that has a verdict", async () => {
    decide("PROP-629", { id: "plan:pl-1@2", kind: "plan", verb: "Open plan", target: "/plans/pl-1", choices: undefined, on: undefined })
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("link", { name: "Open plan: PROP-629" }))
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/plans/pl-1"))
    expect(writes).toEqual([["POST", "/api/work-items/PROP-629/act", expect.objectContaining({ decision: "plan:pl-1@2", check: true })]])
    cleanup()
    answers["/api/work-items/PROP-629/act"] = { status: 409, body: { error: "No longer: building", item: itemOf("PROP-629") } }
    open()
    fireEvent.click(within(await rowOf("PROP-629")).getByRole("link", { name: "Open plan: PROP-629" }))
    expect((await screen.findAllByText("No longer: building")).length).toBeGreaterThan(0)
    expect(screen.getByTestId("where")).toHaveTextContent("/mission")
  })
})

describe("Answer", () => {
  const approval = { id: "ap-1", source: "agent_question", source_key: "k", task_id: "PROP-629", title: "Which database?", details: { questions: [{ id: "q1", question: "Which database?", options: [{ label: "SQLite" }, { label: "Postgres" }] }] }, options: [], blocking: true, status: "pending", revision: 1, created_at: "2026-11-30T05:00:00Z" }
  beforeEach(() => {
    decide("PROP-629", { id: "question:ap-1", kind: "question", verb: "Answer", target: "/agents?approval=ap-1", choices: undefined, on: { id: "ap-1" } })
    gets["/api/approvals?status=pending"] = { approvals: [approval] }
    gets["/api/attention"] = { items: [] }
  })
  const answerIt = async () => fireEvent.click(within(await rowOf("PROP-629")).getByRole("button", { name: "Answer: PROP-629" }))

  it("takes an agent's question in place, off while states are not worked out", async () => {
    open()
    await answerIt()
    const shown = within(await screen.findByRole("dialog"))
    const choice = await shown.findByRole("radio", { name: /Postgres/ })
    const before = view
    late()
    await told()
    expect(choice).toBeDisabled()
    view = before
    await told()
    fireEvent.click(choice)
    fireEvent.click(shown.getByRole("button", { name: "Send answer" }))
    await waitFor(() => expect(writes.at(-1)?.slice(0, 2)).toEqual(["POST", "/api/approvals/ap-1/decision"]))
    expect(writes.at(-1)?.[2]).toMatchObject({ decision: "answer", answers: { q1: ["Postgres"] } })
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("opens the tray for an approval that needs a signature", async () => {
    gets["/api/approvals?status=pending"] = { approvals: [{ ...approval, source: "credential", details: {}, signed: true }] }
    open()
    await answerIt()
    await waitFor(() => expect(getRailStateForTests().wanted).toBe("ap-1"))
    expect(screen.queryByRole("dialog")).toBeNull()
    expect(writes).toHaveLength(1)
  })

  it("answers what an agent posted for the operator, with no way to dismiss it", async () => {
    gets["/api/approvals?status=pending"] = { approvals: [] }
    gets["/api/attention"] = { items: [{ id: "att-1", producer: "operator_items", signal_kind: "operator_question", source_key: "ap-1", source_revision: "3", title: "Which?", reason: "r", category: "agent", urgency: "normal", navigation: { kind: "agent", target: "PROP-629" },
      actions: [{ id: "option_1", label: "The first", kind: "execute" }, { id: "reply", label: "Reply", kind: "execute", requires_text: true }], status: "open", created_at: "2026-11-30T05:00:00Z", updated_at: "2026-11-30T05:00:00Z" }] }
    open()
    await answerIt()
    const shown = within(await screen.findByRole("dialog"))
    fireEvent.click(await shown.findByRole("button", { name: "The first" }))
    await waitFor(() => expect(writes.at(-1)).toEqual(["POST", "/api/attention/att-1/actions/option_1", { expected_revision: "3", confirmed: false, text: "" }]))
    expect(shown.queryByRole("button", { name: "Dismiss" })).toBeNull()
  })
})

describe("Park", () => {
  const stops = [{ act: "cancel_run", id: "wr-629", label: "Cancel the run Review loop" }, { act: "stop_agent", id: "ex-1", label: "Stop the agent (PROP-629)" }]

  it("needs a reason, lists what it stops, and parks as listed", async () => {
    answers["POST /api/work-items/PROP-629/park"] = { status: 200, body: { key: "PROP-629", stops, confirm: "w1", parked: false } }
    open("/mission/PROP-629")
    fireEvent.click(await screen.findByRole("button", { name: "Park…" }))
    const shown = within(screen.getByRole("dialog", { name: "Park PROP-629" }))
    expect(shown.getByRole("button", { name: "Show what it stops" })).toBeDisabled()
    fireEvent.change(shown.getByLabelText("Why"), { target: { value: "Not this week" } })
    fireEvent.click(shown.getByRole("button", { name: "Show what it stops" }))
    const list = await shown.findByRole("list", { name: "What parking stops" })
    expect(within(list).getAllByRole("listitem").map((each) => each.textContent)).toEqual(["Cancel the run Review loop", "Stop the agent (PROP-629)"])
    // Pressing again where the list was asked for, or Enter, only lists again.
    const parks = () => writes.filter(([, , body]) => (body as { confirm?: string }).confirm !== undefined)
    const submit = shown.getByRole("button", { name: "List again" })
    expect(submit).toHaveAttribute("type", "submit")
    expect(shown.getByRole("button", { name: "Park PROP-629" })).toHaveAttribute("type", "button")
    expect(list.closest("[tabindex]")).toHaveFocus()
    fireEvent.click(submit)
    fireEvent.submit(shown.getByLabelText("Why").closest("form")!)
    await waitFor(() => expect(submit).toBeEnabled())
    expect(parks()).toEqual([])
    // It changed meanwhile: listed again, nothing stopped, and the next press
    // stops nothing either.
    const more = [...stops, { act: "end_loop", id: "rl-2", label: "End the review of #9" }]
    answers["POST /api/work-items/PROP-629/park"] = ({ confirm }) => confirm === undefined ? { status: 200, body: { key: "PROP-629", stops: more, confirm: "w2", parked: false } }
      : confirm === "w2" ? { status: 200, body: { key: "PROP-629", stops: more, confirm, parked: true } } : { status: 409, body: { error: "what parking stops has changed" } }
    shown.getByRole("button", { name: "Park PROP-629" }).focus()
    fireEvent.click(shown.getByRole("button", { name: "Park PROP-629" }))
    expect(await shown.findByText("End the review of #9")).toBeInTheDocument()
    expect(shown.getByText(/changed meanwhile/)).toBeInTheDocument()
    await waitFor(() => expect(submit).toBeEnabled())
    expect(shown.getByRole("button", { name: "Park PROP-629" })).toBeDisabled()
    expect(shown.getByRole("list", { name: "What parking stops" }).closest("[tabindex]")).toHaveFocus()
    fireEvent.click(submit)
    await waitFor(() => expect(shown.getByRole("button", { name: "Park PROP-629" })).toBeEnabled())
    expect(shown.queryByText(/changed meanwhile/)).toBeNull()
    late()
    await told()
    expect(shown.getByRole("button", { name: "Park PROP-629" })).toBeDisabled()
    view = structuredClone(main)
    await told()
    fireEvent.click(shown.getByRole("button", { name: "Park PROP-629" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(writes.at(0)).toEqual(["POST", "/api/work-items/PROP-629/park", { reason: "Not this week" }])
    expect(writes.at(-1)).toEqual(["POST", "/api/work-items/PROP-629/park", { reason: "Not this week", confirm: "w2" }])
  })

  it("is offered for nothing that is done or away", async () => {
    change(LEG731, () => ({ worker: { instance_id: "w", name: "vm-1" } }))
    open(`/mission/${LEG731}`)
    await screen.findByRole("heading", { level: 1 })
    expect(screen.queryByRole("button", { name: "Park…" })).toBeNull()
  })
})
