import { lazy } from "react"
import { render, screen } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { describe, expect, it, vi } from "vitest"
import { Layout } from "../shell/Layout"

vi.mock("../../hooks/useNavigationSummary", () => ({ useNavigationSummary: () => ({ data: { agents: 0, attention: 0, review: 0, plans: 0, workflow_attention: 0 } }) }))
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => ({ connected: true }) }))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: undefined }) }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ servers: [], activeServerName: "Local", baseUrl: "", setActiveServer: vi.fn() }) }))
vi.mock("../../hooks/useReview", () => ({ useReviewQueue: () => ({ data: [] }) }))
vi.mock("../../hooks/usePlan", () => ({ usePlans: () => ({ data: [] }) }))
vi.mock("../../hooks/useAttention", () => ({ useAttention: () => ({ data: [], dataUpdatedAt: 0, refreshing: false }) }))
vi.mock("../../hooks/useWorkflow", () => ({ useWorkflowRuns: () => ({ data: [] }) }))
vi.mock("../attention/NeedsYouRail", () => ({ NeedsYouRail: () => null }))
vi.mock("../PlanApprovalModal", () => ({ PlanApprovalModal: () => null }))
vi.mock("../OfflineDialog", () => ({ OfflineDialog: () => null }))
vi.mock("../../hooks/useAgentSelection", () => ({ AgentSelectionProvider: ({ children }: { children: React.ReactNode }) => children }))

describe("a page in its own chunk", () => {
  it("shows the loading state inside the layout until its chunk arrives", async () => {
    let arrive: (page: { default: () => React.JSX.Element }) => void = () => {}
    const Page = lazy(() => new Promise<{ default: () => React.JSX.Element }>(resolve => { arrive = resolve }))
    render(<MemoryRouter initialEntries={["/audit"]}><Routes><Route element={<Layout />}><Route path="/audit" element={<Page />} /></Route></Routes></MemoryRouter>)

    // The layout's navigation stays while the page loads.
    expect(screen.getByRole("link", { name: "Audit" })).toBeTruthy()
    expect(screen.getByRole("status", { name: "Loading the page" })).toBeTruthy()

    arrive({ default: () => <h1>Audit route</h1> })
    expect(await screen.findByRole("heading", { name: "Audit route" })).toBeTruthy()
    expect(screen.queryByRole("status", { name: "Loading the page" })).toBeNull()
  })
})

describe("a page that fails to draw", () => {
  it("shows its error inside the layout, and the navigation stays (LEG-797)", () => {
    const quiet = vi.spyOn(console, "error").mockImplementation(() => {})
    function Broken(): React.JSX.Element { throw new Error("brief.items is undefined") }
    render(<MemoryRouter initialEntries={["/audit"]}><Routes><Route element={<Layout />}><Route path="/audit" element={<Broken />} /></Route></Routes></MemoryRouter>)
    expect(screen.getByRole("alert").textContent).toContain("brief.items is undefined")
    expect(screen.getByRole("link", { name: "Audit" })).toBeTruthy()
    quiet.mockRestore()
  })
})
