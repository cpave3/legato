import { cleanup, render, screen } from "@testing-library/react"
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { AttentionRoute } from "../App"

vi.mock("../pages/lazyPages", async () => {
  const names = ["AttentionPage", "AuditPage", "LearningDetailPage", "LearningsPage", "MacrosPage", "MissionControlPage", "MissionItemPage", "PlanPage", "PlanQueuePage", "RemotePage", "ReportsPage", "UsagePage",
    "ReviewBriefPage", "ReviewQueuePage", "ReviewTourPage", "SessionHistoryPage", "SettingsPage", "ShippingPage", "WorkflowEditPage", "WorkflowPage", "WorkflowRunPage", "WorkflowsPage"]
  return Object.fromEntries(names.map((name) => [name, () => <h1>{name}</h1>]))
})

function Where() {
  const { pathname, search } = useLocation()
  return <p data-testid="where">{pathname + search}</p>
}

function at(entry: string) {
  render(<MemoryRouter initialEntries={[entry]}><Where /><Routes><Route path="/attention" element={<AttentionRoute />} /><Route path="*" element={<h1>Other</h1>} /></Routes></MemoryRouter>)
  return screen.getByTestId("where").textContent
}

afterEach(cleanup)

describe("the Attention addresses", () => {
  it("lead to Mission Control, with what they name", () => {
    expect(at("/attention")).toBe("/mission")
    cleanup()
    expect(at("/attention?approval=ap-1")).toBe("/mission?approval=ap-1")
  })

  it("but for the list of every item", () => {
    expect(at("/attention?view=all")).toBe("/attention?view=all")
    expect(screen.getByRole("heading").textContent).toBe("AttentionPage")
  })
})
