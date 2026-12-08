import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ShippingPage } from "../ShippingPage"
import { MissionControlPage } from "../MissionControlPage"
import mission from "../../lib/__tests__/fixtures/mission.json"
import missionBehind from "../../lib/__tests__/fixtures/mission-github-behind.json"
import shipping from "../../lib/__tests__/fixtures/shipping.json"
import { decisionContext, stateText } from "../../lib/mission"
import type { ShippingLoop } from "../../lib/shipping"
import type { WorkDecision, WorkView } from "../../lib/workItems"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"

// Shipping reads the state engine (LEG-747): shipping.json is the rows of
// Mission Control's own fixture's items as the API serves them
// (TestShippingAndMissionControlSayTheSame).

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", async (original) => ({ ...await original<object>(), apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useTokenUsage", () => ({ useLoopUsage: () => ({}) }))
vi.mock("../../hooks/useNavigationSummary", () => ({ useNavigationSummary: () => ({}) }))

let view: WorkView
let loops: ShippingLoop[]
let writes: [string, string, Record<string, unknown> | undefined][]
let refused: { status: number; body: unknown } | null

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-11-30T05:21:10Z"))
  view = structuredClone(mission) as unknown as WorkView
  loops = structuredClone(shipping.loops) as unknown as ShippingLoop[]
  writes = []
  refused = null
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(init.body as string) as Record<string, unknown> : undefined
    if (path === "/api/shipping/refresh") return Promise.resolve(json({ loops, refreshed_at: "2026-11-30T05:21:10Z" }))
    if (init?.method) {
      writes.push([init.method, path, body])
      if (refused) return Promise.resolve(json(refused.body, refused.status))
      const loop = loops.find((each) => path.includes(`/${each.work?.task_id}/act`))
      return Promise.resolve(json({ decision: { ...loop?.work?.decision, waiting: { id: 4 } }, item: {} }))
    }
    if (path === "/api/work-items") return Promise.resolve(json(view))
    if (path === "/api/shipping") return Promise.resolve(json({ loops }))
    return Promise.resolve(json({}))
  })
})
afterEach(() => { cleanup(); apiFetch.mockReset(); vi.restoreAllMocks() })

const open = () => renderWithQueryClient(<MemoryRouter><ShippingPage /></MemoryRouter>)
const rowOf = async (pull: string) => (await screen.findByRole("link", { name: pull })).closest("li")!
const decide = (task: string, over: Partial<WorkDecision>) => { loops = loops.map((each) => each.task?.id === task ? { ...each, work: { ...each.work!, decision: { ...each.work!.decision!, ...over } } } : each) }

