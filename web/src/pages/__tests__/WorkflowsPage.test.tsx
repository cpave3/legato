import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { WorkflowsPage } from "../WorkflowsPage"
import { mockReactFlow } from "../../test/reactFlow"

const { apiFetch, refresh, discovery } = vi.hoisted(() => ({ apiFetch: vi.fn(), refresh: vi.fn(), discovery: { errors: [] as { path: string; error: string }[] } }))

const trigger = (kind: string, summary: string) => ({ id: `trigger:${kind}`, kind: "trigger", trigger: { kind, summary, enabled: true } })
const manual = { id: "trigger:manual", kind: "trigger", trigger: { kind: "manual", summary: "Run by hand", enabled: true } }
const graph = (...triggers: object[]) => ({ nodes: [manual, ...triggers], edges: [] })
const step = (id: string, title: string, start?: string) => ({ id, title, type: "agent.run", start, with: {} })

const definitions = [
  { schema_version: 2, name: "prod-health-check", title: "Prod health check", tags: ["autopilot", "ops"], description: "Probes the production endpoints every 15 minutes.", source: "/home/me/.config/legato/workflows/prod-health-check.workflow.yaml", editable: true,
    on: { schedule: { every: "15m" } }, graph: graph(trigger("schedule", "Every 15 minutes")), steps: [step("probe", "Probe endpoints"), step("post", "Post to #ops-alerts")] },
  { schema_version: 2, name: "ci-health", title: "CI health", tags: ["autopilot"], source: "ci-health.workflow.yaml", editable: true, graph: graph(), steps: [step("read", "Read CI runs")] },
  { schema_version: 2, name: "ci-flake-check", title: "CI flake check", tags: ["autopilot"], called_by: ["ci-health"], source: "ci-flake-check.workflow.yaml", editable: true, graph: graph(), steps: [step("retry", "Retry job")] },
  { schema_version: 2, name: "review-pr", title: "Review PR", description: "Review code", source: "/project/.legato/workflows/review.yaml", editable: true, inputs: { repo: { type: "string", required: true } }, graph: graph(),
    steps: [step("prepare", "Prepare"), step("review", "Review"), step("cleanup", "Remove worktree", "manual")] },
  { schema_version: 2, name: "triage-task", title: "Triage a task", source: "builtin:triage-task", editable: false, read_only_reason: "built in", inputs: { task: { type: "task", required: true } },
    on: { "task.entered_column": { column: "Backlog" } }, graph: graph(trigger("task.entered_column", "Card enters Backlog")), steps: [step("read", "Read the task")] },
]
// The schedule's next run, a quarter of an hour away, as the API writes it.
const nextDue = new Date(Date.now() + 15 * 60_000).toISOString().replace(/:\d\d\.\d+Z$/, ":00Z")
const nextClock = nextDue.slice(11, 16)
const triggerStates = {
  "prod-health-check": [{ trigger: "schedule", file_enabled: true, enabled: true, overridden: false, schedule: { description: "Every 15 minutes", timezone: "Australia/Brisbane", next: [nextDue] } }],
  "triage-task": [{ trigger: "task.entered_column", file_enabled: true, enabled: false, overridden: true }],
}
const failedRun = { id: "wr-1", workflow_name: "prod-health-check", workflow_title: "Prod health check", definition_source: "x", definition_digest: "d", inputs_json: "{}", status: "failed", current_step_id: "probe", created_at: new Date(Date.now() - 4 * 60_000).toISOString() }
const day = (runs: number, failed = 0) => ({ runs, failed })
// The run counts come with the stats, which refresh on every run change;
// the definitions do not (LEG-717).
const stats = { days: ["d1", "d2", "d3", "d4", "d5", "d6", "d7"], workflows: {
  "prod-health-check": { last: failedRun, days: [day(96), day(96, 1), day(96), day(96), day(96), day(96), day(96)],
    runs: { total: 2880, last_30_days: 2880, running: 1, last_run_id: "wr-1", last_run_at: failedRun.created_at, last_status: "failed" } },
  "ci-health": { days: [day(0), day(0), day(0), day(0), day(0), day(0), day(0)], runs: { total: 7, last_30_days: 0, running: 0 } },
} }

