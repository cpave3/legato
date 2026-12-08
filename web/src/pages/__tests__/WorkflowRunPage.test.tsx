import { QueryClientProvider } from "@tanstack/react-query"
import { createQueryClient, queryKeys } from "../../lib/query"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"
import type { WorkflowRunView } from "../../lib/workflow"
import { WorkflowRunPage } from "../WorkflowRunPage"

const { fetchArtifact, fetchRun, triggerStep, retryStep, resumeStep, promptStep, anotherPass, cancelRun, stepAction } = vi.hoisted(() => ({ fetchArtifact: vi.fn(), fetchRun: vi.fn(), triggerStep: vi.fn(), retryStep: vi.fn(), resumeStep: vi.fn(), promptStep: vi.fn(), anotherPass: vi.fn(), cancelRun: vi.fn(), stepAction: vi.fn() }))

const { goTo } = vi.hoisted(() => ({ goTo: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: goTo }))
// The page also reads the run's trace (LEG-910); these tests are not about it.
// The run's eval scores (LEG-915): none here, so the Scores card stays out of the way.
vi.mock("../../lib/evalScores", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalScores")>()), fetchRunScores: async () => ({ run_id: "wr-1", scores: [] }) }))
vi.mock("../../lib/evalTrace", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/evalTrace")>()), fetchRunTrace: async () => ({ run_id: "wr-1", workflow: "plan-task", digest: "d", status: "running", steps: [] }) }))
vi.mock("../../lib/workflow", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/workflow")>()), fetchWorkflowRun: fetchRun, fetchWorkflowArtifact: fetchArtifact, triggerWorkflowStep: triggerStep, retryWorkflowStep: retryStep, resumeWorkflowStep: resumeStep, promptWorkflowStep: promptStep, anotherReviewPass: anotherPass, cancelWorkflow: cancelRun, workflowStepAction: stepAction }))

const run = { id: "wr-1", workflow_name: "plan-task", workflow_title: "Plan jgek1vt3", definition_source: "/w/plan-task.yaml", definition_digest: "d", definition_json: JSON.stringify({ title: "Plan a task" }), inputs_json: '{"task":"jgek1vt3"}', related_task_id: "jgek1vt3", related_task_title: "Sync retries hammer Jira", created_at: "2026-07-28T10:00:00Z", started_at: "2026-07-28T10:00:00Z" }
const stepRun = (step_id: string, step_order: number, title: string, executor_type: string, status: string, extra = {}) => ({ run_id: "wr-1", step_id, step_order, title, executor_type, definition_json: "{}", resolved_inputs_json: "{}", outputs_json: "{}", status, latest_attempt: status === "pending" ? 0 : 1, ...extra })
const agentAttempt = (extra = {}) => ({ id: "wa-1", run_id: "wr-1", step_id: "plan", attempt_number: 1, executor_type: "agent.run", agent_session_id: 7, task_id: "task-1", agent_kind: "claude-code", working_dir: "/repo", status: "waiting_agent", started_at: "2026-07-28T10:00:00Z", ...extra })

function show(data: unknown) {
  fetchRun.mockResolvedValue(data)
  const client = createQueryClient()
  client.setQueryData(queryKeys.workflowRun("", "wr-1"), data as WorkflowRunView)
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
  return client
}
const now = () => screen.getByRole("region", { name: "Now" })

describe("WorkflowRunPage", () => {
  beforeEach(() => { cleanup(); fetchRun.mockReset(); fetchArtifact.mockReset(); triggerStep.mockReset(); retryStep.mockReset(); resumeStep.mockReset(); promptStep.mockReset(); anotherPass.mockReset(); cancelRun.mockReset(); stepAction.mockReset(); goTo.mockReset().mockReturnValue({ live: null, ended: null, related: [], loading: false }); vi.stubGlobal("URL", { ...URL, createObjectURL: vi.fn(() => "blob:test"), revokeObjectURL: vi.fn() }) })

  it("keeps the run and expanded steps on refresh failure, then retries", async () => {
    const data = { run: { ...run, status: "succeeded" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "succeeded", { outputs_json: '{"risk":"low"}' })], attempts: [], artifacts: [] }
    const client = show(data)
    fireEvent.click(screen.getByRole("button", { name: /Write the plan/ }))
    fetchRun.mockRejectedValueOnce(new Error("Server unavailable"))
    await act(async () => { await client.invalidateQueries({ queryKey: queryKeys.workflowRun("", "wr-1") }) })
    await waitFor(() => expect(fetchRun).toHaveBeenCalled())
    expect((await screen.findByRole("alert")).textContent).toContain("Showing saved run")
    expect(screen.getByRole("heading", { level: 2, name: run.workflow_title })).toBeTruthy()
    expect(screen.getByRole("button", { name: /Write the plan/ }).getAttribute("aria-expanded")).toBe("true")
    fetchRun.mockResolvedValueOnce({ ...data, run: { ...data.run, workflow_title: "Updated plan" } })
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByRole("heading", { name: "Updated plan" })).toBeTruthy()
    expect(screen.queryByRole("alert")).toBeNull()
  })

  it("is titled Workflows, with the way back to the runs, while it loads and when the run cannot load", async () => {
    fetchRun.mockReturnValue(new Promise(() => {}))
    render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
    expect(screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)).toEqual(["Workflows"])
    expect(screen.getByRole("link", { name: "All runs" }).getAttribute("href")).toBe("/workflows?tab=runs")
    cleanup()
    fetchRun.mockReset()
    fetchRun.mockRejectedValue(new Error("no run wr-1"))
    const client = createQueryClient()
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
    expect((await screen.findByRole("alert")).textContent).toContain("Could not load the run: no run wr-1")
    expect(screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)).toEqual(["Workflows"])
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy()
  })

  it("leads the header's actions with Go to agent, to the agent of the step the run is on", () => {
    goTo.mockReturnValue({ live: { id: 1, task_id: "wf-agent", task_title: "Write the plan", status: "running" }, ended: null, related: [], loading: false })
    show({
      run: { ...run, task_id: "wf-task", status: "running", current_step_id: "plan" },
      steps: [stepRun("plan", 0, "Write the plan", "agent.run", "running", { latest_attempt: 2 })],
      attempts: [agentAttempt({ agent_id: "old-agent" }), agentAttempt({ id: "wa-2", attempt_number: 2, agent_id: "wf-agent" })],
      artifacts: [],
    })
    expect(goTo).toHaveBeenCalledWith({ agentId: "wf-agent", taskId: "wf-task", fallbackTaskId: "jgek1vt3" })
    const link = screen.getByRole("link", { name: "Go to agent" })
    expect(link.getAttribute("href")).toBe("/agents?task=wf-agent")
    expect(link.compareDocumentPosition(screen.getByRole("button", { name: "Cancel run" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it("leads to the run's own task and then its card when the step it is on has no agent", () => {
    show({ run: { ...run, task_id: "wf-task", status: "succeeded" }, steps: [stepRun("plan", 0, "Write the plan", "task.note", "succeeded")], attempts: [], artifacts: [] })
    expect(goTo).toHaveBeenCalledWith({ agentId: undefined, taskId: "wf-task", fallbackTaskId: "jgek1vt3" })
  })

  it("warns when an agent step finished with no output (LEG-532)", () => {
    const warning = "This step finished with no output. Anything its agent wrote in chat is gone: the agent was removed."
    show({ run: { ...run, status: "succeeded", output_warning: "“Write the digest” finished with no output" }, steps: [stepRun("digest", 0, "Write the digest", "agent.run", "succeeded", { output_warning: warning })], attempts: [], artifacts: [] })
    expect(within(now()).getByText("No output")).toBeTruthy()
    expect(now().textContent).toContain(warning)
    const row = within(screen.getByRole("list", { name: "Steps" })).getByRole("button", { name: /Write the digest/ })
    expect(row.getAttribute("aria-expanded")).toBe("true")
    expect(screen.getAllByText(warning).length).toBe(2)
  })

  it("names the Claude account an agent step launched with (LEG-715)", () => {
    show({ run: { ...run, status: "failed", current_step_id: "plan" }, steps: [stepRun("plan", 0, "Plan", "agent.run", "failed", { error: "boom" })], attempts: [agentAttempt({ status: "failed", account: "default" })], artifacts: [] })
    expect(document.body.textContent).toContain("claude-code · Default account")
  })

  it("says what the run is for, its state and the step it is on", () => {
    show({ run: { ...run, status: "running", current_step_id: "plan", inputs_json: JSON.stringify({ task: { id: "jgek1vt3", title: "Sync retries hammer Jira", metadata: {} } }) }, steps: [stepRun("read", 0, "Read the task", "task.context", "succeeded"), stepRun("plan", 1, "Write the plan", "agent.run", "waiting_agent"), stepRun("note", 2, "Attach the plan", "task.note", "pending")], attempts: [agentAttempt({ agent_activity: "working" })], artifacts: [] })
    expect(screen.getByRole("heading", { level: 2, name: "Plan jgek1vt3" })).toBeTruthy()
    expect(screen.getByRole("heading", { level: 2, name: "Plan jgek1vt3" }).closest("[data-item-heading]")).not.toBeNull()
    expect(screen.getByRole("list", { name: "Steps" }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("reading")
    expect(screen.getByRole("link", { name: "jgek1vt3" }).getAttribute("href")).toBe("/board?highlight_task=jgek1vt3")
    expect(document.body.textContent).toContain("Plan a task")
    expect(document.body.textContent).toContain("Sync retries hammer Jira")
    expect(document.body.textContent).toContain("Step 2 of 3 · Write the plan")
    expect(within(now()).getByText(/claude-code is working/)).toBeTruthy()
    expect(within(now()).getByRole("link", { name: "Open agent" }).getAttribute("href")).toBe("/agents?task=task-1&workflow=wr-1")
    expect(screen.getByRole("button", { name: "Cancel run" })).toBeTruthy()
    expect(screen.getByText("task").nextElementSibling?.textContent).toBe("jgek1vt3 Sync retries hammer Jira")
    const steps = within(screen.getByRole("list", { name: "Steps" })).getAllByRole("listitem")
    expect(steps.map(step => step.textContent)).toEqual([expect.stringContaining("Read the task"), expect.stringContaining("Write the plan"), expect.stringContaining("Attach the plan")])
  })

  it("offers another pass while a review loop waits, and says why one is refused", async () => {
    show({ run: { ...run, status: "running", current_step_id: "review" }, steps: [stepRun("review", 0, "Review in passes", "github.pr.review_passes", "waiting"), stepRun("note", 1, "Note the outcome", "task.note", "pending")], attempts: [], artifacts: [] })
    expect(within(now()).getByText("Review in passes")).toBeTruthy()
    anotherPass.mockRejectedValueOnce(new Error("a pass is running already"))
    fireEvent.click(within(now()).getByRole("button", { name: "Run another pass" }))
    expect(anotherPass).toHaveBeenCalledWith("", "wr-1", "review")
    expect((await within(now()).findByRole("alert")).textContent).toContain("a pass is running already")
  })

  it("says where a review loop stands, with its reviews", () => {
    const review = (details: unknown) => show({ run: { ...run, status: "running", current_step_id: "review" }, steps: [stepRun("review", 0, "Review in passes", "github.pr.review_passes", "waiting")], attempts: [], artifacts: [], details: { review: details } })
    const reviews = [{ pass: 1, pr: 12, url: "https://github.com/acme/widget/pull/12#pullrequestreview-1" }]
    review({ phase: "reviewing", pass: 2, summary: "Reviewing · pass 2", blocking_open: 0, reviews })
    expect(within(now()).getByText("Reviewing · pass 2")).toBeTruthy()
    expect(within(now()).queryByRole("button", { name: "Run another pass" })).toBeNull()
    expect(within(now()).getByRole("link", { name: "Pass 1 review of #12" }).getAttribute("href")).toBe(reviews[0].url)
    cleanup()
    review({ phase: "waiting_for_author", pass: 1, summary: "Waiting for author · 3 blocking", blocking_open: 3, reviews })
    expect(within(now()).getByText("Waiting for author · 3 blocking")).toBeTruthy()
    expect(within(now()).getByRole("button", { name: "Run another pass" })).toBeTruthy()
    cleanup()
    review({ phase: "stuck", pass: 3, summary: "Stuck: the review reached its limit of 3 passes", blocking_open: 1, reason: "the review reached its limit of 3 passes", reviews })
    expect(within(now()).getByText("Stuck: the review reached its limit of 3 passes")).toBeTruthy()
    expect(within(now()).getByRole("button", { name: "Run another pass" })).toBeTruthy()
    cleanup()
    review({ phase: "clean", pass: 1, summary: "Approved", blocking_open: 0, reviews })
    expect(within(now()).getByText("Approved")).toBeTruthy()
  })

  it("says a completed step waits for its agent's stop, and what checks it", () => {
    const held = (held: unknown, activity = "working") => show({ run: { ...run, status: "running", current_step_id: "plan" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "waiting_agent")], attempts: [agentAttempt({ agent_activity: activity, held })], artifacts: [] })
    held({ signal: "complete", since: "2026-07-28T10:04:00Z", checking: "checking codeeval" })
    expect(within(now()).getByText("Write the plan is done · checking codeeval")).toBeTruthy()
    expect(within(now()).getByText(/goes on once the agent's managed hooks let its turn end/)).toBeTruthy()
    expect(within(now()).getByRole("link", { name: "Open agent" })).toBeTruthy()
    cleanup()
    held({ signal: "finished", since: "2026-07-28T10:04:00Z" })
    expect(within(now()).getByText("Write the plan is done · the agent works on")).toBeTruthy()
  })

  it("says an agent went idle, with a way to nudge it", () => {
    // An idle agent is a fact of the attempt: whether it needs the operator is
    // the engine's to say, and the run's own state stays Running.
    show({ run: { ...run, status: "running", current_step_id: "plan" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "waiting_agent")], attempts: [agentAttempt({ attention_reason: "agent idle before step completion", agent_activity: "idle" })], artifacts: [] })
    expect(document.body.textContent).not.toContain("Needs you")
    expect(within(now()).getByText("The agent went idle before finishing “Write the plan”")).toBeTruthy()
    expect(within(now()).getByRole("link", { name: "Open agent" })).toBeTruthy()
    promptStep.mockResolvedValue({})
    fireEvent.click(within(now()).getByRole("button", { name: "Prompt to continue" }))
    expect(promptStep).toHaveBeenCalledWith("", "wr-1", "plan")
  })

  it("lets the operator end a run that waits for its agent to end", async () => {
    triggerStep.mockResolvedValue({})
    show({ run: { ...run, status: "waiting", current_step_id: "end", task_id: "task-1" }, steps: [stepRun("agent", 0, "Run agent", "agent.run", "succeeded"), stepRun("end", 1, "Finish", "worktree.remove", "waiting_manual", { definition_json: '{"trigger":"agent_ended"}' })], attempts: [], artifacts: [] })
    expect(document.body.textContent).toContain("Running")
    expect(within(now()).getByText("Finish starts when the agent ends")).toBeTruthy()
    expect(within(now()).getByRole("link", { name: "Open agent" }).getAttribute("href")).toBe("/agents?task=task-1&workflow=wr-1")
    expect(within(now()).queryByRole("button", { name: "Run step" })).toBeNull()
    fireEvent.click(within(now()).getByRole("button", { name: "End now" }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove worktree" }))
    await waitFor(() => expect(triggerStep).toHaveBeenCalledWith("", "wr-1", "end", false))
  })

  it("reads how a step starts from start, as a step's definition now says it", () => {
    show({ run: { ...run, status: "waiting", current_step_id: "end", task_id: "task-1" }, steps: [stepRun("agent", 0, "Run agent", "agent.run", "succeeded"), stepRun("end", 1, "Finish", "worktree.remove", "waiting_manual", { definition_json: '{"start":"agent_ended"}' })], attempts: [], artifacts: [] })
    expect(within(now()).getByText("Finish starts when the agent ends")).toBeTruthy()
    expect(within(now()).getByRole("button", { name: "End now" })).toBeTruthy()
  })

  it("never shows the value of a secret input", () => {
    show({ run: { ...run, status: "running", current_step_id: "read", related_task_id: undefined, related_task_title: undefined, definition_json: JSON.stringify({ title: "Deploy", inputs: { token: { type: "string", secret: true } } }), inputs_json: JSON.stringify({ token: "s3cret", env: "staging" }) }, steps: [stepRun("read", 0, "Read", "task.context", "running", { resolved_inputs_json: JSON.stringify({ token: "s3cret" }) })], attempts: [], artifacts: [] })
    fireEvent.click(screen.getByRole("button", { name: /Read/ }))
    expect(document.body.textContent).not.toContain("s3cret")
    expect(document.body.textContent).toContain("staging")
  })

  it("says what a manual step will do and runs it", async () => {
    triggerStep.mockResolvedValue({})
    show({ run: { ...run, status: "waiting", current_step_id: "approve", needs_attention: true, attention_reason: "manual action required: Move to Ready" }, steps: [stepRun("approve", 0, "Move to Ready", "task.move", "waiting_manual", { definition_json: '{"trigger":"manual"}', resolved_inputs_json: JSON.stringify({ task: { id: "gpri1ycr", title: "Board search" }, column: "Ready" }) })], attempts: [], artifacts: [] })
    expect(within(now()).getByText("Move to Ready waits for you")).toBeTruthy()
    expect(within(now()).getByText("Moves gpri1ycr “Board search” to Ready.")).toBeTruthy()
    fireEvent.click(within(now()).getByRole("button", { name: "Run step" }))
    await waitFor(() => expect(triggerStep).toHaveBeenCalledWith("", "wr-1", "approve", false))
  })

  it("names the step that failed, its error, and retries it", async () => {
    retryStep.mockResolvedValue({})
    show({ run: { ...run, status: "failed", current_step_id: "move", error: "column \"Shipped\" not found", completed_at: "2026-07-28T10:00:01Z" }, steps: [stepRun("note", 0, "Record release note", "task.note", "succeeded"), stepRun("move", 1, "Move to Shipped", "task.move", "failed", { error: "column \"Shipped\" not found", resolved_inputs_json: '{"column":"Shipped"}' })], attempts: [], artifacts: [] })
    expect(document.body.textContent).toContain("Failed")
    expect(within(now()).getByText("Move to Shipped failed")).toBeTruthy()
    expect(within(now()).getByText("column \"Shipped\" not found")).toBeTruthy()
    fireEvent.click(within(now()).getByRole("button", { name: "Retry step" }))
    await waitFor(() => expect(retryStep).toHaveBeenCalledWith("", "wr-1", "move", false))
    const failed = within(screen.getByRole("list", { name: "Steps" })).getAllByRole("listitem")[1]
    expect(within(failed).getByRole("button", { name: /Move to Shipped/ }).getAttribute("aria-expanded")).toBe("true")
    expect(failed.textContent).toContain("Shipped")
  })

  // A failed run keeps what it holds (a review loop and its pull requests)
  // for Retry: Cancel run is how the operator gives it up instead.
  it("cancels a failed run", async () => {
    cancelRun.mockResolvedValue({})
    show({ run: { ...run, status: "failed", current_step_id: "review", error: "the operator failed it", completed_at: "2026-07-28T10:00:01Z" }, steps: [stepRun("review", 0, "Review in passes", "github.pr.review_passes", "failed", { error: "the operator failed it" })], attempts: [], artifacts: [] })
    fireEvent.click(screen.getByRole("button", { name: "Cancel run" }))
    await waitFor(() => expect(cancelRun).toHaveBeenCalledWith("", "wr-1"))
  })

  it("asks a gate's question and takes the operator's choice", async () => {
    stepAction.mockResolvedValue({})
    show({ run: { ...run, status: "running", current_step_id: "ask", needs_attention: true, attention_reason: "Ship it?" }, steps: [stepRun("ask", 0, "Ask", "gate", "waiting")], attempts: [{ ...agentAttempt({ step_id: "ask", executor_type: "gate", status: "waiting", agent_session_id: undefined, agent_kind: undefined, working_dir: undefined }), needs_attention: true, attention_reason: "Ship it?" }], artifacts: [], details: { ask: { title: "Ship it?", body: "The review is clean.", options: ["Ship", "Hold", "Stop"] } } })
    expect(within(now()).getByText("Ship it?")).toBeTruthy()
    expect(within(now()).getByText("The review is clean.")).toBeTruthy()
    fireEvent.click(within(now()).getByRole("button", { name: "Hold" }))
    await waitFor(() => expect(stepAction).toHaveBeenCalledWith("", "wr-1", "ask", "choose:Hold"))
  })

  // A gate that names its design is the design's decision (LEG-780): it
  // shows the design as it stands, not as it was when the gate opened.
  it("shows the design a gate decides, at its latest revision", () => {
    show({ run: { ...run, status: "running", current_step_id: "ask", needs_attention: true, attention_reason: "Approve the design?" }, steps: [stepRun("ask", 0, "Ask", "gate", "waiting")], attempts: [{ ...agentAttempt({ step_id: "ask", executor_type: "gate", status: "waiting", agent_session_id: undefined, agent_kind: undefined, working_dir: undefined }), needs_attention: true, attention_reason: "Approve the design?" }], artifacts: [], details: { ask: { title: "Approve the design?", options: ["Approve", "Revise", "Stop"], design: "dz-1", subject: { kind: "design", id: "dz-1", title: "Sidebar", status: "proposed", revision: 3, url: "/designs/dz-1" } } } })
    expect(within(now()).getByRole("link", { name: "Design “Sidebar”" }).getAttribute("href")).toBe("/designs/dz-1")
    expect(within(now()).getByText(/revision 3 · proposed/)).toBeTruthy()
    expect(within(now()).queryByRole("link", { name: "Open the plan" })).toBeNull()
  })

  it("links a gate to the plan it decides on", () => {
    show({ run: { ...run, status: "running", current_step_id: "ask", needs_attention: true, attention_reason: "Build it?" }, steps: [stepRun("ask", 0, "Ask", "gate", "waiting")], attempts: [{ ...agentAttempt({ step_id: "ask", executor_type: "gate", status: "waiting", agent_session_id: undefined, agent_kind: undefined, working_dir: undefined }), needs_attention: true, attention_reason: "Build it?" }], artifacts: [], details: { ask: { title: "Build it?", options: ["Build it", "Stop"], plan: "pl-LEG-7-spec" } } })
    expect(within(now()).getByRole("link", { name: "Open the plan" }).getAttribute("href")).toBe("/plans/pl-LEG-7-spec")
  })

  it("shows a paused step's failure with its link, and retries, skips or stops it", async () => {
    stepAction.mockResolvedValue({})
    show({ run: { ...run, status: "waiting", current_step_id: "open", needs_attention: true, attention_reason: "Step failed: Open the loop: held (/workflows/runs/wr-9)" }, steps: [stepRun("open", 0, "Open the loop", "task.context", "paused", { error: "another loop holds it", error_code: "review_loop_active", error_link: "/workflows/runs/wr-9" })], attempts: [], artifacts: [] })
    expect(within(now()).getByText("Open the loop failed")).toBeTruthy()
    expect(within(now()).getByText("another loop holds it")).toBeTruthy()
    expect(within(now()).getByRole("link", { name: /wr-9/ }).getAttribute("href")).toBe("/workflows/runs/wr-9")
    fireEvent.click(within(now()).getByRole("button", { name: "Skip" }))
    await waitFor(() => expect(stepAction).toHaveBeenCalledWith("", "wr-1", "open", "skip"))
    fireEvent.click(within(now()).getByRole("button", { name: "Retry" }))
    await waitFor(() => expect(stepAction).toHaveBeenCalledWith("", "wr-1", "open", "retry"))
    fireEvent.click(within(now()).getByRole("button", { name: "Stop" }))
    await waitFor(() => expect(stepAction).toHaveBeenCalledWith("", "wr-1", "open", "stop"))
  })

  it("says a run a gate stopped is stopped", () => {
    show({ run: { ...run, status: "stopped", current_step_id: "", error: "stopped at the gate: Ship it?", completed_at: "2026-07-28T10:00:01Z" }, steps: [stepRun("ask", 0, "Ask", "gate", "cancelled")], attempts: [], artifacts: [] })
    expect(document.body.textContent).toContain("Stopped")
    expect(document.body.textContent).toContain("stopped at the gate: Ship it?")
  })

  it("says a step whose agent Legato stopped with is suspended, and resumes it", async () => {
    resumeStep.mockResolvedValue({})
    show({ run: { ...run, status: "suspended", current_step_id: "plan", error: "Legato stopped while the agent was working" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "suspended")], attempts: [agentAttempt({ status: "suspended", resumable: true })], artifacts: [] })
    expect(document.body.textContent).toContain("Suspended")
    expect(within(now()).getByText("Write the plan is suspended")).toBeTruthy()
    expect(within(now()).getByRole("button", { name: "Retry step" })).toBeTruthy()
    fireEvent.click(within(now()).getByRole("button", { name: "Resume step" }))
    await waitFor(() => expect(resumeStep).toHaveBeenCalledWith("", "wr-1", "plan"))
  })

  it("offers Resume beside Retry for a step that failed when its agent was interrupted", async () => {
    resumeStep.mockResolvedValue({})
    show({ run: { ...run, status: "failed", current_step_id: "plan", error: "agent exited before step completion" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "failed", { error: "agent exited before step completion" })], attempts: [agentAttempt({ status: "failed", resumable: true })], artifacts: [] })
    expect(within(now()).getByRole("button", { name: "Retry step" })).toBeTruthy()
    fireEvent.click(within(now()).getByRole("button", { name: "Resume step" }))
    await waitFor(() => expect(resumeStep).toHaveBeenCalledWith("", "wr-1", "plan"))
  })

  it("shows what a finished run produced, previews it and downloads it under its own name", async () => {
    fetchArtifact.mockRejectedValueOnce(new Error("Preview unavailable"))
    let downloadedName = ""
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { downloadedName = this.download })
    show({ run: { ...run, status: "succeeded", current_step_id: "", completed_at: "2026-07-28T10:04:12Z" }, steps: [stepRun("plan", 0, "Write the plan", "agent.run", "succeeded", { outputs_json: JSON.stringify({ plan: { artifact_id: "wfa-1" }, risk: "low" }) })], attempts: [], artifacts: [{ id: "wfa-1", run_id: "wr-1", step_id: "plan", attempt_id: "wa-1", output_key: "plan", original_path: "reports/plan-xk2pb7do.md", media_type: "text/markdown", size_bytes: 266, digest: "sha256:x", created_at: "now" }] })
    expect(document.body.textContent).toContain("1 step · took 4m 12s")
    expect(within(now()).getByText("plan-xk2pb7do.md")).toBeTruthy()
    expect(within(now()).getByText("risk").nextElementSibling?.textContent).toBe("low")
    fireEvent.click(within(now()).getByText("Preview"))
    expect(await screen.findByText("Preview unavailable")).toBeTruthy()
    let resolvePreview!: (blob: Blob) => void
    fetchArtifact.mockImplementationOnce(() => new Promise<Blob>(resolve => { resolvePreview = resolve }))
    fireEvent.click(screen.getByRole("button", { name: "Retry preview" }))
    expect(screen.queryByText("Preview unavailable")).toBeNull()
    expect(screen.getByRole("status", { name: "Loading preview…" })).toBeTruthy()
    await act(async () => { resolvePreview(new Blob(["# Plan\n\nReady."])) })
    expect(await screen.findByRole("heading", { name: "Plan" })).toBeTruthy()
    fetchArtifact.mockRejectedValueOnce(new Error("Download unavailable"))
    fireEvent.click(within(now()).getByRole("button", { name: "Download" }))
    expect(await screen.findByText(/Download unavailable/)).toBeTruthy()
    expect(screen.getByRole("heading", { name: "Plan" })).toBeTruthy()
    fetchArtifact.mockResolvedValueOnce(new Blob(["# Plan"]))
    fireEvent.click(within(now()).getByRole("button", { name: "Download" }))
    await waitFor(() => expect(downloadedName).toBe("plan-xk2pb7do.md"))
    expect(screen.queryByText(/Download unavailable/)).toBeNull()
  })
})
