import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes, useLocation, useNavigate, type NavigateFunction } from "react-router-dom"
import userEvent from "@testing-library/user-event"
import { useEffect } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { Layout } from "../shell/Layout"
import { ToastProvider } from "../ToastProvider"
import { useToast } from "../../hooks/useToast"
import { queryKeys } from "../../lib/query"
import { openNeedsYou, resetRailState, showApproval } from "../../lib/railState"

const { state } = vi.hoisted(() => ({
  state: {
    summary: { agents: 0, attention: 0, review: 0, plans: 0, workflow_attention: 0, learning: 0 } as Record<string, unknown>,
    connected: true,
    lost: false,
    servers: [] as { name: string; url: string }[],
    setActiveServer: (() => {}) as (url: string) => void,
  },
}))

vi.mock("../../hooks/useNavigationSummary", () => ({ useNavigationSummary: () => ({ data: state.summary }) }))
const socket = vi.hoisted(() => {
  const handlers = new Set<(message: Record<string, string>) => void>()
  return { handlers, subscribe: (handler: (message: Record<string, string>) => void) => { handlers.add(handler); return () => { handlers.delete(handler) } } }
})
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => ({ connected: state.connected, lost: state.lost, subscribe: socket.subscribe }) }))
const ranSet = { id: "cs-1", approval_id: "ap-1", task_id: "R1", reason: "Rename the task", state: "done", by: "auto: reeve.levels.change", at: "2026-12-24T10:00:00Z" }
vi.mock("../../lib/reeve", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/reeve")>()),
  fetchReeveAuto: () => Promise.resolve({ recent: [ranSet] }),
}))
// The tint comes from the settings; these pages are not tinted.
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: undefined }) }))
vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ servers: state.servers, activeServerName: "Local", baseUrl: "", setActiveServer: state.setActiveServer }),
}))
vi.mock("../attention/NeedsYouSheet", () => ({ NeedsYouSheet: ({ onClose }: { onClose: () => void }) => <div role="dialog" aria-label="Attention"><button onClick={onClose}>Close</button></div> }))
vi.mock("../attention/NeedsYouRail", () => ({ NeedsYouRail: () => null }))
vi.mock("../PlanApprovalModal", () => ({ PlanApprovalModal: () => null }))
vi.mock("../OfflineDialog", () => ({ OfflineDialog: () => null }))
vi.mock("../approvals/ApprovalTray", () => ({ ApprovalTray: () => <section aria-label="Approvals" />, ApprovalFocus: () => null, useApprovalLink: () => {} }))
const railView = vi.hoisted(() => ({ current: { items: [] as unknown[], hidden: 0, hiddenNames: [] as string[] } }))
vi.mock("../../lib/needsYou", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/needsYou")>()),
  fetchRailAttention: () => Promise.resolve(railView.current),
}))
vi.mock("../../hooks/useAgentSelection", () => ({ AgentSelectionProvider: ({ children }: { children: React.ReactNode }) => children, useAgentSelection: () => ({ selectedAgentId: null }) }))

function renderAt(entry: string) {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <Routes>
        <Route element={<Layout />}>
          <Route path="*" element={<h1>Page</h1>} />
        </Route>
      </Routes>
    </MemoryRouter>,
  )
}

const rail = () => screen.getByRole("navigation", { name: "Primary" })
const tabs = () => screen.getByRole("navigation", { name: "Primary navigation" })

beforeEach(() => {
  state.summary = { agents: 0, attention: 0, review: 0, plans: 0, workflow_attention: 0, learning: 0 }
  state.connected = true
  state.lost = false
  state.servers = []
  state.setActiveServer = vi.fn()
  localStorage.clear()
})

afterEach(cleanup)

