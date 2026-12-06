import { describe, it, expect, vi, beforeEach, afterEach } from "vitest"
import { render, screen, waitFor, fireEvent, cleanup, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { MemoryRouter as Router, Route, Routes } from "react-router-dom"

const mockExecute = vi.fn().mockResolvedValue(undefined)
const mockDismiss = vi.fn().mockResolvedValue(undefined)
const mockRefresh = vi.fn().mockResolvedValue(undefined)
const client = new QueryClient()
const reads = vi.spyOn(client, "invalidateQueries")
function MemoryRouter({ children, initialEntries }: { children: ReactNode; initialEntries?: string[] }) {
  return <QueryClientProvider client={client}><Router initialEntries={initialEntries}>{children}</Router></QueryClientProvider>
}
let mockData: unknown[] = []
let mockLoading = false
let mockError: string | null = null
let mockSetupIncomplete = false

function item(overrides: Record<string, unknown> = {}) {
  return {
    id: "att-plan", producer: "plans", signal_kind: "plan_decision", source_key: "pl-1", source_revision: "1",
    title: "Add search", reason: "Plan is awaiting your decision", category: "approval",
    urgency: "high", navigation: { kind: "plan", target: "pl-1" },
    actions: [
      { id: "open", label: "Open plan", kind: "navigate" },
      { id: "approve", label: "Approve plan", kind: "execute", requires_confirmation: true },
    ],
    status: "open", created_at: "2026-07-28T10:00:00Z", updated_at: "2026-07-28T10:00:00Z",
    ...overrides,
  }
}

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: { setup_incomplete: mockSetupIncomplete } }) }))
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => ({ subscribe: () => () => {} }) }))
vi.mock("../../hooks/useAttention", () => ({
  useAttention: () => ({ data: mockData, loading: mockLoading, error: mockError, dataUpdatedAt: 0, refreshing: false, refresh: mockRefresh }),
}))
vi.mock("../../lib/attention", () => ({
  fetchAttention: vi.fn(),
  executeAttentionAction: (...args: unknown[]) => mockExecute(...args),
  dismissAttentionItem: (...args: unknown[]) => mockDismiss(...args),
}))

const mockStartReeve = vi.fn()
vi.mock("../../lib/reeve", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/reeve")>()),
  fetchReeve: () => Promise.resolve({ history: [], folder: "/r" }),
  startReeve: (...a: unknown[]) => mockStartReeve(...a),
}))

