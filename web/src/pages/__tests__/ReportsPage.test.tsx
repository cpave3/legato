import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { apiFetch } from "../../lib/api"
import { ReportsPage } from "../ReportsPage"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "https://remote.example" }) }))
vi.mock("../../lib/api", () => ({ apiFetch: vi.fn() }))
// The review brief counts below the report are not this test's.
vi.mock("../../components/BriefOutcomeCounts", () => ({ BriefOutcomeCounts: () => null }))

const mockedApiFetch = vi.mocked(apiFetch)

function jsonResponse(body: unknown, ok = true): Response {
  return { ok, status: ok ? 200 : 500, json: async () => body, text: async () => typeof body === "string" ? body : JSON.stringify(body) } as Response
}

function reportFixture(overrides: Record<string, unknown> = {}) {
  return {
    report: {
      period: { kind: "week", offset: 0, label: "This Week", start: "2026-08-03T00:00:00+10:00", end: "2026-08-03T14:30:00+10:00" },
      activity_epoch: "2026-08-03T09:00:00+10:00",
      activity_available: true,
      summary: { working_seconds: 10800, waiting_seconds: 1800, error_seconds: 0, tasks_created: 4, tasks_completed: 3, agent_sessions: 7, prs_merged: 2 },
      by_day: [{ date: "2026-08-03", working_seconds: 10800, waiting_seconds: 1800, error_seconds: 0 }],
      by_task: [
        { task_id: "task-1", display_id: "LEG-42", title: "Build reports", workspace_name: "Legato", provider: "jira", working_seconds: 7200, waiting_seconds: 600, error_seconds: 0 },
        { task_id: "task-2", display_id: "task-2", title: "Write docs", workspace_name: "Legato", provider: "", working_seconds: 1800, waiting_seconds: 900, error_seconds: 0 },
      ],
      by_workspace: [{ workspace_id: 1, workspace_name: "Legato", workspace_color: "#6366f1", working_seconds: 9000, waiting_seconds: 1500, error_seconds: 0, task_count: 2 }],
      by_directory: [{ directory: "/home/dev/very/long/path/to/legato", working_seconds: 9000, waiting_seconds: 1500, error_seconds: 0, task_count: 2 }],
      by_swarm: [{ parent_task_id: "task-1", title: "Reporting swarm", working_seconds: 7200, waiting_seconds: 1200, error_seconds: 0, wall_clock_seconds: 3600, parallel_ratio: 2.3, worker_count: 3, subtask_count: 4 }],
      by_execution: [{ id: "ex-1", kind: "workflow_agent", status: "succeeded", task_id: "task-1", task_title: "Build reports", workflow_run_id: "run-1", working_seconds: 7200, waiting_seconds: 600, error_seconds: 0, wall_clock_seconds: 4800, started_at: "2026-08-03T09:00:00+10:00", ended_at: "2026-08-03T10:20:00+10:00" }],
      ...overrides,
    },
    comparison: {
      period: { kind: "week", offset: -1, label: "Week of Jul 27 – Aug 2", start: "2026-07-27T00:00:00+10:00", end: "2026-08-03T00:00:00+10:00" },
      activity_available: true,
      summary: { working_seconds: 7200, waiting_seconds: 2400, error_seconds: 0, tasks_created: 3, tasks_completed: 2, agent_sessions: 6, prs_merged: 1 },
    },
  }
}

function renderPage() {
  return render(<MemoryRouter initialEntries={["/reports"]}><ReportsPage /></MemoryRouter>)
}