describe("the rail", () => {
  it("lists the sections in the design's groups, with Settings at the foot", () => {
    renderAt("/board")

    const names = within(rail()).getAllByRole("link").map((link) => link.textContent)
    expect(names).toEqual(["Mission", "Agents", "Ensemble", "Board", "Review", "Shipping", "Plans", "Designs", "Workflows", "Macros", "Knowledge", "Learning", "Reports", "Remote", "Audit", "Settings"])
    expect(within(rail()).getAllByRole("separator")).toHaveLength(3)
    expect(within(rail()).getByRole("link", { name: "Board" }).getAttribute("aria-current")).toBe("page")
  })

  it("opens the agents as tiles from Ensemble, which is current only there", () => {
    state.summary.agents = 2
    renderAt("/agents?view=ensemble")

    const ensemble = within(rail()).getByRole("link", { name: "Ensemble: 2 non-idle" })
    expect(ensemble.getAttribute("href")).toBe("/agents?view=ensemble")
    expect(ensemble.getAttribute("aria-current")).toBe("page")
    expect(within(rail()).getByRole("link", { name: "Agents" }).getAttribute("aria-current")).toBeNull()
  })

  it("counts what waits in each section", () => {
    state.summary = { agents: 0, attention: 24, review: 1, plans: 8, workflow_attention: 3, learning: 5, mission: { min: 4, max: 4 } }
    renderAt("/board")

    const mission = within(rail()).getByRole("link", { name: "Mission: 4 need you" })
    expect(mission.getAttribute("href")).toBe("/mission")
    expect(within(mission).getByText("4")).toBeTruthy()
    expect(within(rail()).getByRole("link", { name: "Review: 1 to review" })).toBeTruthy()
    expect(within(rail()).getByRole("link", { name: "Plans: 8 to decide" })).toBeTruthy()
    expect(within(rail()).getByRole("link", { name: "Workflows: 3 need attention" })).toBeTruthy()
    expect(within(within(rail()).getByRole("link", { name: "Learning: 5 to decide" })).getByText("5")).toBeTruthy()
  })

  it.each([
    [{ min: 1, max: 4 }, "Mission: 1+ need you", "1+"],
    [{ min: 0, max: 2 }, "Mission: 0+ need you", "0+"],
    [{ min: 0, max: 0 }, "Mission", ""],
    [undefined, "Mission", ""],
  ])("counts Needs you on Mission as a range while some are last known", (mission, name, badge) => {
    state.summary = { ...state.summary, mission }
    renderAt("/board")
    expect(within(rail()).getByRole("link", { name }).textContent).toBe(`Mission${badge}`)
  })

  it("has no slot or count for the list of every Attention item", () => {
    state.summary = { ...state.summary, attention: 24 }
    renderAt("/attention?view=all")
    expect(within(rail()).queryByRole("link", { name: /Attention/ })).toBeNull()
    expect(within(rail()).queryByText("24")).toBeNull()
  })

  it("says whether the page is in touch with Legato", () => {
    renderAt("/board")
    expect(within(rail()).getByText("Synced")).toBeTruthy()
  })

  it("says when it is not, once the connection is lost", () => {
    state.connected = false
    state.lost = true
    renderAt("/board")
    expect(within(rail()).getByText("Offline")).toBeTruthy()
  })

  it("keeps saying Synced while it reconnects", () => {
    state.connected = false
    renderAt("/board")
    expect(within(rail()).getByText("Synced")).toBeTruthy()
  })
})

describe("the phone's tab bar", () => {
  it("keeps five tabs, Mission first with its count, and the Attention count on More", () => {
    state.summary = { agents: 2, attention: 10, review: 1, plans: 8, workflow_attention: 0, learning: 3, rail: 4, peer_approvals: 1, mission: { min: 1, max: 3 } }
    renderAt("/mission")

    const names = within(tabs()).getAllByRole("link").map((link) => link.getAttribute("aria-label"))
    expect(names).toEqual(["Mission: 1+ need you", "Board", "Agents: 2 non-idle", "Review: 1 to review"])
    expect(within(tabs()).getByRole("link", { name: /Mission/ }).getAttribute("aria-current")).toBe("page")
    const more = within(tabs()).getByRole("button", { name: "More, Attention: 5" })
    expect(within(more).getByText("5")).toBeTruthy()
    expect(within(tabs()).queryByRole("button", { name: /Needs you/ })).toBeNull()
  })
})