describe("AttentionPage", () => {
  afterEach(() => cleanup())
  beforeEach(() => {
    vi.clearAllMocks()
    mockData = [item()]
    mockLoading = false
    mockError = null
    mockSetupIncomplete = false
  })

  it("puts each tier in its part, and draws no part with nothing in it", async () => {
    mockData = [
      item({ tier: "needs_you" }),
      item({ id: "att-alert", producer: "restart", signal_kind: "restart_rolled_back", tier: "alert", title: "A restart was rolled back", actions: [] }),
      item({ id: "att-review", producer: "reviews", signal_kind: "review_ready", tier: "fyi", title: "Review dashboard", reason: "Ready for your review", navigation: { kind: "review", target: "rt-1" }, actions: [{ id: "open", label: "Open review", kind: "navigate" }] }),
    ]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)

    const title = screen.getByRole("heading", { level: 1 })
    expect(title.textContent).toBe("Attention")
    expect(within(screen.getByRole("region", { name: /Also waiting/ })).getByText("Add search")).toBeTruthy()
    expect(within(screen.getByRole("region", { name: /Alerts/ })).getByText("A restart was rolled back")).toBeTruthy()
    expect(within(screen.getByRole("region", { name: /For information/ })).getByText("Review dashboard")).toBeTruthy()
    expect(screen.queryByRole("region", { name: /Asked now|Decisions/ })).toBeNull()
    expect(within(title.parentElement!).getByText("3")).toBeTruthy()
  })

  it("lists a signal it does not know", async () => {
    mockData = [item({ signal_kind: "future_signal", title: "Future work" })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(within(screen.getByRole("region", { name: /Also waiting/ })).getByText("Future work")).toBeTruthy()
  })

  it("renders an item whose actions are missing", async () => {
    mockData = [item({ id: "att-r", title: "Approval devices were reset", signal_kind: "devices_reset", actions: null })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByText("Approval devices were reset")).toBeTruthy()
  })

  it("renders every source-owned executable action", async () => {
    mockData = [item({ actions: [
      { id: "confirm", label: "Confirm", kind: "execute", requires_confirmation: true },
      { id: "skip", label: "Skip", kind: "execute", requires_confirmation: true },
      { id: "open", label: "Open workflow", kind: "navigate" },
    ] })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByRole("button", { name: "Confirm" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "Skip" })).toBeTruthy()
    expect(screen.getByRole("link", { name: /Open workflow/ })).toBeTruthy()
  })

  it("offers a stuck review loop's Run another pass and End, asking before End", async () => {
    mockData = [item({ id: "att-loop", producer: "workflows", signal_kind: "workflow_review_stuck", source_key: "wr-1:review", title: "Review loop on acme/widget#12",
      reason: "Review loop stuck: the review reached its limit of 3 passes", navigation: { kind: "workflow_run", target: "wr-1" },
      actions: [
        { id: "open", label: "Open run", kind: "navigate" },
        { id: "another_pass", label: "Run another pass", kind: "execute" },
        { id: "end", label: "End", kind: "execute", requires_confirmation: true, confirmation: "End the review loop as stuck?" },
      ] })]
    const native = vi.spyOn(window, "confirm")
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByText("Review loop stuck: the review reached its limit of 3 passes")).toBeTruthy()
    expect(screen.getByRole("button", { name: "Run another pass" })).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "End" }))
    const asked = screen.getByRole("dialog", { name: "End the review loop as stuck?" })
    expect(mockExecute).not.toHaveBeenCalled()
    fireEvent.click(within(asked).getByRole("button", { name: "End" }))
    await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-loop", "end", "1", { confirmed: true }))
    expect(native).not.toHaveBeenCalled()
    native.mockRestore()
  })

  it("executes the primary action and refreshes", async () => {
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Approve plan" }))
    await waitFor(() => {
      expect(mockExecute).toHaveBeenCalledWith("", "att-plan", "approve", "1", { confirmed: true })
      expect(reads).toHaveBeenCalledWith({ queryKey: ["", "attention"] })
    })
  })

  it("dismisses an item and refreshes", async () => {
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }))
    await waitFor(() => {
      expect(mockDismiss).toHaveBeenCalledWith("", "att-plan", "1")
      expect(reads).toHaveBeenCalledWith({ queryKey: ["", "attention"] })
    })
  })

  it("shows action conflicts without hiding the dashboard", async () => {
    mockDismiss.mockRejectedValueOnce(new Error("attention item changed; refresh and try again"))
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }))
    expect((await screen.findByRole("alert")).textContent).toContain("attention item changed")
    expect(screen.getByText("Add search")).toBeTruthy()
  })

  it("says setup is not finished instead of all clear while it is not", async () => {
    mockData = []
    mockSetupIncomplete = true
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.queryByText("Nothing waits for you")).toBeNull()
    expect(screen.getByRole("status").textContent).toMatch(/Setup is not finished/)
    expect(screen.getByRole("button", { name: "Open the setup checklist" })).toBeTruthy()
  })

  it("says that nothing waits when empty", async () => {
    mockData = []
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByText("Nothing waits for you")).toBeTruthy()
    expect(screen.queryByRole("region")).toBeNull()
  })

  it("shows Argus's cases with a link to the case and to the task that owns it", async () => {
    mockData = [
      item({
        id: "att-case", producer: "argus", signal_kind: "argus_case", tier: "fyi", category: "argus",
        title: "CI failing: acme/widget#12", reason: "real failure", task_id: "task-1",
        navigation: { kind: "external", target: "https://argus.lan/cases/1" }, actions: [],
      }),
      item({
        id: "att-needs", producer: "argus", signal_kind: "argus_needs_you", tier: "needs_you", category: "argus",
        title: "Rerun proposed", reason: "waiting for you",
        navigation: { kind: "external", target: "https://argus.lan/cases/2" }, actions: [],
      }),
    ]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    const merge = screen.getByRole("region", { name: /For information/ })
    const intervention = screen.getByRole("region", { name: /Also waiting/ })
    expect(within(intervention).getByText("Rerun proposed")).toBeTruthy()
    const card = within(merge).getByText("CI failing: acme/widget#12").closest("li") as HTMLElement
    const open = within(card).getByRole("link", { name: /Open in Argus/ })
    expect(open.getAttribute("href")).toBe("https://argus.lan/cases/1")
    expect(open.getAttribute("target")).toBe("_blank")
    expect(open.getAttribute("rel")).toBe("noopener noreferrer")
    expect(within(card).getByRole("link", { name: /Open task/ }).getAttribute("href")).toBe("/board?highlight_task=task-1")
    const unattached = within(intervention).getByText("Rerun proposed").closest("li") as HTMLElement
    expect(within(unattached).queryByRole("link", { name: /Open task/ })).toBeNull()
  })

  it("shows a task done on a worker with Return, Open on worker and the away task", async () => {
    mockData = [
      item({
        id: "att-done", producer: "handoff", signal_kind: "handoff_done", tier: "fyi", category: "handoff", urgency: "normal",
        title: "Fix it is done on vm-1", reason: "Return it", task_id: "task-1", source_revision: "done",
        navigation: { kind: "task", target: "task-1" },
        actions: [
          { id: "return", label: "Return", kind: "execute", intent: "primary" },
          { id: "open_worker", label: "Open on vm-1", kind: "navigate", href: "https://vm-1.lan:3080/board?highlight_task=w-1" },
          { id: "open", label: "Open task", kind: "navigate" },
        ],
      }),
      item({
        id: "att-down", producer: "handoff", signal_kind: "worker_unreachable", tier: "alert", category: "handoff",
        title: "vm-1 unreachable since 21:40, 2 away tasks", reason: "Legato keeps trying",
        navigation: { kind: "settings", target: "workers" },
        actions: [{ id: "open", label: "Open Settings › Workers", kind: "navigate", intent: "primary" }],
      }),
    ]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    const review = screen.getByRole("region", { name: /For information/ })
    const card = within(review).getByText("Fix it is done on vm-1").closest("li") as HTMLElement
    const worker = within(card).getByRole("link", { name: /Open on vm-1/ })
    expect(worker.getAttribute("href")).toBe("https://vm-1.lan:3080/board?highlight_task=w-1")
    expect(worker.getAttribute("target")).toBe("_blank")
    expect(within(card).getByRole("link", { name: /Open task/ }).getAttribute("href")).toBe("/board?highlight_task=task-1")
    fireEvent.click(within(card).getByRole("button", { name: "Return" }))
    await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-done", "return", "done", { confirmed: false }))

    const intervention = screen.getByRole("region", { name: /Alerts/ })
    const down = within(intervention).getByText(/vm-1 unreachable since/).closest("li") as HTMLElement
    expect(within(down).getByRole("link", { name: /Open Settings › Workers/ }).getAttribute("href")).toBe("/settings#workers")
  })

  it("lists local work whose pull requests nobody reviews for information", async () => {
    mockData = [item({
      id: "att-prompt", producer: "review_prompt", signal_kind: "prs_unreviewed", tier: "fyi", category: "review", urgency: "normal",
      title: "local-1 has 2 open PRs not reviewed", reason: "Its work is done, and no review loop reviews its pull requests", task_id: "local-1",
      source_revision: "acme/widget#31:sha31", navigation: { kind: "task", target: "local-1" },
      actions: [{ id: "start_review", label: "Start review passes", kind: "execute", intent: "primary" }],
    })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    const review = screen.getByRole("region", { name: /For information/ })
    expect(within(review).getByText("local-1 has 2 open PRs not reviewed")).toBeTruthy()
  })

  it("opens the review loop that holds a pull request instead of starting another", async () => {
    mockData = [item({
      id: "att-prompt", producer: "review_prompt", signal_kind: "prs_unreviewed", tier: "fyi", category: "review", urgency: "normal",
      title: "local-1 has 2 open PRs not reviewed", reason: "Its work is done, and no review loop reviews its pull requests", task_id: "local-1",
      source_revision: "acme/widget#31:sha31", navigation: { kind: "task", target: "local-1" },
      actions: [{ id: "start_review", label: "Start review passes", kind: "execute", intent: "primary" }],
    })]
    mockExecute.mockRejectedValueOnce(Object.assign(new Error("review_loop_active: pull request #32 of acme/widget already has an active review loop"), { href: "/workflows/runs/wr-held" }))
    const { AttentionPage } = await import("../AttentionPage")
    render(
      <MemoryRouter initialEntries={["/attention"]}>
        <Routes>
          <Route path="/attention" element={<AttentionPage />} />
          <Route path="/workflows/runs/:id" element={<p>the holder's run</p>} />
        </Routes>
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByRole("button", { name: "Start review passes" }))
    expect(await screen.findByText("the holder's run")).toBeTruthy()
  })

  it("asks before an action that says what it confirms, and does nothing when the person declines", async () => {
    mockData = [item({
      id: "att-lost", producer: "handoff", signal_kind: "handoff_lost", category: "handoff",
      title: "Gone is lost on vm-1", reason: "vm-1 no longer has this task", task_id: "task-1", source_revision: "lost:1",
      navigation: { kind: "task", target: "task-1" },
      actions: [{ id: "take_back", label: "Take back", kind: "execute", requires_confirmation: true, confirmation: "Take back Gone without its results?" }],
    })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Take back" }))
    const asked = screen.getByRole("dialog", { name: "Take back Gone without its results?" })
    expect(within(asked).getByText("Gone is lost on vm-1")).toBeTruthy()
    fireEvent.click(within(asked).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(mockExecute).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: "Take back" }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Take back" }))
    await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-lost", "take_back", "lost:1", { confirmed: true }))
  })

  it("shows an item's detail as Markdown without raw HTML, folded when long", async () => {
    const long = ["**Flaky** at 0.8.", "", "- rerun proposed", "- waiting on you", "", "Line five", "", "Line six", "<img src=x onerror=alert(1)>"].join("\n")
    mockData = [item({ detail: long })]
    const { AttentionPage } = await import("../AttentionPage")
    const { container } = render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByText("Flaky").tagName).toBe("STRONG")
    expect(container.querySelector("img")).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "More" }))
    expect(screen.getByRole("button", { name: "Less" })).toBeTruthy()
  })

  it("opens the links in a detail in a new tab, and drops script links", async () => {
    mockData = [item({ detail: "**Links:**\n- [Pull request acme/widget#12](https://github.com/acme/widget/pull/12)\n- [Bad](javascript:alert(1))" })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    const pr = screen.getByRole("link", { name: "Pull request acme/widget#12" })
    expect(pr.getAttribute("href")).toBe("https://github.com/acme/widget/pull/12")
    expect(pr.getAttribute("target")).toBe("_blank")
    expect(pr.getAttribute("rel")).toContain("noreferrer")
    expect(screen.getByText("Bad").closest("a")?.getAttribute("href") ?? "").not.toContain("javascript")
  })

  it("leaves a short detail unfolded", async () => {
    mockData = [item({ detail: "Short and plain." })]
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByText("Short and plain.")).toBeTruthy()
    expect(screen.queryByRole("button", { name: "More" })).toBeNull()
  })

  it("renders loading and source errors", async () => {
    const { AttentionPage } = await import("../AttentionPage")
    mockLoading = true
    const loading = render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByRole("status", { name: "Loading attention…" })).toBeTruthy()
    expect(screen.getByRole("heading", { level: 1, name: "Attention" })).toBeTruthy()
    loading.unmount()

    mockLoading = false
    mockError = "attention unavailable"
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    expect(screen.getByRole("alert").textContent).toContain("attention unavailable")
  })
})

