import { fireEvent, render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"
import { WorkflowsPage } from "../WorkflowsPage"
import type { WorkflowRun } from "../../lib/workflow"

const base = { definition_source: "test", definition_digest: "d", inputs_json: "{}", created_at: "2026-07-28T10:00:00Z", current_step_id: "", status: "succeeded" }
const real: WorkflowRun = { ...base, id: "wr-real", workflow_name: "health-check", workflow_title: "Health check" }
const shadow: WorkflowRun = { ...base, id: "wr-shadow", workflow_name: "health-check", workflow_title: "Health check (shadow)", trial_mode: "shadow" }
const { useWorkflowRuns } = vi.hoisted(() => ({ useWorkflowRuns: vi.fn() }))
vi.mock("../../hooks/useWorkflow", () => ({
  useWorkflows: () => ({ data: { definitions: [], errors: [] }, refresh: vi.fn() }),
  useWorkflowMap: () => ({ data: null, loading: false, error: null, refresh: vi.fn() }),
  useWorkflowStats: () => ({ data: null, refresh: vi.fn() }),
  useWorkflowRuns,
}))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

describe("the Runs tab and eval trials", () => {
  beforeEach(() => {
    // codeeval-ignore lost-errors/empty-handler: a test environment without storage has nothing to clear
    try { localStorage.clear() } catch { /* no storage */ }
    useWorkflowRuns.mockImplementation((trials?: boolean) => ({ data: trials ? [shadow, real] : [real], refresh: vi.fn() }))
  })

  it("leaves the runs an eval started out until the Eval trials filter is on, then marks them", () => {
    render(<MemoryRouter><WorkflowsPage /></MemoryRouter>)
    expect(screen.queryByText("Health check (shadow)")).toBeNull()
    const filter = screen.getByRole("button", { name: /Eval trials/ })
    expect(filter.getAttribute("aria-pressed")).toBe("false")
    fireEvent.click(filter)
    expect(useWorkflowRuns).toHaveBeenLastCalledWith(true)
    expect(screen.getByRole("button", { name: /Eval trials/ }).getAttribute("aria-pressed")).toBe("true")
    const row = screen.getByText("Health check (shadow)").closest("li")!
    expect(row.textContent).toContain("Shadow trial")
    expect(screen.getByText("Health check").closest("li")!.textContent).not.toContain("trial")
  })
})