describe("the More sheet", () => {
  it.each([
    [{ rail: 4, peer_approvals: 1 }, 5],
    [{ peer_approvals: 103 }, 103],
    [{}, 0],
  ] as const)("shows the bell count in More for %o", (counts, expected) => {
    state.summary = { ...state.summary, attention: 24, ...counts }
    renderAt("/board")
    fireEvent.click(within(tabs()).getByRole("button", { name: /^More/ }))
    const button = screen.getByRole("button", { name: `Attention: ${expected}` })
    expect(button.textContent).toBe(`Attention${expected || ""}`)
  })

  it("groups the other sections as the design does", () => {
    state.summary.plans = 8
    state.summary.learning = 2
    renderAt("/board")
    fireEvent.click(within(tabs()).getByRole("button", { name: /More/ }))
    const sheet = screen.getByRole("dialog", { name: "More" })

    const queues = within(sheet).getByRole("group", { name: "Queues" })
    expect(within(queues).getAllByRole("link").map((link) => link.textContent)).toEqual(["Shipping", "Plans8", "Designs", "Learning2"])
    const tools = within(sheet).getByRole("group", { name: "Tools" })
    expect(within(tools).getAllByRole("link").map((link) => link.textContent)).toEqual(["Workflows", "Macros", "Knowledge", "Reports", "Remote", "Audit"])
    expect(within(sheet).getByRole("link", { name: "Pair with QR code" }).getAttribute("href")).toBe("/settings?pair=qr")
    expect(within(sheet).getByRole("link", { name: "All settings" }).getAttribute("href")).toBe("/settings")
  })

  it("switches the settings it shows, as Settings does", () => {
    renderAt("/board")
    fireEvent.click(within(tabs()).getByRole("button", { name: /More/ }))
    const sheet = screen.getByRole("dialog", { name: "More" })

    const detection = within(sheet).getByRole("switch", { name: "Prompt detection" })
    expect(detection.getAttribute("aria-checked")).toBe("true")
    fireEvent.click(detection)
    expect(localStorage.getItem("legato:prompt-detection")).toBe("false")
    expect(detection.getAttribute("aria-checked")).toBe("false")

    fireEvent.click(within(sheet).getByRole("switch", { name: "Animated agent activity" }))
    expect(localStorage.getItem("legato:animated-agent-activity")).toBe("false")
  })

  it("names the server in use and switches to another", () => {
    state.servers = [{ name: "Laptop", url: "http://laptop:3080" }]
    renderAt("/board")
    fireEvent.click(within(tabs()).getByRole("button", { name: /More/ }))
    const sheet = screen.getByRole("dialog", { name: "More" })

    expect(within(sheet).getByText("Local")).toBeTruthy()
    fireEvent.click(within(sheet).getByRole("button", { name: "Switch server" }))
    fireEvent.click(within(sheet).getByRole("button", { name: "Laptop" }))
    expect(state.setActiveServer).toHaveBeenCalledWith("http://laptop:3080")
  })
})


describe("the Attention sheet", () => {
  const waiting = { id: "a1", producer: "agents", signal_kind: "agent_waiting", source_key: "ex-1", source_revision: "1", title: "Waiting", reason: "", category: "agent", urgency: "normal", task_id: "task-9" }
  function at(width: number, { page = <h1>Page</h1>, entry = "/board", items = [waiting] } = {}) {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query === "(max-width: 767px)" && width < 768, media: query,
      addEventListener: () => {}, removeEventListener: () => {},
    }))
    railView.current = { items, hidden: 0, hiddenNames: [] }
    state.summary = { ...state.summary, rail: items.length }
    return render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[entry]}>
          <Routes><Route element={<Layout />}><Route path="*" element={page} /></Route></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    )
  }
  afterEach(() => vi.unstubAllGlobals())

  it("opens Attention even when nothing waits and shows no zero badge", async () => {
    const user = userEvent.setup()
    at(390, { items: [] })
    await user.click(within(tabs()).getByRole("button", { name: "More" }))
    const button = screen.getByRole("button", { name: "Attention: 0" })
    expect(button.textContent).toBe("Attention")
    await user.click(button)
    expect(await screen.findByRole("dialog", { name: "Attention" })).toBeTruthy()
  })

  it("opens and reopens Attention from More without leaving the current page", async () => {
    function Page() {
      const { key, pathname, search, hash } = useLocation()
      return <h1>{key}{pathname}{search}{hash}</h1>
    }
    const user = userEvent.setup()
    at(390, { page: <Page />, entry: "/board?filter=x#here" })
    const location = screen.getByRole("heading").textContent
    const attention = () => screen.findByRole("dialog", { name: "Attention" })
    const close = async () => user.click(within(await attention()).getByRole("button", { name: "Close" }))
    expect(screen.queryByRole("dialog")).toBeNull()

    const more = within(tabs()).getByRole("button", { name: "More, Attention: 1" })
    for (let i = 0; i < 2; i++) {
      await user.click(more)
      const menu = screen.getByRole("dialog", { name: "More" })
      await user.click(within(menu).getByRole("button", { name: "Attention: 1" }))
      await attention()
      expect(menu.isConnected).toBe(false)
      expect(more.getAttribute("aria-expanded")).toBe("false")
      expect(screen.getByRole("heading").textContent).toBe(location)
      await close()
      expect(screen.queryByRole("dialog")).toBeNull()
      expect(screen.getByRole("heading").textContent).toBe(location)
    }
  })

  it("closes on any navigation, the same page with another search included, but not on one a page makes of its own", async () => {
    const taken = vi.fn<(navigate: NavigateFunction) => void>()
    function Page() {
      const navigate = useNavigate()
      useEffect(() => taken(navigate), [navigate])
      return <h1>Page</h1>
    }
    const go: NavigateFunction = ((to: string, options?: object) => taken.mock.lastCall![0](to, options)) as NavigateFunction
    at(390, { page: <Page /> })
    const open = () => screen.queryByRole("dialog", { name: "Attention" })
    const reopen = async () => { act(() => openNeedsYou()); await waitFor(() => expect(open()).not.toBeNull()) }
    await reopen()
    // A page that keeps its filter in the address.
    await act(async () => { await go("/board?filter=x", { replace: true }) })
    expect(open()).not.toBeNull()
    await act(async () => { await go("/board?highlight_task=T-1") })
    await waitFor(() => expect(open()).toBeNull())
    await reopen()
    // A link to where the page is already.
    await act(async () => { await go("/board?highlight_task=T-1", { replace: true }) })
    await waitFor(() => expect(open()).toBeNull())
    // A link to an approval opens it, and its address is put right after.
    await act(async () => { await go("/board?approval=ap-1") })
    await waitFor(() => expect(open()).not.toBeNull())
  })

  it("never opens by itself on a wider screen", async () => {
    at(1280)
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(screen.queryByRole("dialog", { name: "Attention" })).toBeNull()
  })
})