// The map of the same workflows: ci-health calls ci-flake-check.
const workflowMap = {
  nodes: [
    ...definitions.map(d => ({ id: d.name, name: d.name, title: d.title, tags: d.tags, source: d.source })),
    // A broken file whose name: is a defined workflow's.
    { id: "file:/w/ci-health.yaml", name: "ci-health", broken: true, source: "/w/ci-health.yaml", error: "steps: oops" },
  ],
  edges: [{ id: "ci-health->ci-flake-check", source: "ci-health", target: "ci-flake-check", calls: 1, steps: ["flakes"] }],
}

vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useWorkflow", () => ({
  useWorkflows: () => ({ data: { definitions, errors: discovery.errors, trigger_states: triggerStates }, updatedAt: Date.now() - 60000, refresh }),
  useWorkflowRuns: () => ({ data: [], refresh: vi.fn() }),
  useWorkflowStats: () => ({ data: stats, refresh: vi.fn() }),
  useWorkflowMap: (enabled: boolean) => ({ data: enabled ? workflowMap : null, loading: !enabled, error: null, refresh: vi.fn() }),
}))
mockReactFlow()

function open() {
  render(<MemoryRouter initialEntries={["/workflows?tab=workflows"]}><WorkflowsPage /></MemoryRouter>)
}
const group = (name: string) => screen.getByRole("region", { name })
const rowsOf = (region: HTMLElement) => within(region).queryAllByRole("listitem")
const row = (region: HTMLElement, title: string) => rowsOf(region).find(item => within(item).queryByRole("link", { name: title }))!

// codeeval-ignore lost-errors/empty-handler: a test environment without storage has nothing to clear
beforeEach(() => { discovery.errors = []; try { localStorage.clear() } catch { /* no storage */ } })
afterEach(() => { cleanup(); apiFetch.mockReset(); refresh.mockReset() })

