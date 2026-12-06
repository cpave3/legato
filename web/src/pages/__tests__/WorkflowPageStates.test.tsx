import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { mockReactFlow } from "../../test/reactFlow"
import type { WorkflowDiscovery } from "../../lib/workflow"
import { WorkflowPage } from "../WorkflowPage"

// What a workflow's page says when it has no workflow to draw, no graph,
// or a copy that failed; and what its cards and panels say of a file.
mockReactFlow()

const definition = {
  schema_version: 2, name: "fix", title: "Fix a bug", description: "Fix it.", source: "/repo/.legato/workflows/fix.workflow.yaml",
  editable: false, read_only_reason: "it belongs to a repository Legato does not write",
  inputs: { task: { type: "task", required: true } },
  steps: [{ id: "fix", title: "Fix it", type: "agent.run", start: "automatic" }],
  graph: { version: 2, nodes: [
    { id: "trigger:manual", kind: "trigger", trigger: { kind: "manual", summary: "Run by hand", enabled: true } },
    { id: "trigger:schedule", kind: "trigger", trigger: { kind: "schedule", summary: "Every morning", enabled: false, confirm: true, max_runs_per_day: 3, definition: { cron: "0 9 * * *" } } },
    { id: "step:fix", kind: "step", step: { id: "fix", title: "Fix it", type: "agent.run", key: {}, definition: { prompt: "Fix it" } } },
  ], edges: [] },
}

let workflows: { data: WorkflowDiscovery | null; loading: boolean; error: string | null }
const copyBuiltInWorkflow = vi.fn()

vi.mock("../../hooks/useWorkflow", () => ({
  useWorkflows: () => ({ ...workflows, refresh: vi.fn(async () => {}) }),
  useWorkflowRunsOf: () => ({ data: [], loading: false, error: null, refresh: vi.fn() }),
}))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/workflowFiles", async importOriginal => ({ ...(await importOriginal<object>()), copyBuiltInWorkflow: (...args: unknown[]) => copyBuiltInWorkflow(...args) }))

function discover(...definitions: object[]): WorkflowDiscovery {
  return { definitions: definitions as unknown as WorkflowDiscovery["definitions"], errors: [] }
}

function renderAt(path = "/workflows/fix") {
  return render(<MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/workflows/:name" element={<WorkflowPage />} />
    <Route path="/workflows/:name/edit" element={<p>Editing</p>} />
  </Routes></MemoryRouter>)
}

const titles = () => screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)
const card = (name: string) => screen.getByRole("region", { name })
const unfold = (name: string) => fireEvent.click(within(card(name)).getAllByRole("button")[0])

beforeEach(() => {
  cleanup()
  localStorage.clear()
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("min-width"), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
  workflows = { data: discover(definition), loading: false, error: null }
  copyBuiltInWorkflow.mockReset()
})
afterEach(() => vi.unstubAllGlobals())