describe("toasts and the Attention sheet", () => {
  const waiting = { id: "a1", producer: "agents", signal_kind: "agent_waiting", source_key: "ex-1", source_revision: "1", title: "Waiting", reason: "", category: "agent", urgency: "normal", task_id: "task-9" }
  let client: QueryClient
  function Page() {
    const { addToast } = useToast()
    return (
      <>
        {(["success", "error", "info"] as const).map((kind) => <button key={kind} onClick={() => addToast(`A ${kind} toast`, kind)}>{kind}</button>)}
        <button onClick={() => showApproval("ap-7")}>Answer</button>
      </>
    )
  }
  async function at(width: number, entry = "/board") {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query === "(max-width: 767px)" && width < 768, media: query,
      addEventListener: () => {}, removeEventListener: () => {},
    }))
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const view = () => (
      <QueryClientProvider client={client}>
        <ToastProvider>
          <MemoryRouter initialEntries={[entry]}>
            <Routes><Route element={<Layout />}><Route path="*" element={<Page />} /></Route></Routes>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    )
    const { rerender } = render(view())
    await settle()
    return () => rerender(view())
  }
  const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)) })
  const sheet = () => screen.queryByRole("dialog", { name: "Attention" })
  const toast = (kind: string) => fireEvent.click(screen.getByRole("button", { name: kind }))
  // A Reeve change set that ran without asking, as the server says it.
  const ran = async () => {
    act(() => socket.handlers.forEach((handler) => handler({ type: "approvals_changed", kind: "approved", item_id: "ap-1" })))
    await settle()
  }

  beforeEach(() => {
    resetRailState()
    railView.current = { items: [], hidden: 0, hiddenNames: [] }
  })
  afterEach(() => vi.unstubAllGlobals())

  it.each(["success", "error", "info"])("a phone shows no %s toast, and the sheet stays closed", async (kind) => {
    await at(390)
    toast(kind)
    await settle()
    expect(screen.queryByText(`A ${kind} toast`)).toBeNull()
    expect(sheet()).toBeNull()
  })

  it("a phone shows no notice of a change set that ran without asking, and the sheet stays closed", async () => {
    await at(390)
    await ran()
    expect(screen.queryByText("Rename the task")).toBeNull()
    expect(sheet()).toBeNull()
  })

  it.each([
    ["approval", "/mission"],
    ["operator_question", "/board"],
    ["plan_decision", "/plans"],
    ["workflow_manual_gate", "/agents"],
  ])("a new %s leaves the phone sheet closed on %s", async (signal_kind, path) => {
    const refresh = await at(390, path)
    expect(sheet()).toBeNull()
    railView.current = { ...railView.current, items: [{ ...waiting, signal_kind }] }
    act(() => client.setQueryData(queryKeys.railAttention(""), railView.current))
    state.summary.rail = 1
    refresh()
    expect(within(tabs()).getByRole("button", { name: "More, Attention: 1" })).toBeTruthy()
    await settle()
    expect(sheet()).toBeNull()
  })

  it("on a phone a card's Answer opens the sheet", async () => {
    await at(390)
    fireEvent.click(screen.getByRole("button", { name: "Answer" }))
    expect(sheet()).not.toBeNull()
  })

  it("on a phone a link to an approval opens the sheet", async () => {
    await at(390, "/board?approval=ap-7")
    expect(sheet()).not.toBeNull()
  })

  it("a wider screen shows both, and no sheet", async () => {
    await at(1280)
    toast("error")
    await ran()
    expect(screen.getByText("A error toast")).toBeTruthy()
    expect(screen.getByText("Rename the task")).toBeTruthy()
    expect(sheet()).toBeNull()
  })
})