describe("Shipping and Mission Control", () => {
  it("draw one state, one reason and one button of an item", async () => {
    renderWithQueryClient(<MemoryRouter><MissionControlPage /></MemoryRouter>)
    await screen.findByText("LEG-731", { selector: "li *" })
    const onMission = document.body.textContent ?? ""
    const buttons = screen.getAllByRole("button").concat(screen.getAllByRole("link")).map((each) => each.getAttribute("aria-label") ?? each.textContent)
    cleanup()
    open()
    for (const loop of loops.filter((each) => each.work)) {
      const item = view.items.find((each) => each.task_id === loop.task!.id)!
      const row = await rowOf(`#${loop.layers[0].number}`)
      expect(row).toHaveTextContent(stateText(item))
      const why = item.decision?.reason ?? item.reason!
      expect(row).toHaveTextContent(why)
      if (item.lane === "needs_you") {
        expect(onMission).toContain(decisionContext(item))
        const name = `${item.decision!.verb}: ${item.key}${/^Merge|^Review/.test(item.decision!.verb) ? ", in a new tab" : ""}`
        expect(buttons).toContain(name)
        expect(await within(row).findByLabelText(name)).toBeInTheDocument()
      }
    }
    // PROP-629 and AG-11041 wait for the operator on both; LEG-731 is ready
    // to merge, a section of its own on Shipping.
    expect(screen.getByRole("link", { name: "2 wait for you" })).toHaveAttribute("href", "#shipping-you")
    expect(screen.getByRole("link", { name: "1 ready to merge" })).toHaveAttribute("href", "#shipping-ready")
  })

  it("acts by the same press, and the row waits for the truth", async () => {
    open()
    const row = await rowOf("#511")
    const merge = await within(row).findByRole("link", { name: /^Merge #511/ })
    expect(merge).toHaveAttribute("href", "https://github.com/cpave3/legato/pull/511")
    await waitFor(() => expect(merge).not.toHaveAttribute("aria-disabled"))
    decide("LEG-731", { waiting: { id: 4, since: "2026-11-30T05:21:08Z", until: "2026-11-30T05:31:08Z", text: "Opened on GitHub. This row leaves when GitHub says #511 is merged." } })
    fireEvent.click(merge)
    expect(await within(row).findByText(/This row leaves when GitHub says/)).toBeInTheDocument()
    expect(writes).toEqual([["POST", "/api/work-items/LEG-731/act", expect.objectContaining({ decision: "merge:cpave3/legato#511", verb: "Merge #511" })]])
    expect(row).toHaveTextContent("Ready to merge")
  })

  it("opens a stuck review's choices, and says what changed under a press", async () => {
    open()
    const row = await rowOf("#2203")
    const button = within(row).getByRole("button", { name: "Decide: PROP-629" })
    await waitFor(() => expect(button).toBeEnabled())
    refused = { status: 409, body: { error: "No longer: review pass 6 is under way", item: view.items.find((each) => each.task_id === "PROP-629") } }
    fireEvent.click(button)
    expect(await screen.findByRole("status")).toHaveTextContent("No longer: review pass 6 is under way")
    refused = null
    loops = loops.map((each) => ({ ...each, work: each.work && { ...each.work, as_of: "2026-11-30T05:21:20Z" } }))
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    await waitFor(() => expect(within(row).getByRole("button", { name: "Decide: PROP-629" })).not.toHaveAttribute("aria-disabled", "true"))
    fireEvent.click(within(row).getByRole("button", { name: "Decide: PROP-629" }))
    const dialog = await screen.findByRole("dialog", { name: "PROP-629: Decide" })
    expect(within(dialog).getByRole("button", { name: "Run another pass" })).toBeInTheDocument()
    expect(within(dialog).queryByText("This no longer waits for you.")).toBeNull()
  })

  it("keeps the focus on the loop that was pressed, of two with one item", async () => {
    const lead = loops.find((each) => each.loop_id === "rl-731")!
    loops = [lead, { ...lead, loop_id: "rl-other", layers: [{ ...lead.layers[0], number: 520 }] }]
    open()
    const merge = () => within(screen.getByRole("link", { name: "#520" }).closest("li")!).getByLabelText(/LEG-731/, { selector: "[data-keep^='act:']" })
    await rowOf("#520")
    await waitFor(() => expect(merge()).not.toHaveAttribute("aria-disabled"))
    merge().focus()
    decide("LEG-731", { waiting: { id: 4, since: "", until: "", text: "Opened on GitHub." } })
    fireEvent.click(merge())
    expect(await screen.findAllByText("Opened on GitHub.")).toHaveLength(2)
    expect(merge()).toHaveFocus()
    loops = [...loops].reverse()
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    await waitFor(() => expect(screen.getAllByRole("listitem")[0]).toHaveTextContent("#520"))
    expect(merge()).toHaveFocus()
  })

  it("asks nothing of the work, and says nothing is wrong, where a server knows no states", async () => {
    loops = loops.map((each) => ({ ...each, work: undefined, untied: undefined }))
    apiFetch.mockImplementation((_: string, path: string) => Promise.resolve(path === "/api/shipping" ? json({ loops }) : path === "/api/work-items" ? new Response("not_found", { status: 404 }) : json({})))
    open()
    await rowOf("#511")
    expect(screen.queryByText(/did not say where work stands/)).toBeNull()
    expect(apiFetch.mock.calls.map(([, path]) => path as string)).not.toContain("/api/work-items")
  })

  it("is off while Legato works out no states, dialogs included", async () => {
    open()
    const button = within(await rowOf("#2203")).getByRole("button", { name: "Decide: PROP-629" })
    await waitFor(() => expect(button).toBeEnabled())
    fireEvent.click(button)
    const dialog = await screen.findByRole("dialog")
    view = { ...view, sources: view.sources.map((source) => ({ ...source, behind: true })) }
    refused = { status: 502, body: { error: "where this work stands could not be read" } }
    fireEvent.click(within(dialog).getByRole("button", { name: "Run another pass" }))
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Run another pass" })).toBeDisabled())
    expect(screen.getByText("Legato stopped working out states at 05:21.", { exact: false })).toBeInTheDocument()
    expect(within(await rowOf("#511")).getByLabelText("Merge #511: LEG-731")).toBeDisabled()
  })

  it("says a last known state as such, and checks it", async () => {
    view = structuredClone(missionBehind) as unknown as WorkView
    decide("LEG-731", { last_known: true })
    loops = loops.map((each) => each.task?.id === "LEG-731" ? { ...each, work: { ...each.work!, behind: ["github"] } } : each)
    open()
    const row = await rowOf("#511")
    expect(row).toHaveTextContent("Last known")
    await waitFor(() => expect(row).toHaveTextContent("04:57: #511 is ready to merge"))
    expect(within(row).getByRole("button", { name: "Check #511: LEG-731" })).toBeInTheDocument()
    expect(within(row).queryByRole("link", { name: /^Merge/ })).toBeNull()
  })

  it("says a loop is tied to no work, and has its card chosen", async () => {
    open()
    const row = await rowOf("#505")
    expect(row).toHaveTextContent("Not tied to any work")
    expect(row).toHaveTextContent("Reviewing · pass 2 of 5")
    const choose = within(row).getByRole("button", { name: "Choose a card for cpave3/legato #505" })
    await waitFor(() => expect(choose).toBeEnabled())
    fireEvent.click(choose)
    expect(await screen.findByRole("dialog", { name: "Choose a card" })).toHaveTextContent("Review loop rl-untied")
    await act(async () => { await Promise.resolve() })
  })

  it("shows an item's state on each of its loops, each with its own decisions", async () => {
    const lead = loops.find((each) => each.loop_id === "rl-731")!
    const own = { id: "stuck_review:rl-other", kind: "stuck_review", verb: "Decide", target: "/workflows/runs/wr-other", reason: "The review stopped: out of passes", choices: [{ id: "another_pass", label: "Run another pass" }], on: { run_id: "wr-other", step: "wait", loop_id: "rl-other" } }
    loops = [lead, { ...lead, loop_id: "rl-other", layers: [{ ...lead.layers[0], number: 520, url: "https://github.com/cpave3/legato/pull/520" }], phase: "stuck", work: { ...lead.work!, also: [own] } }]
    open()
    const [one, other] = [await rowOf("#511"), await rowOf("#520")]
    for (const row of [one, other]) expect(row).toHaveTextContent("#511 is ready to merge")
    expect(one).not.toHaveTextContent("Also:")
    expect(other).toHaveTextContent("Also: The review stopped: out of passes")
    await waitFor(() => expect(within(other).getByRole("button", { name: "Decide" })).toBeEnabled())
    fireEvent.click(within(other).getByRole("button", { name: "Decide" }))
    expect(await screen.findByRole("dialog", { name: "LEG-731: Decide" })).not.toHaveTextContent("This no longer waits for you.")
  })
})