describe("ReportsPage", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockedApiFetch.mockReset()
    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture()))
  })
  afterEach(() => cleanup())

  it("loads the remote server's default week and renders summary, comparison, activity, and tasks", async () => {
    renderPage()
    expect(screen.getByRole("status", { name: "Loading report" })).toBeTruthy()
    await screen.findByRole("heading", { name: "This Week" })

    expect(mockedApiFetch).toHaveBeenCalledWith("https://remote.example", "/api/report?period=week&offset=0", expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(screen.getByText("3h")).toBeTruthy()
    expect(screen.getAllByText(/50% vs previous period/).length).toBeGreaterThan(0)
    expect(screen.getByRole("img", { name: /(Aug 3|3 Aug).*3h working.*30m waiting.*— error/i })).toBeTruthy()
    expect(screen.getByText("LEG-42")).toBeTruthy()
    expect(screen.getByText("Build reports")).toBeTruthy()
    expect(screen.getByText("Agent active time")).toBeTruthy()
  })

  it("says beside the active time that parallel agents add up, with no banner above the report", async () => {
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    const card = within(screen.getByRole("heading", { name: "Agent active time" }).closest("article")!)
    expect(card.getByText("Added across parallel agents")).toBeTruthy()
    expect(screen.queryByText(/additive|Agent activity is recorded from/)).toBeNull()
  })

  it("shows aggregate agent time beside elapsed wall-clock time and marks incomplete sub-agent data", async () => {
    const base = reportFixture().report
    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture({
      summary: { ...base.summary, subagent_working_seconds: 3000, subagent_waiting_seconds: 0, aggregate_working_seconds: 13800, elapsed_seconds: 7200, subagent_count: 5, subagent_coverage: "partial" },
      by_task: [
        { ...base.by_task[0], subagent_working_seconds: 3000, subagent_waiting_seconds: 0, aggregate_working_seconds: 10200, elapsed_seconds: 3600, subagent_count: 5, subagent_coverage: "complete" },
        { ...base.by_task[1], subagent_working_seconds: 0, subagent_waiting_seconds: 0, aggregate_working_seconds: 1800, elapsed_seconds: 1800, subagent_count: 0, subagent_coverage: "none" },
      ],
    })))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })

    const metric = (name: string) => within(screen.getByRole("heading", { name }).closest("article")!)
    expect(metric("Aggregate agent working").getByText("3h 50m †")).toBeTruthy()
    expect(metric("Elapsed (wall clock)").getByText("2h")).toBeTruthy()
    expect(metric("Sub-agent working").getByText("50m")).toBeTruthy()
    const table = screen.getByRole("table", { name: "Tasks breakdown" })
    for (const header of [/Own working/, /Sub-agents/, /Aggregate/, /Elapsed/]) expect(within(table).getByRole("columnheader", { name: header })).toBeTruthy()
    const rows = within(table).getAllByRole("row").slice(1)
    expect(within(rows[0]).getByText("2h 50m")).toBeTruthy()
    expect(within(rows[1]).getByText("30m †")).toBeTruthy()
    expect(screen.getByText(/Sub-agent time is not recorded for some of this/)).toBeTruthy()
  })

  it("reads a report from a server that predates sub-agent time without NaN", async () => {
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    expect(screen.queryByText(/NaN/)).toBeNull()
    expect(screen.queryByRole("heading", { name: "Aggregate agent working" })).toBeNull()
  })

  it("announces increase and decrease direction in summary comparisons", async () => {
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    const metric = (name: string) => within(screen.getByRole("heading", { name }).closest("article")!)
    expect(metric("Agent active time").getByText("Increase")).toBeTruthy()
    expect(metric("Waiting time").getByText("Decrease")).toBeTruthy()
    expect(metric("Active ratio").getByText("Increase")).toBeTruthy()
  })

  it("navigates offsets, disables next at current, and resets to current when changing period", async () => {
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    expect((screen.getByRole("button", { name: "Next period" }) as HTMLButtonElement).disabled).toBe(true)

    fireEvent.click(screen.getByRole("button", { name: "Previous period" }))
    await waitFor(() => expect(mockedApiFetch).toHaveBeenLastCalledWith("https://remote.example", "/api/report?period=week&offset=-1", expect.anything()))
    expect((screen.getByRole("button", { name: "Next period" }) as HTMLButtonElement).disabled).toBe(false)

    fireEvent.click(screen.getByRole("button", { name: "Month" }))
    await waitFor(() => expect(mockedApiFetch).toHaveBeenLastCalledWith("https://remote.example", "/api/report?period=month&offset=0", expect.anything()))
    expect((screen.getByRole("button", { name: "Next period" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("ignores a stale navigation response after a newer period loads", async () => {
    let resolvePrevious!: (response: Response) => void
    const previous = new Promise<Response>(resolve => { resolvePrevious = resolve })
    mockedApiFetch
      .mockResolvedValueOnce(jsonResponse(reportFixture()))
      .mockReturnValueOnce(previous)
      .mockResolvedValueOnce(jsonResponse(reportFixture({ period: { kind: "month", offset: 0, label: "This Month", start: "2026-08-01T00:00:00+10:00", end: "2026-08-03T14:30:00+10:00" } })))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    fireEvent.click(screen.getByRole("button", { name: "Previous period" }))
    fireEvent.click(screen.getByRole("button", { name: "Month" }))
    expect(await screen.findByRole("heading", { name: "This Month" })).toBeTruthy()
    resolvePrevious(jsonResponse(reportFixture({ period: { kind: "week", offset: -1, label: "Stale Week", start: "2026-07-27T00:00:00+10:00", end: "2026-08-03T00:00:00+10:00" } })))
    await Promise.resolve()
    expect(screen.queryByRole("heading", { name: "Stale Week" })).toBeNull()
  })

  it("replaces activity deltas with the localized epoch date when the comparison predates recording", async () => {
    const fixture = reportFixture()
    fixture.comparison.activity_available = false
    mockedApiFetch.mockResolvedValue(jsonResponse(fixture))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    // The epoch is said where it stops a comparison, not in a banner.
    const localEpochDate = new Date(fixture.report.activity_epoch).toLocaleDateString(undefined, { month: "short", day: "numeric" })
    expect(screen.getAllByText(`Not recorded before ${localEpochDate}`).length).toBe(4)
  })

  it("does not render Infinity or NaN when comparison values are zero", async () => {
    const fixture = reportFixture()
    fixture.comparison.summary = { working_seconds: 0, waiting_seconds: 0, error_seconds: 0, tasks_created: 0, tasks_completed: 0, agent_sessions: 0, prs_merged: 0 }
    mockedApiFetch.mockResolvedValue(jsonResponse(fixture))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    expect(screen.queryByText(/Infinity|NaN/)).toBeNull()
    expect(screen.getAllByText("— vs previous period").length).toBeGreaterThan(0)
  })

  it("switches counted breakdown tabs, sorts numeric columns, and preserves empty states", async () => {
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    expect(screen.getByRole("tab", { name: "Tasks 2" }).getAttribute("aria-selected")).toBe("true")
    const table = screen.getByRole("table", { name: "Tasks breakdown" })
    expect(within(table).getAllByRole("row")[1].textContent).toContain("LEG-42")

    fireEvent.click(within(table).getByRole("button", { name: /Waiting/ }))
    await waitFor(() => {
      const sortedTable = screen.getByRole("table", { name: "Tasks breakdown" })
      expect(within(sortedTable).getByRole("columnheader", { name: /Waiting/ }).getAttribute("aria-sort")).toBe("descending")
      expect(within(sortedTable).getAllByRole("row").slice(1).map(row => within(row).getAllByRole("cell")[0].textContent)).toEqual(["task-2", "LEG-42"])
    })

    fireEvent.click(screen.getByRole("tab", { name: "Projects 1" }))
    expect(screen.getByTitle("/home/dev/very/long/path/to/legato")).toBeTruthy()

    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture({ by_swarm: [] })))
    fireEvent.click(screen.getByRole("button", { name: "Month" }))
    await waitFor(() => expect(screen.getByRole("tab", { name: "Swarms 0" })).toBeTruthy())
    fireEvent.click(screen.getByRole("tab", { name: "Swarms 0" }))
    expect(within(screen.getByRole("tabpanel", { name: "Swarms 0" })).getByRole("heading", { name: "No swarm activity in this period" })).toBeTruthy()

    fireEvent.click(screen.getByRole("tab", { name: "Executions 1" }))
    expect(screen.getByRole("table", { name: "Executions breakdown" })).toBeTruthy()
    expect(screen.getByText("workflow agent")).toBeTruthy()
  })

  it("moves between breakdown tabs with arrows, Home and End, and tabs into the selected panel", async () => {
    const user = userEvent.setup()
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    const tasks = screen.getByRole("tab", { name: "Tasks 2" })
    expect(tasks.tabIndex).toBe(0)
    fireEvent.keyDown(tasks, { key: "ArrowRight" })
    const workspaces = screen.getByRole("tab", { name: "Workspaces 1" })
    expect(workspaces.getAttribute("aria-selected")).toBe("true")
    expect(document.activeElement).toBe(workspaces)
    expect(within(screen.getByRole("tabpanel", { name: "Workspaces 1" })).getByRole("table", { name: "Workspaces breakdown" })).toBeTruthy()
    await user.tab()
    expect(document.activeElement).toBe(screen.getByRole("tabpanel", { name: "Workspaces 1" }))
    await user.tab({ shift: true })
    expect(document.activeElement).toBe(workspaces)
    fireEvent.keyDown(workspaces, { key: "ArrowLeft" })
    fireEvent.keyDown(screen.getByRole("tab", { name: "Tasks 2" }), { key: "ArrowLeft" })
    expect(screen.getByRole("tab", { name: "Executions 1" }).getAttribute("aria-selected")).toBe("true")
    fireEvent.keyDown(screen.getByRole("tab", { name: "Executions 1" }), { key: "Home" })
    expect(document.activeElement).toBe(tasks)
    fireEvent.keyDown(tasks, { key: "End" })
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Executions 1" }))
    expect(screen.getByRole("table", { name: "Executions breakdown" })).toBeTruthy()
  })

  it("draws every breakdown's rows, ratio points and a second click's ascending sort", async () => {
    const base = reportFixture().report
    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture({
      by_workspace: [...base.by_workspace, { workspace_id: null, workspace_name: "", workspace_color: "", working_seconds: 60, waiting_seconds: 0, error_seconds: 0, task_count: 1 }],
      by_execution: [{ ...base.by_execution[0], subagent_coverage: "none" }],
    })))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    const metric = (name: string) => within(screen.getByRole("heading", { name }).closest("article")!)
    expect(metric("Active ratio").getByText("86%")).toBeTruthy()
    expect(metric("Active ratio").getByText(/11 pts vs previous period/)).toBeTruthy()
    expect(metric("Tasks completed").getByText("4 created")).toBeTruthy()

    const tasks = screen.getByRole("table", { name: "Tasks breakdown" })
    expect(within(tasks).getAllByRole("row")[2].textContent).toBe("task-2Write docsLegatoLocal30m15m—45m")
    fireEvent.click(within(tasks).getByRole("button", { name: "Sort by Working" }))
    expect(within(tasks).getByRole("columnheader", { name: /Working/ }).getAttribute("aria-sort")).toBe("ascending")
    expect(within(tasks).getAllByRole("row")[1].textContent).toContain("task-2")

    fireEvent.click(screen.getByRole("tab", { name: "Workspaces 2" }))
    const workspaces = screen.getByRole("table", { name: "Workspaces breakdown" })
    expect(within(workspaces).getAllByRole("row").map(row => row.textContent)).toEqual(["WorkspaceTasksWorkingWaitingErrorTotal", "Legato22h 30m25m—2h 55m", "Unassigned11m——1m"])

    fireEvent.click(screen.getByRole("tab", { name: "Swarms 1" }))
    expect(within(screen.getByRole("table", { name: "Swarms breakdown" })).getAllByRole("row")[1].textContent).toBe("Reporting swarm2h20m—1h2.3x34")

    fireEvent.click(screen.getByRole("tab", { name: "Executions 1" }))
    expect(within(screen.getByRole("table", { name: "Executions breakdown" })).getAllByRole("row")[1].textContent).toBe("ex-1workflow agentsucceededBuild reports2hNot reported10m—1h 20m")
  })

  it("keeps a sort chosen the moment the breakdown appears", async () => {
    // The click lands in the microtask after the table's commit, before
    // React's scheduler has run that commit's effects (it yields first, since
    // a breakdown this long takes more than its 5 ms slice): as on a loaded CI
    // runner, where findBy resolved in that gap. Nothing may undo the click.
    const tasks = Array.from({ length: 1500 }, (_, i) => ({ task_id: `task-${i}`, display_id: `LEG-${i}`, title: `Task ${i}`, workspace_name: "Legato", provider: "", working_seconds: i, waiting_seconds: 1500 - i, error_seconds: 0 }))
    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture({ by_task: tasks })))
    renderPage()
    await new Promise<void>(resolve => {
      const observer = new MutationObserver(() => {
        const table = screen.queryByRole("table", { name: "Tasks breakdown" })
        if (!table) return
        observer.disconnect()
        fireEvent.click(within(table).getByRole("button", { name: /Waiting/ }))
        resolve()
      })
      observer.observe(document.body, { childList: true, subtree: true })
    })
    await waitFor(() => expect(within(screen.getByRole("table", { name: "Tasks breakdown" })).getByRole("columnheader", { name: /Waiting/ }).getAttribute("aria-sort")).toBe("descending"))
  })

  it("copies server-rendered Markdown and announces success", async () => {
    mockedApiFetch
      .mockResolvedValueOnce(jsonResponse(reportFixture()))
      .mockResolvedValueOnce({ ok: true, text: async () => "# This Week Report" } as Response)
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } })

    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    fireEvent.click(screen.getByRole("button", { name: "Copy Markdown" }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("# This Week Report"))
    expect(mockedApiFetch).toHaveBeenLastCalledWith("https://remote.example", "/api/report?period=week&offset=0&format=markdown")
    expect(screen.getByText("Markdown copied")).toBeTruthy()
  })

  it("surfaces request failures and retries successfully", async () => {
    mockedApiFetch.mockResolvedValueOnce(jsonResponse({ error: "report unavailable" }, false)).mockResolvedValueOnce(jsonResponse(reportFixture()))
    renderPage()
    expect((await screen.findByRole("alert")).textContent).toContain("report unavailable")
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByRole("heading", { name: "This Week" })).toBeTruthy()
  })

  it("is titled Reports, as its rail label is, while loading, loaded and failed", async () => {
    let fail!: (response: Response) => void
    mockedApiFetch.mockReturnValueOnce(new Promise<Response>(resolve => { fail = resolve })).mockResolvedValueOnce(jsonResponse(reportFixture()))
    renderPage()
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Reports")
    fail(jsonResponse({ error: "report unavailable" }, false))
    expect((await screen.findByRole("alert")).textContent).toBe("Could not load the report: report unavailable")
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Reports")
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    await screen.findByRole("heading", { name: "This Week" })
    expect(screen.getAllByRole("heading", { level: 1 }).map(heading => heading.textContent)).toEqual(["Reports"])
    expect(screen.getByRole("link", { name: "Time" }).getAttribute("aria-current")).toBe("page")
  })

  it("shows a dedicated no-activity state instead of zero cards", async () => {
    mockedApiFetch.mockResolvedValue(jsonResponse(reportFixture({
      summary: { working_seconds: 0, waiting_seconds: 0, tasks_created: 0, tasks_completed: 0, agent_sessions: 0, prs_merged: 0 },
      by_day: [], by_task: [], by_workspace: [], by_directory: [], by_swarm: [],
    })))
    renderPage()
    await screen.findByRole("heading", { name: "This Week" })
    expect(screen.getByRole("heading", { name: "No activity in this period" })).toBeTruthy()
    expect(screen.queryByText("Active ratio")).toBeNull()
  })
})