describe("the workflows list", () => {
  it("groups workflows by tag, Untagged last, listing one with two tags in both", () => {
    open()
    const regions = screen.getAllByRole("region").map(region => region.getAttribute("aria-label"))
    expect(regions).toEqual(["autopilot", "ops", "Untagged"])
    expect(row(group("autopilot"), "Prod health check")).toBeTruthy()
    expect(row(group("ops"), "Prod health check")).toBeTruthy()
    // In the autopilot group its other tag is shown beside it.
    expect(within(row(group("autopilot"), "Prod health check")).getByText("ops")).toBeTruthy()
    expect(rowsOf(group("Untagged")).map(item => within(item).getAllByRole("link")[0].textContent)).toEqual(["Review PR", "Triage a task"])
  })

  it("says in one row what starts a workflow, whether its triggers are on, its last run and its week", () => {
    open()
    const health = row(group("autopilot"), "Prod health check")
    expect(health.textContent).toContain("prod-health-check")
    expect(health.textContent).toContain("Every 15 minutes")
    expect(health.textContent).toContain(`next ${nextClock}`)
    expect(within(health).getByRole("button", { name: "Triggers of Prod health check: on" })).toBeTruthy()
    expect(within(health).getByRole("link", { name: /Failed/ }).getAttribute("href")).toBe("/workflows/runs/wr-1")
    expect(within(health).getByRole("img", { name: "672 runs in the last 7 days, 1 failed" })).toBeTruthy()
    expect(within(health).getByRole("button", { name: "Run Prod health check" })).toBeTruthy()
    // What it is for is on the row, and how much it is used.
    expect(health.textContent).toContain("Probes the production endpoints every 15 minutes.")
    expect(within(health).getAllByLabelText("2880 runs, 2880 in the last 30 days, 1 running")[0].textContent).toBe("2880 runs2880 in 30 days1 running")
    const ci = row(group("autopilot"), "CI health")
    expect(ci.textContent).toContain("No description")
    expect(within(ci).getAllByLabelText("7 runs, 0 in the last 30 days")[0].textContent).toBe("7 runs0 in 30 days")

    const triage = row(group("Untagged"), "Triage a task")
    expect(triage.textContent).toContain("built in")
    expect(triage.textContent).toContain("Card enters Backlog")
    expect(within(triage).getByRole("button", { name: "Triggers of Triage a task: paused" })).toBeTruthy()
    expect(triage.textContent).toContain("Never run")
    expect(within(triage).queryAllByLabelText(/ runs?, /)[0] ?? null).toBeNull()
    const review = row(group("Untagged"), "Review PR")
    expect(review.textContent).toContain("Run by hand")
    expect(within(review).queryByRole("button", { name: /Triggers of/ })).toBeNull()
  })

  it("opens a row to its description, steps, inputs and each trigger's switch", () => {
    open()
    const review = row(group("Untagged"), "Review PR")
    fireEvent.click(within(review).getByRole("button", { name: "Details of Review PR" }))
    const details = within(group("Untagged")).getByRole("group", { name: "Review PR details" })
    expect(details.textContent).toContain("Review code")
    expect(details.textContent).toMatch(/Prepare.*Review.*Remove worktree/)
    expect(within(details).getByText("waits for you")).toBeTruthy()
    expect(details.textContent).toContain("repo")
    expect(details.textContent).toContain("review.yaml")

    fireEvent.click(within(row(group("autopilot"), "Prod health check")).getByRole("button", { name: "Details of Prod health check" }))
    const health = within(group("autopilot")).getByRole("group", { name: "Prod health check details" })
    expect(within(health).getByRole("switch", { name: "Every 15 minutes" }).getAttribute("aria-checked")).toBe("true")
    expect(within(health).getByLabelText("Next runs of Prod health check").textContent).toContain(`${nextDue.slice(0, 10)} ${nextClock}`)
  })

  it("folds the workflows only other workflows run into one quiet line of their group", () => {
    open()
    const autopilot = group("autopilot")
    expect(row(autopilot, "CI flake check")).toBeUndefined()
    fireEvent.click(within(autopilot).getByRole("button", { name: /Run by other workflows/ }))
    const flake = row(autopilot, "CI flake check")
    expect(flake.textContent).toContain("Run by CI health")
  })

  it("collapses a group", () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: /^autopilot/ }))
    expect(rowsOf(group("autopilot"))).toHaveLength(0)
    expect(screen.getByRole("button", { name: /^autopilot/ }).getAttribute("aria-expanded")).toBe("false")
  })

  it("filters by search, by what starts a workflow and by paused triggers, and lists them flat without groups", () => {
    open()
    fireEvent.change(screen.getByRole("searchbox", { name: "Search workflows" }), { target: { value: "triage" } })
    expect(screen.getAllByRole("region").map(region => region.getAttribute("aria-label"))).toEqual(["Untagged"])
    // A search finds a workflow by what its description says it is for,
    // every word somewhere in it.
    fireEvent.change(screen.getByRole("searchbox", { name: "Search workflows" }), { target: { value: "production probes" } })
    expect(screen.getAllByRole("listitem").map(item => within(item).getAllByRole("link")[0].textContent)).toEqual(["Prod health check", "Prod health check"])
    fireEvent.change(screen.getByRole("searchbox", { name: "Search workflows" }), { target: { value: "" } })

    fireEvent.click(within(screen.getByRole("group", { name: "Starts" })).getByRole("button", { name: "Schedule" }))
    expect(screen.getAllByRole("region").map(region => region.getAttribute("aria-label"))).toEqual(["autopilot", "ops"])
    fireEvent.click(within(screen.getByRole("group", { name: "Starts" })).getByRole("button", { name: "All" }))

    fireEvent.click(within(screen.getByRole("group", { name: "Triggers" })).getByRole("button", { name: "Paused" }))
    expect(screen.getAllByRole("listitem").map(item => within(item).getAllByRole("link")[0].textContent)).toEqual(["Triage a task"])
    fireEvent.click(within(screen.getByRole("group", { name: "Triggers" })).getByRole("button", { name: "Any" }))

    fireEvent.click(within(screen.getByRole("group", { name: "Group" })).getByRole("button", { name: "None" }))
    expect(screen.queryAllByRole("region")).toHaveLength(0)
    const titles = within(screen.getByRole("list", { name: "Workflows" })).getAllByRole("listitem").map(item => within(item).getAllByRole("link")[0].textContent)
    expect(titles).toEqual(["CI flake check", "CI health", "Prod health check", "Review PR", "Triage a task"])
  })

  it("says when nothing matches, and clears the search and filters", () => {
    open()
    fireEvent.change(screen.getByRole("searchbox", { name: "Search workflows" }), { target: { value: "deploy k8s" } })
    expect(screen.getByText("No workflows match “deploy k8s”")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Clear search and filters" }))
    expect(screen.getAllByRole("region")).toHaveLength(3)
  })

  it("writes a workflow's tags into its file from the row's menu", async () => {
    apiFetch.mockResolvedValue(new Response(JSON.stringify({ name: "review-pr", tags: ["reviews"] })))
    open()
    fireEvent.click(within(row(group("Untagged"), "Review PR")).getByRole("button", { name: "More for Review PR" }))
    fireEvent.click(screen.getByRole("menuitem", { name: "Tags…" }))
    const dialog = screen.getByRole("dialog", { name: "Tags for Review PR" })
    // The tags other workflows have are offered.
    expect(within(dialog).getByRole("checkbox", { name: "autopilot" })).toBeTruthy()
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Find or add a tag" }), { target: { value: "reviews" } })
    fireEvent.click(within(dialog).getByRole("button", { name: "Add tag reviews" }))
    expect((within(dialog).getByRole("checkbox", { name: "reviews" }) as HTMLInputElement).checked).toBe(true)
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(apiFetch).toHaveBeenCalled())
    const [, path, init] = apiFetch.mock.calls[0]
    expect(path).toBe("/api/workflows/review-pr/tags")
    expect(init.method).toBe("PUT")
    expect(JSON.parse(init.body)).toEqual({ tags: ["reviews"] })
    await waitFor(() => expect(refresh).toHaveBeenCalled())
  })

  it("says why a built-in's tags can't be changed here", () => {
    open()
    fireEvent.click(within(row(group("Untagged"), "Triage a task")).getByRole("button", { name: "More for Triage a task" }))
    fireEvent.click(screen.getByRole("menuitem", { name: "Tags…" }))
    const dialog = screen.getByRole("dialog", { name: "Tags for Triage a task" })
    expect(dialog.textContent).toContain("built in")
    expect(within(dialog).queryByRole("button", { name: "Save" })).toBeNull()
  })

  it("says why copying a built-in from its menu was refused", async () => {
    apiFetch.mockResolvedValue(new Response(JSON.stringify({ error: "a workflow named review-loop-copy exists", code: "name_taken" }), { status: 409 }))
    open()
    fireEvent.click(within(row(group("Untagged"), "Triage a task")).getByRole("button", { name: "More for Triage a task" }))
    fireEvent.click(screen.getByRole("menuitem", { name: "Copy to my workflows" }))
    const alert = await within(row(group("Untagged"), "Triage a task")).findByRole("alert")
    expect(alert.textContent).toContain("a workflow named review-loop-copy exists")
  })
})

