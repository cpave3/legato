import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, render, screen, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { createQueryClient, queryKeys } from "../../lib/query"
import type { WorkflowRunView } from "../../lib/workflow"
import { mockReactFlow } from "../../test/reactFlow"
import { WorkflowRunPage } from "../WorkflowRunPage"

// LEG-923: a shadow's run page names its primary and shows each captured
// effect, Slack with its buttons disabled, beside what the primary sent.
mockReactFlow()

const { fetchRun } = vi.hoisted(() => ({ fetchRun: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/workflow", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/workflow")>()), fetchWorkflowRun: fetchRun }))
vi.mock("../../lib/evalScores", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalScores")>()), fetchRunScores: async () => ({ run_id: "wr-1", scores: [] }) }))
vi.mock("../../lib/evalTrace", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalTrace")>()), fetchRunTrace: async () => ({ run_id: "wr-1", workflow: "health-check", digest: "d", status: "succeeded", steps: [] }) }))

afterEach(cleanup)

const base = { workflow_name: "health-check", workflow_title: "Health check", definition_source: "/w/health-check.yaml", definition_digest: "d", definition_json: "{}", inputs_json: "{}", status: "succeeded", current_step_id: "", created_at: "2026-12-07T10:00:00Z" }
const step = (step_id: string, step_order: number, title: string, executor_type: string, extra = {}) => ({ run_id: "wr-1", step_id, path: step_id, step_order, title, executor_type, definition_json: "{}", resolved_inputs_json: "{}", outputs_json: "{}", status: "succeeded", latest_attempt: 1, ...extra })

function show(view: unknown) {
  fetchRun.mockResolvedValue(view)
  const client = createQueryClient()
  client.setQueryData(queryKeys.workflowRun("", "wr-1"), view as WorkflowRunView)
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
}

const shadowView = {
  run: { ...base, id: "wr-1", trial_mode: "shadow", trial_refusals: 1 },
  shadow_of: { trial_id: "et-1", eval: "health", variant: "chimera", status: "applied", primary_run_id: "wr-primary", run_id: "wr-1" },
  steps: [
    step("post", 0, "Post the report", "chat.message.send", {
      captured: {
        effect: "chat.message.send", provider: "slack", captured_at: "2026-12-07T10:01:00Z",
        payload: { bot: "slack", channel: "C1", text: "Shadow report: 3 issues", buttons: [{ label: "Ack", value: "ack" }] },
        primary: { run_id: "wr-primary", status: "succeeded", resolved_inputs_json: JSON.stringify({ bot: "slack", channel: "C1", text: "Real report: 2 issues", buttons: [{ label: "Ack", value: "ack" }] }), outputs_json: JSON.stringify({ message_id: "1700.1" }) },
      },
    }),
    step("work", 1, "Look into it", "agent.run", { trial_refusals: ["jira write on AG-1 was refused without asking: shadow"] }),
  ],
  attempts: [], artifacts: [],
}

describe("a shadow's run page", () => {
  it("says it is a shadow of its primary and that it sent nothing", () => {
    show(shadowView)
    const banner = screen.getByRole("note", { name: /Shadow/ })
    expect(banner.textContent).toContain("Shadow of wr-primary — nothing sent")
    expect(within(banner).getByRole("link", { name: "wr-primary" }).getAttribute("href")).toBe("/workflows/runs/wr-primary")
    expect(banner.textContent).toContain("health")
  })

  it("shows each captured step with its badge, Slack's buttons disabled, beside the primary's real message", () => {
    show(shadowView)
    const card = screen.getByRole("region", { name: "Captured effects" })
    const item = within(card).getByRole("article", { name: "Post the report" })
    expect(within(item).getByText("Captured")).toBeTruthy()
    const shadow = within(item).getByRole("group", { name: "Would have sent" })
    expect(shadow.textContent).toContain("Shadow report: 3 issues")
    expect(within(shadow).getByRole("button", { name: "Ack" })).toHaveProperty("disabled", true)
    const real = within(item).getByRole("group", { name: /Sent by wr-primary/ })
    expect(real.textContent).toContain("Real report: 2 issues")
    expect(within(real).getByRole("button", { name: "Ack" })).toHaveProperty("disabled", true)
  })

  it("marks the captured step in its list and says what a step's agent was refused", () => {
    show(shadowView)
    const steps = within(screen.getByRole("list", { name: "Steps" })).getAllByRole("listitem")
    expect(steps[0].textContent).toContain("Captured")
    expect(steps[1].textContent).not.toContain("Captured")
    expect(screen.getByText(/jira write on AG-1 was refused without asking/)).toBeTruthy()
  })
})

describe("a primary's run page", () => {
  it("links to its shadows and says why one was skipped", () => {
    show({
      run: { ...base, id: "wr-1" },
      shadows: [
        { trial_id: "et-1", eval: "health", variant: "chimera", status: "applied", primary_run_id: "wr-1", run_id: "wr-shadow" },
        { trial_id: "et-2", eval: "other", variant: "codex", status: "skipped", reason: "sandbox_off", primary_run_id: "wr-1" },
      ],
      steps: [step("post", 0, "Post the report", "chat.message.send")], attempts: [], artifacts: [],
    })
    const note = screen.getByRole("note", { name: /Shadows/ })
    expect(within(note).getByRole("link", { name: "wr-shadow" }).getAttribute("href")).toBe("/workflows/runs/wr-shadow")
    expect(note.textContent).toContain("Legato's sandbox is off")
    expect(screen.queryByRole("region", { name: "Captured effects" })).toBeNull()
  })
})
