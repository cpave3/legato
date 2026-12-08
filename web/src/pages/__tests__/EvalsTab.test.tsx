import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { WorkflowsPage } from "../WorkflowsPage"
import type { EvalSummary } from "../../lib/evals"

const { evals } = vi.hoisted(() => ({ evals: { data: [] as EvalSummary[] } }))

const prodErrors: EvalSummary = {
  name: "prod-errors", path: "/home/me/.config/legato/evals/prod-errors.eval.yaml", folder: "global", valid: true, kind: "live", mode: "shadow",
  subject: { workflow: "autopilot-prod-errors", step: "check-errors" }, variants: ["baseline", "chimera"], tags: ["nightly"], scorers: 4,
  errors: [], warnings: [{ severity: "warning", message: "step \"check-errors\" pins its account", path: "subject.step", line: 3, column: 10 }],
}
const ghost: EvalSummary = {
  name: "ghost", path: "/home/me/.config/legato/evals/ghost.eval.yaml", valid: false, kind: "live", subject: { workflow: "no-such-workflow" }, scorers: 1,
  errors: [{ severity: "error", message: "workflow \"no-such-workflow\" is not found", path: "subject.workflow", line: 3, column: 22 }], warnings: [],
}
const follows: EvalSummary = {
  name: "follows-instructions", path: "/repo/.legato/evals/follows.eval.yaml", valid: true, kind: "pure", subject: { inline: true, step: "work" }, scorers: 2, cases: 3,
  schedule: "Every day at 02:00", errors: [], warnings: [],
}

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useWorkflow", () => ({
  useEvals: () => ({ data: evals.data, loading: false, error: null, updatedAt: Date.now(), refresh: vi.fn() }),
  useWorkflows: () => ({ data: { definitions: [], errors: [] }, refresh: vi.fn() }),
  useWorkflowRuns: () => ({ data: [], refresh: vi.fn() }),
  useWorkflowStats: () => ({ data: null, refresh: vi.fn() }),
  useWorkflowMap: () => ({ data: null, refresh: vi.fn() }),
}))

function open(entry = "/workflows?tab=evals") {
  render(<MemoryRouter initialEntries={[entry]}><WorkflowsPage /></MemoryRouter>)
}

afterEach(() => { cleanup(); evals.data = [] })

describe("the Evals tab", () => {
  it("lists the evals that do not load first, with their errors, then the live and pure ones", () => {
    evals.data = [follows, ghost, prodErrors]
    open()
    expect(screen.getByRole("tab", { name: "Evals" }).getAttribute("aria-selected")).toBe("true")
    expect(screen.getAllByRole("region").map(region => region.getAttribute("aria-label"))).toEqual(["Do not load", "Live", "Pure"])

    const broken = within(screen.getByRole("region", { name: "Do not load" })).getByRole("listitem", { name: "ghost" })
    expect(within(broken).getByText("1 error")).toBeTruthy()
    expect(within(broken).getByText("workflow \"no-such-workflow\" is not found")).toBeTruthy()

    const live = within(screen.getByRole("region", { name: "Live" })).getByRole("listitem", { name: "prod-errors" })
    expect(within(live).getByText("Shadow")).toBeTruthy()
    expect(within(live).getByText("nightly")).toBeTruthy()
    expect(within(live).getByText("1 warning")).toBeTruthy()
    // The row opens the eval's page; its subject is named in it, not a
    // second link inside the row's.
    expect(within(live).getAllByRole("link").map(link => link.getAttribute("href"))).toEqual(["/workflows/evals/prod-errors"])
    expect(live.textContent).toContain("Measures autopilot-prod-errors")
    expect(live.textContent).toContain("variants baseline, chimera")

    const pure = within(screen.getByRole("region", { name: "Pure" })).getByRole("listitem", { name: "follows-instructions" })
    expect(within(pure).getByText("Loads")).toBeTruthy()
    expect(pure.textContent).toContain("Its own steps")
    expect(pure.textContent).toContain("3 cases")
    expect(pure.textContent).toContain("Every day at 02:00")
  })

  it("says how to write one when there are none", () => {
    open()
    expect(screen.getByText("No evals yet")).toBeTruthy()
    expect(screen.getByRole("link", { name: "Write an eval" }).getAttribute("href")).toContain("/using/evals/")
  })

  it("is the third tab, reached from the others", () => {
    evals.data = [prodErrors]
    open("/workflows?tab=runs")
    fireEvent.click(screen.getByRole("tab", { name: "Evals" }))
    expect(screen.getByRole("listitem", { name: "prod-errors" })).toBeTruthy()
    expect(screen.getAllByRole("tab").map(tab => tab.textContent)).toEqual(["Runs", "Workflows", "Evals"])
  })
})