describe("the workflows map", () => {
  it("switches from the list to the map and back, remembering the choice", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    expect(screen.getByRole("region", { name: "Workflow map" })).toBeTruthy()
    expect(await screen.findByRole("button", { name: /^CI health/ })).toBeTruthy()
    expect(screen.getByRole("group", { name: /^Stand alone, 4 workflows/ })).toBeTruthy()
    expect(screen.queryByRole("searchbox", { name: "Search workflows" })).toBeNull()
    cleanup()
    open()
    expect(screen.getByRole("button", { name: "Map" }).getAttribute("aria-pressed")).toBe("true")
    fireEvent.click(screen.getByRole("button", { name: "List" }))
    expect(screen.getByRole("searchbox", { name: "Search workflows" })).toBeTruthy()
  })

  it("says what is wrong with a broken file chosen on the map, instead of opening a workflow of its name", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    const broken = (await screen.findByRole("button", { name: /^ci-health, does not parse/ })).closest<HTMLElement>(".react-flow__node")!
    fireEvent.click(broken)
    expect(screen.getByRole("alert").textContent).toContain("can't be parsed: steps: oops")
    expect(screen.getByRole("region", { name: "Workflow map" })).toBeTruthy()
    // It opens in the side panel, which its close button and Escape close.
    const panel = screen.getByRole("complementary", { name: "ci-health" })
    fireEvent.click(within(panel).getByRole("button", { name: "Close" }))
    expect(screen.queryByRole("alert")).toBeNull()
    fireEvent.click(broken)
    expect(screen.getByRole("alert")).toBeTruthy()
    fireEvent.keyDown(document, { key: "Escape" })
    expect(screen.queryByRole("alert")).toBeNull()
  })

  it("fills the page under one header, with the tabs, the view switch and New workflow", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    const map = screen.getByRole("region", { name: "Workflow map" })
    await screen.findByRole("button", { name: /^CI health/ })
    // Not in the list's padded column.
    expect(map.closest("[data-page-column]")).toBeNull()
    const header = screen.getByRole("banner")
    expect(within(header).getByRole("heading", { name: "Workflows" })).toBeTruthy()
    expect(within(header).getByRole("tablist", { name: "Runs, workflows or evals" })).toBeTruthy()
    expect(within(header).getByRole("group", { name: "View" })).toBeTruthy()
    expect(within(header).getByRole("link", { name: "New workflow" })).toBeTruthy()
    expect(within(header).getByRole("button", { name: "Refresh" })).toBeTruthy()
    expect(within(header).getByText(/^Updated /)).toBeTruthy()
    // The canvas's toolbar, with the Panels button.
    expect(within(map).getByRole("toolbar", { name: "View" })).toBeTruthy()
    // Back to the list, in its column again.
    fireEvent.click(within(header).getByRole("button", { name: "List" }))
    expect(screen.getByRole("searchbox", { name: "Search workflows" }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("list")
  })

  it("docks the tags and the legend, which Panels and . hide and show", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    await screen.findByRole("button", { name: /^CI health/ })
    const tags = screen.getByRole("region", { name: "Tags" })
    expect(within(tags).getByRole("group", { name: "Tag" })).toBeTruthy()
    expect(screen.getByRole("region", { name: "How to read the map" })).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Panels" }))
    expect(screen.queryByRole("region", { name: "Tags" })).toBeNull()
    fireEvent.keyDown(document, { key: "." })
    expect(screen.getByRole("region", { name: "Tags" })).toBeTruthy()
  })

  it("lists the workflow files that could not be read in a Problems card, not over the map", async () => {
    discovery.errors = [{ path: "/w/odd.workflow.yaml", error: "steps: oops" }]
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    await screen.findByRole("button", { name: /^CI health/ })
    const problems = screen.getByRole("region", { name: "Problems" })
    expect(problems.textContent).toContain("odd.workflow.yaml")
    expect(problems.textContent).toContain("steps: oops")
  })

  it("on a phone, says what is wrong with a broken file in a sheet", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: query === "(max-width: 767px)", addEventListener() {}, removeEventListener() {} }))
    try {
      open()
      fireEvent.click(screen.getByRole("button", { name: "Map" }))
      const broken = (await screen.findByRole("button", { name: /^ci-health, does not parse/ })).closest<HTMLElement>(".react-flow__node")!
      fireEvent.click(broken)
      const sheet = screen.getByRole("dialog", { name: "ci-health" })
      expect(within(sheet).getByRole("alert").textContent).toContain("can't be parsed")
      fireEvent.click(within(sheet).getByRole("button", { name: "Close" }))
      expect(screen.queryByRole("dialog")).toBeNull()
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it("says what the workflow pointed at is for and how much it runs", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    const health = (await screen.findByRole("button", { name: /^Prod health check/ })).closest<HTMLElement>(".react-flow__node")!
    expect(screen.queryByRole("status", { name: "Pointed workflow" })).toBeNull()
    fireEvent.focus(health)
    const info = screen.getByRole("status", { name: "Pointed workflow" })
    expect(info.textContent).toContain("Prod health check")
    expect(info.textContent).toContain("Probes the production endpoints every 15 minutes.")
    for (const fact of ["2880 runs", "2880 in 30 days", "1 running"]) expect(within(info).getByText(fact)).toBeTruthy()
  })

  it("filters the map by tag", async () => {
    open()
    fireEvent.click(screen.getByRole("button", { name: "Map" }))
    await screen.findByRole("button", { name: /^Review PR/ })
    fireEvent.click(within(screen.getByRole("group", { name: "Tag" })).getByRole("button", { name: "ops" }))
    await waitFor(() => expect(screen.queryByRole("button", { name: /^Review PR/ })).toBeNull())
    expect(screen.getByRole("button", { name: /^Prod health check/ })).toBeTruthy()
  })
})