describe("AttentionPage: Ask the Reeve", () => {
  afterEach(() => cleanup())
  beforeEach(() => {
    mockLoading = false
    mockError = null
  })

  it("starts the Reeve with what the item is, its IDs and its reason", async () => {
    mockData = [item({ id: "att-sync", producer: "sync", title: "Jira sync failed", reason: "Jira answered 401", task_id: "LEG-3" })]
    mockStartReeve.mockResolvedValue({ task_id: "rv-1" })
    const { AttentionPage } = await import("../AttentionPage")
    render(<MemoryRouter><AttentionPage /></MemoryRouter>)
    fireEvent.click(await screen.findByRole("button", { name: "Ask the Reeve" }))
    await waitFor(() => expect(mockStartReeve).toHaveBeenCalled())
    const brief = mockStartReeve.mock.calls[0][1].brief as string
    expect(brief).toContain("the Attention item “Jira sync failed”")
    expect(brief).toContain("- Attention item: att-sync")
    expect(brief).toContain("- task: LEG-3")
    expect(brief).toContain("- Error: Jira answered 401")
  })

  describe("an operator item", () => {
    const operatorItem = () => item({
      id: "att-op", producer: "operator_items", signal_kind: "operator_question", source_key: "op-1", source_revision: "3",
      task_id: "T-1", title: "Which database?", reason: "Blocks the schema", urgency: "normal",
      navigation: { kind: "agent", target: "T-1" },
      actions: [
        { id: "open", label: "Open agent", kind: "navigate", intent: "primary" },
        { id: "copy", label: "Copy", kind: "copy", text: "/to-tickets" },
        { id: "option_1", label: "Postgres", kind: "execute" },
        { id: "reply", label: "Reply", kind: "execute", requires_text: true },
        { id: "done", label: "Done", kind: "execute" },
      ],
    })

    it("copies a command and calls nothing", async () => {
      mockData = [operatorItem()]
      const writeText = vi.fn().mockResolvedValue(undefined)
      Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
      const { AttentionPage } = await import("../AttentionPage")
      render(<MemoryRouter><AttentionPage /></MemoryRouter>)

      fireEvent.click(screen.getByRole("button", { name: "Copy" }))
      await waitFor(() => expect(writeText).toHaveBeenCalledWith("/to-tickets"))
      expect(mockExecute).not.toHaveBeenCalled()
    })

    it("runs an option and Done, and sends a reply with its text", async () => {
      mockData = [operatorItem()]
      const { AttentionPage } = await import("../AttentionPage")
      render(<MemoryRouter><AttentionPage /></MemoryRouter>)

      fireEvent.click(screen.getByRole("button", { name: "Postgres" }))
      await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-op", "option_1", "3", { confirmed: false }))
      fireEvent.click(screen.getByRole("button", { name: "Done" }))
      await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-op", "done", "3", { confirmed: false }))

      const reply = screen.getByRole("textbox", { name: "Reply" })
      const send = screen.getByRole("button", { name: "Reply" })
      expect((send as HTMLButtonElement).disabled).toBe(true)
      fireEvent.change(reply, { target: { value: "SQLite, for now" } })
      fireEvent.click(send)
      await waitFor(() => expect(mockExecute).toHaveBeenCalledWith("", "att-op", "reply", "3", { confirmed: false, text: "SQLite, for now" }))
      expect(screen.getByRole("link", { name: /Open agent/ }).getAttribute("href")).toBe("/agents?task=T-1")
    })
  })
})