describe("a workflow's page", () => {
  it("says it is loading before the workflows come", () => {
    workflows = { data: null, loading: true, error: null }
    renderAt()
    expect(screen.getByText("Loading the workflow…")).toBeTruthy()
    expect(titles()).toEqual(["Workflows"])
  })

  it("says the workflows could not load", () => {
    workflows = { data: null, loading: false, error: "server down" }
    renderAt()
    expect(screen.getByRole("alert").textContent).toBe("Could not load workflows: server down")
    expect(titles()).toEqual(["Workflows"])
    expect(screen.getByRole("link", { name: "All workflows" }).getAttribute("href")).toBe("/workflows?tab=workflows")
  })

  it("says there is no workflow of that name, under the page's title", () => {
    renderAt("/workflows/gone")
    expect(titles()).toEqual(["Workflows"])
    expect(screen.getByRole("heading", { level: 2, name: "No workflow named gone" })).toBeTruthy()
  })

  it("names a file that cannot be parsed under the page's title, and says why", () => {
    workflows = { data: { definitions: [], errors: [{ path: "/repo/.legato/workflows/broken.workflow.yaml", error: "line 3: bad indent" }] } as unknown as WorkflowDiscovery, loading: false, error: null }
    renderAt("/workflows/broken")
    expect(titles()).toEqual(["Workflows"])
    expect(screen.getByRole("heading", { level: 2, name: "broken" })).toBeTruthy()
    expect(screen.getByRole("alert").textContent).toContain("line 3: bad indent")
  })

  it("keeps the workflow it has when a refresh fails", () => {
    workflows = { data: discover(definition), loading: true, error: "server down" }
    renderAt()
    expect(screen.getByRole("heading", { name: "Fix a bug" })).toBeTruthy()
  })

  it("says why a copy of a built-in failed, and lets it be tried again", async () => {
    workflows = { data: discover({ ...definition, name: "review-loop", source: "builtin:review-loop", editable: false }), loading: false, error: null }
    copyBuiltInWorkflow.mockRejectedValue(new Error("a workflow named review-loop-copy exists"))
    renderAt("/workflows/review-loop")
    const copy = screen.getByRole("button", { name: /Copy to my workflows/ })
    fireEvent.click(copy)
    expect((await screen.findByRole("alert")).textContent).toBe("a workflow named review-loop-copy exists")
    expect((copy as HTMLButtonElement).disabled).toBe(false)
  })

  it("stays on a built-in whose copy keeps its name", async () => {
    workflows = { data: discover({ ...definition, name: "triage", source: "builtin:triage", editable: false }), loading: false, error: null }
    copyBuiltInWorkflow.mockResolvedValue({ name: "triage" })
    renderAt("/workflows/triage")
    fireEvent.click(screen.getByRole("button", { name: /Copy to my workflows/ }))
    await vi.waitFor(() => expect(copyBuiltInWorkflow).toHaveBeenCalled())
    expect(screen.queryByText("Editing")).toBeNull()
  })

  it("says when the server sent no graph, and keeps the cards and notices", () => {
    workflows = { data: discover({ ...definition, graph: undefined, warnings: [{ severity: "warning", message: "step fix: no prompt", line: 4, column: 2 }] }), loading: false, error: null }
    renderAt()
    const section = screen.getByRole("region", { name: "Workflow graph" })
    expect(within(section).getByText("This Legato sent no graph for this workflow.")).toBeTruthy()
    expect(within(section).getByRole("list", { name: "Warnings" }).textContent).toContain("4:2 step fix: no prompt")
    expect(within(section).getByRole("region", { name: "Inputs" })).toBeTruthy()
    expect(within(section).queryByRole("region", { name: "Triggers" })).toBeNull()
  })

  it("says why a file is read-only, but not for a built-in", () => {
    renderAt()
    unfold("About")
    expect(within(card("About")).getByText("Read-only here: it belongs to a repository Legato does not write")).toBeTruthy()
    expect(screen.queryByRole("link", { name: /Edit/ })).toBeNull()
    cleanup()
    workflows = { data: discover({ ...definition, source: "builtin:fix" }), loading: false, error: null }
    renderAt()
    unfold("About")
    expect(within(card("About")).queryByText(/Read-only here/)).toBeNull()
  })

  it("opens a manual trigger's panel, which says how to run it", () => {
    renderAt()
    fireEvent.click(within(screen.getByRole("list", { name: "Triggers" })).getByRole("button", { name: "Run by hand" }))
    const panel = screen.getByRole("complementary", { name: "Run by hand" })
    expect(within(panel).getByText("Trigger · Run by hand")).toBeTruthy()
    expect(panel.textContent).toContain("Run this workflow yourself with Run, from a card or through the API.")
  })

  it("opens another trigger's panel with how it starts, its loop stop and its file, paused in its row", () => {
    renderAt()
    const row = within(screen.getByRole("list", { name: "Triggers" })).getByRole("button", { name: /Every morning/ })
    expect(row.textContent).toContain("paused")
    fireEvent.click(row)
    const panel = screen.getByRole("complementary", { name: "Every morning" })
    expect(panel.textContent).toContain("Asks you before each run")
    expect(panel.textContent).toContain("Loop stop: 3 runs per item per day")
    expect(panel.textContent).toContain("The file says paused")
    expect(panel.textContent).toContain("cron")
  })

  it("opens a step's panel with its type", () => {
    renderAt()
    unfold("Steps")
    fireEvent.click(within(screen.getByRole("list", { name: "Steps outline" })).getByRole("button", { name: /Fix it/ }))
    const panel = screen.getByRole("complementary", { name: "Fix it" })
    expect(within(panel).getByText(/^Step ·/)).toBeTruthy()
  })
})
