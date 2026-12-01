import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient, queryKeys } from "../../lib/query"
import type { WorkflowRunView } from "../../lib/workflow"
import { mockReactFlow } from "../../test/reactFlow"
import { WorkflowRunPage } from "../WorkflowRunPage"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

mockReactFlow()

const calls = vi.hoisted(() => ({ stepAction: vi.fn(), fetchRun: vi.fn(), trigger: vi.fn(), prompt: vi.fn(), retry: vi.fn(), another: vi.fn(), resume: vi.fn(), macros: vi.fn(), approvals: vi.fn(), decide: vi.fn(), attention: vi.fn(), execute: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/workflow", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/workflow")>()), fetchWorkflowRun: calls.fetchRun, triggerWorkflowStep: calls.trigger, promptWorkflowStep: calls.prompt, retryWorkflowStep: calls.retry, anotherReviewPass: calls.another, resumeWorkflowAgent: calls.resume, workflowStepAction: calls.stepAction }))
vi.mock("../../lib/macros", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/macros")>()), fetchMacroList: calls.macros }))
vi.mock("../../lib/approvals", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/approvals")>()), fetchPendingApprovals: calls.approvals, decideApproval: calls.decide }))
vi.mock("../../lib/attention", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/attention")>()), fetchAttention: calls.attention, executeAttentionAction: calls.execute }))

const def = (id: string, title: string, type: string, trigger = "automatic") => ({ id, title, type, trigger, with: {} })
const steps = [def("investigate", "Investigate", "agent.run"), def("gate", "Approve the plan", "task.note", "manual"), def("end", "End the review", "agent.stop", "agent_ended"), def("review", "Review in passes", "github.pr.review_passes"), def("move", "Move to Ready", "task.move"), def("merged", "Wait for the merge", "github.pr.wait")]
const graph = { version: 1, nodes: [
  { id: "trigger:manual", kind: "trigger", trigger: { kind: "manual", summary: "Run by hand", enabled: true } },
  ...steps.map(s => ({ id: `step:${s.id}`, kind: "step", step: { id: s.id, title: s.title, type: s.type, trigger: s.trigger, key: {}, definition: s } })),
], edges: steps.map((s, i) => i === 0 ? { id: "start", kind: "start", source: "trigger:manual", target: "step:investigate" } : { id: `order${i}`, kind: "order", source: `step:${steps[i - 1].id}`, target: `step:${s.id}` }) }

const stepRun = (step_id: string, executor_type: string, status: string, extra = {}) => ({ run_id: "wr-1", step_id, step_order: 0, title: steps.find(s => s.id === step_id)!.title, executor_type, definition_json: JSON.stringify(steps.find(s => s.id === step_id)), resolved_inputs_json: "{}", outputs_json: "{}", status, latest_attempt: 1, ...extra })
const attempt = { id: "wa-1", run_id: "wr-1", step_id: "investigate", attempt_number: 1, executor_type: "agent.run", agent_session_id: 7, task_id: "task-1", agent_kind: "claude-code", status: "waiting_agent", needs_attention: true, attention_reason: "agent idle", started_at: "2026-11-21T10:00:00Z" }

function view(stepRuns: unknown[], extra = {}) {
  // A run with a failed step failed, unless the test says otherwise.
  const status = (stepRuns as { status: string }[]).some(step => step.status === "failed") ? "failed" : "waiting"
  return { run: { id: "wr-1", workflow_name: "w", workflow_title: "The run", definition_source: "/w/w.yaml", definition_digest: "d", definition_json: "{}", inputs_json: "{}", status, current_step_id: "investigate", created_at: "2026-11-21T10:00:00Z" }, steps: stepRuns, attempts: [attempt], artifacts: [], graph, ...extra }
}
const approval = (id: string, task_id: string) => ({ id, source: "claude-code", source_key: id, task_id, title: `Run git push (${id})`, details: { kind: "permission" }, options: [{ id: "allow", label: "Allow", kind: "allow" }], blocking: true, status: "pending", revision: 1, created_at: "2026-11-21T10:01:00Z" })
const item = (id: string, task_id: string, producer = "agents") => ({ id, producer, signal_kind: "operator_action", source_key: id, source_revision: "r1", task_id, title: `Item ${id}`, reason: "Do it", category: "agents", urgency: "normal", navigation: { kind: "task", target: task_id }, actions: [{ id: "done", label: "Done", kind: "execute" }], status: "open", created_at: "2026-11-21T10:01:00Z", updated_at: "2026-11-21T10:01:00Z" })

function show(data: unknown) {
  calls.fetchRun.mockResolvedValue(data)
  const client = createQueryClient()
  client.setQueryData(queryKeys.workflowRun("", "wr-1"), data as WorkflowRunView)
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
  return client
}

beforeEach(() => {
  cleanup()
  for (const fn of Object.values(calls)) fn.mockReset()
  calls.approvals.mockResolvedValue([])
  calls.attention.mockResolvedValue([])
  for (const fn of [calls.trigger, calls.prompt, calls.retry, calls.another, calls.resume, calls.decide, calls.execute, calls.stepAction]) fn.mockResolvedValue({})
  calls.macros.mockResolvedValue({ macros: [{ name: "Rebase and repush", keys: "Rebase.\n", applies_to: "task", favorite: true }, { name: "Plan", keys: "Plan.\n" }, { name: "Review", keys: "Review.\n", applies_to: "pr" }], suggested: { task: "Plan", my_pr: "Address feedback", others_pr: "Review" }, tiers: {} })
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("min-width"), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
})
afterEach(() => { vi.unstubAllGlobals() })

const decided = (kind: string, thread: string, extra = {}) => ({ work: { decisions: [{ id: `${kind}:${thread}`, kind, verb: "Decide", target: "/workflows/runs/wr-1", reason: `Asks about ${thread}`, since: "2026-11-21T10:00:00Z", ...extra }] } })
const at = (step: string) => ({ run: { id: "wr-1", step } })
const needsYou = async () => within(await screen.findByRole("region", { name: "Needs you" }))

describe("a run's Needs you list", () => {
  it("offers Start for a step waiting for the operator", async () => {
    show(view([stepRun("gate", "task.note", "waiting_manual")], { attempts: [], ...decided("manual_step", "wr-1:gate", at("gate")) }))
    const row = await (await needsYou()).findByRole("article", { name: "Asks about wr-1:gate" })
    fireEvent.click(within(row).getByRole("button", { name: "Start" }))
    await waitFor(() => expect(calls.trigger).toHaveBeenCalledWith("", "wr-1", "gate", false))
    expect(within(row).queryByRole("button", { name: "Dismiss" })).toBeNull()
  })

  it("offers a gate's options", async () => {
    show(view([stepRun("move", "gate", "waiting")], { attempts: [], details: { move: { title: "Ship it?", options: ["Ship", "Stop"] } }, ...decided("gate", "wr-1:move", at("move")) }))
    const row = await (await needsYou()).findByRole("article", { name: "Ship it?" })
    fireEvent.click(within(row).getByRole("button", { name: "Ship" }))
    await waitFor(() => expect(calls.stepAction).toHaveBeenCalledWith("", "wr-1", "move", "choose:Ship"))
  })

  it("offers what a stall is decided by, at its step", async () => {
    show(view([stepRun("move", "task.move", "paused", { error: "another loop holds it" })], { attempts: [], ...decided("stall", "step_paused|wr-1:move|", { ...at("move"), reason: "Move to Ready is paused: another loop holds it",
      choices: [{ id: "open_run", label: "Open run" }, { id: "retry", label: "Retry" }, { id: "skip", label: "Skip" }, { id: "stop", label: "Stop" }] }) }))
    const row = await (await needsYou()).findByRole("article", { name: "Move to Ready is paused: another loop holds it" })
    expect(within(row).getAllByRole("button").map(button => button.textContent)).toEqual(["Retry", "Skip", "Stop"])
    fireEvent.click(within(row).getByRole("button", { name: "Skip" }))
    await waitFor(() => expect(calls.stepAction).toHaveBeenCalledWith("", "wr-1", "move", "skip"))
    expect(await screen.findByRole("button", { name: "Step: Move to Ready, Needs you" })).toBeTruthy()
  })

  it("takes another pass of the old inline review step by its own route", async () => {
    show(view([stepRun("review", "github.pr.review_passes", "waiting")], { attempts: [], details: { review: { phase: "stuck", pass: 2, summary: "Stuck", blocking_open: 3, reviews: [] } }, ...decided("stuck_review", "rl-1", at("review")) }))
    const row = await (await needsYou()).findByRole("article", { name: "Asks about rl-1" })
    fireEvent.click(within(row).getByRole("button", { name: "Run another pass" }))
    await waitFor(() => expect(calls.another).toHaveBeenCalledWith("", "wr-1", "review"))
  })

  // What the page worked out itself before LEG-746: none of it says needs you
  // without a decision, and each keeps its control in the Now panel.
  it.each([
    ["an idle agent", [stepRun("investigate", "agent.run", "running")], [attempt], {}, "Prompt to continue"],
    ["a paused step", [stepRun("move", "task.move", "paused", { error: "no" })], [], {}, "Skip"],
    ["a failed step", [stepRun("move", "task.move", "failed", { error: "no" })], [], {}, "Retry step"],
    ["a manual step", [stepRun("gate", "task.note", "waiting_manual")], [], {}, "Run step"],
    ["a loop that waits for its author", [stepRun("review", "github.pr.review_passes", "waiting")], [], { review: { phase: "waiting_for_author", pass: 2, summary: "Waiting", blocking_open: 3, needs_you: true, reviews: [] } }, "Run another pass"],
  ])("does not list %s the engine has no decision of", async (_, steps, attempts, details, control) => {
    show(view(steps, { attempts: attempts.map(each => ({ ...each, needs_attention: undefined })), details }))
    const now = await screen.findByRole("region", { name: "Now" })
    expect(await within(now).findByRole("button", { name: control })).toBeTruthy()
    expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull()
    expect(screen.queryByRole("button", { name: /^Step: .*, Needs you$/ })).toBeNull()
  })

  it("draws an approval it decides as its card, and ignores the others", async () => {
    calls.approvals.mockResolvedValue([approval("ap-1", "task-1"), approval("ap-2", "task-1")])
    show(view([stepRun("investigate", "agent.run", "running")], decided("approval", "ap-1", { ...at("investigate"), target: "/agents?approval=ap-1" })))
    const region = await needsYou()
    const row = (await region.findByText("Run git push (ap-1)")).closest("[data-run-row]") as HTMLElement
    expect(region.queryByText("Run git push (ap-2)")).toBeNull()
    expect(await screen.findByRole("button", { name: "Step: Investigate, Needs you" })).toBeTruthy()
    fireEvent.click(within(row).getByRole("button", { name: "Allow" }))
    await waitFor(() => expect(calls.decide).toHaveBeenCalledWith("", "ap-1", { decision: "allow", option: "allow" }))
  })

  it("draws an agent's item it decides with its actions, and no other", async () => {
    calls.attention.mockResolvedValue([item("at-1", "task-1"), item("at-9", "task-1")])
    show(view([stepRun("investigate", "agent.run", "running")], decided("question", "at-1", { ...at("investigate"), target: "/agents?task=task-1" })))
    const row = await (await needsYou()).findByRole("article", { name: "Item at-1" })
    expect(screen.queryByRole("article", { name: "Item at-9" })).toBeNull()
    fireEvent.click(within(row).getByRole("button", { name: "Done" }))
    await waitFor(() => expect(calls.execute).toHaveBeenCalledWith("", "at-1", "done", "r1", { confirmed: false }))
  })

  it("draws what an agent asks at its prompt as its own row, once, where Attention lists it too", async () => {
    calls.attention.mockResolvedValue([{ ...item("att-q", "task-1", "work"), signal_kind: "work_question", source_key: "question:ex-1", title: "The card", no_dismiss: true }])
    show(view([stepRun("investigate", "agent.run", "running")], decided("question", "ex-1", { ...at("investigate"), verb: "Answer", target: "/agents?task=task-1" })))
    await waitFor(() => expect(calls.attention).toHaveBeenCalled())
    const row = await (await needsYou()).findByRole("article", { name: "Asks about ex-1" })
    expect(within(row).getByRole("link", { name: "Answer" }).getAttribute("href")).toBe("/agents?task=task-1")
    expect((await needsYou()).getAllByRole("article")).toHaveLength(1)
  })

  // The workflows producer has an item of its own for the same step, under the
  // thread of the decision (wr-1:<path>): the run's row is the one drawn.
  const ofProducer = (step: string, title: string, actions: unknown[]) => ({ ...item("wi-1", "task-1", "workflows"), source_key: `wr-1:${step}`, title, actions: [{ id: "open", label: "Open run", kind: "navigate" }, ...actions] })
  const trigger = { id: "trigger", label: "Trigger", kind: "execute", requires_confirmation: true, intent: "primary" }

  it("draws a manual step's own row where its Attention item is open too", async () => {
    calls.attention.mockResolvedValue([ofProducer("gate", "The run", [trigger])])
    show(view([stepRun("gate", "task.note", "waiting_manual")], { attempts: [], ...decided("manual_step", "wr-1:gate", at("gate")) }))
    await waitFor(() => expect(calls.attention).toHaveBeenCalled())
    const row = await (await needsYou()).findByRole("article", { name: "Asks about wr-1:gate" })
    expect(within(row).getAllByRole("button").map(button => button.textContent)).toEqual(["Start"])
  })

  it("draws a worktree removal's own control where its Attention item is open too", async () => {
    calls.attention.mockResolvedValue([ofProducer("move", "The run", [trigger])])
    show(view([stepRun("move", "worktree.remove", "waiting_manual", { resolved_inputs_json: JSON.stringify({ expected_path: "/w/legato-12" }) })], { attempts: [], ...decided("manual_step", "wr-1:move", at("move")) }))
    await waitFor(() => expect(calls.attention).toHaveBeenCalled())
    const region = await needsYou()
    await region.findByRole("button", { name: "Remove worktree" })
    expect(region.queryByRole("button", { name: "Trigger" })).toBeNull()
  })

  it("draws a gate's question where its Attention item is open too", async () => {
    calls.attention.mockResolvedValue([ofProducer("move", "Move", [{ id: "choose:Ship", label: "Ship", kind: "execute" }])])
    show(view([stepRun("move", "gate", "waiting")], { attempts: [], details: { move: { title: "Ship it?", body: "Two layers wait", options: ["Ship", "Stop"] } }, ...decided("gate", "wr-1:move", at("move")) }))
    await waitFor(() => expect(calls.attention).toHaveBeenCalled())
    const row = await (await needsYou()).findByRole("article", { name: "Ship it?" })
    expect(within(row).getByText("Two layers wait")).toBeTruthy()
    fireEvent.click(within(row).getByRole("button", { name: "Ship" }))
    await waitFor(() => expect(calls.stepAction).toHaveBeenCalledWith("", "wr-1", "move", "choose:Ship"))
  })

  it("says a decision is last known, and offers none of its controls", async () => {
    show(view([stepRun("move", "task.move", "paused", { error: "no" })], { attempts: [], ...decided("stall", "x", { ...at("move"), last_known: true, choices: [{ id: "retry", label: "Retry" }] }) }))
    const row = await (await needsYou()).findByRole("article", { name: "Asks about x" })
    expect(within(row).getByText("Last known")).toBeTruthy()
    expect(within(row).queryByRole("button")).toBeNull()
  })

  it("has a last known decision of elsewhere checked, not taken", async () => {
    show(view([stepRun("merged", "github.pr.wait", "waiting")], { attempts: [], ...decided("merge", "acme/widget#12", { ...at("merged"), verb: "Merge #12", target: "https://github.com/acme/widget/pull/12", last_known: true }) }))
    const row = await (await needsYou()).findByRole("article", { name: "Asks about acme/widget#12" })
    expect(within(row).getByRole("link", { name: /Check #12/ }).getAttribute("href")).toBe("https://github.com/acme/widget/pull/12")
    expect(within(row).queryByText(/Merge #12/)).toBeNull()
  })

  it.each([
    ["merge", "acme/widget#12", "Merge #12", "https://github.com/acme/widget/pull/12"],
    ["brief", "rb-1", "Open brief", "/review/brief/rl-1"],
    ["plan", "pl-1@2", "Open plan", "/plans/pl-1"],
    ["question", "ex-1", "Answer", "/agents?task=card"],
  ])("opens a %s where the engine says", async (kind, thread, verb, target) => {
    show(view([stepRun("merged", "github.pr.wait", "waiting")], { attempts: [], ...decided(kind, thread, { verb, target, ...at("merged") }) }))
    const row = await (await needsYou()).findByRole("article", { name: `Asks about ${thread}` })
    expect(within(row).getByRole("link", { name: new RegExp(verb) }).getAttribute("href")).toBe(target)
  })

  it("hides the run's secret values in a row", async () => {
    show(view([stepRun("move", "task.move", "paused")], { attempts: [], run: { ...view([]).run, definition_json: JSON.stringify({ inputs: { token: { type: "string", secret: true } } }), inputs_json: JSON.stringify({ token: "hunter2" }) },
      ...decided("stall", "x", { ...at("move"), reason: "token hunter2 was refused" }) }))
    const region = await needsYou()
    await region.findByRole("article", { name: "token •••••• was refused" })
    expect(screen.getByRole("region", { name: "Needs you" }).textContent).not.toContain("hunter2")
  })

  it("asks before removing a worktree from a manual cleanup step, with its path and force", async () => {
    show(view([stepRun("move", "worktree.remove", "waiting_manual", { resolved_inputs_json: JSON.stringify({ expected_path: "/w/legato-12" }) })], { attempts: [], ...decided("manual_step", "wr-1:move", at("move")) }))
    fireEvent.click((await needsYou()).getByRole("button", { name: "Remove worktree" }))
    expect(calls.trigger).not.toHaveBeenCalled()
    const dialog = screen.getByRole("heading", { name: "Remove worktree?" }).closest("[role=dialog]") as HTMLElement ?? document.body
    expect(dialog.textContent).toContain("/w/legato-12")
    fireEvent.click(within(dialog).getByRole("checkbox"))
    fireEvent.click(within(dialog).getAllByRole("button", { name: "Remove worktree" }).at(-1)!)
    await waitFor(() => expect(calls.trigger).toHaveBeenCalledWith("", "wr-1", "move", true))
  })

  it("selects a row's node when the row is clicked", async () => {
    show(view([stepRun("move", "task.move", "paused", { error: "boom" })], { attempts: [], ...decided("stall", "x", at("move")) }))
    fireEvent.click(await (await needsYou()).findByText("Asks about x"))
    expect(await screen.findByRole("complementary", { name: "Move to Ready" })).toBeTruthy()
    expect((await screen.findByRole("button", { name: "Step: Move to Ready, Needs you" })).className).toContain("selected")
  })

  it("is not shown for a server that sends no work", async () => {
    show(view([stepRun("move", "task.move", "running")], { attempts: [] }))
    await screen.findByRole("button", { name: "Step: Move to Ready, Running" })
    expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull()
  })

  // LEG-614: a run waiting for its card's pull request to merge.
  const mergeAttempt = { id: "wa-9", run_id: "wr-1", step_id: "merged", attempt_number: 1, executor_type: "github.pr.wait", task_id: "wf-task", status: "waiting", attention_reason: "Conflicts · CI failing: go", started_at: "2026-11-21T10:00:00Z" }
  const mergeDetails = (agent = "") => ({ merged: { repo: "acme/widget", pr_number: 12, url: "https://github.com/acme/widget/pull/12", head_branch: "legato/leg-7", base_branch: "main", status: pull(["conflicts", "failing"]), task_id: "card0001", task_title: "Fix the login", agent, notify: true } })
  const mergeView = (agent = "") => view([stepRun("merged", "github.pr.wait", "waiting")], { attempts: [mergeAttempt], details: mergeDetails(agent), resume_task_id: "card0001", resume_agent_state: agent || undefined, can_resume_agent: agent !== "waiting" })

  it("says where the merge stands and offers Resume agent on the run page", async () => {
    const data = mergeView()
    data.run.status = "running"
    data.run.current_step_id = "merged"
    show(data)
    const now = await screen.findByRole("region", { name: "Now" })
    await within(now).findByText(/Waiting for PR #12 to merge/)
    expect(now.textContent).toContain("Conflicts")
    expect(now.textContent).toContain("CI failing")
    fireEvent.click(within(now).getByRole("button", { name: "Resume agent…" }))
    fireEvent.click(await screen.findByRole("menuitem", { name: /Rebase and repush/ }))
    await waitFor(() => expect(calls.resume).toHaveBeenCalledWith("", "wr-1", "Rebase and repush"))
  })

  it("offers Open agent, and a macro for it, while the card's agent runs", async () => {
    const data = mergeView("running")
    data.run.status = "running"
    data.run.current_step_id = "merged"
    show(data)
    const now = await screen.findByRole("region", { name: "Now" })
    expect((await within(now).findByRole("link", { name: "Open agent" })).getAttribute("href")).toBe("/agents?task=card0001&workflow=wr-1")
    expect(within(now).getByRole("button", { name: "Send a macro…" })).toBeTruthy()
  })

  it("offers only Open agent while the card's agent waits on the operator", async () => {
    const data = mergeView("waiting")
    data.run.status = "running"
    data.run.current_step_id = "merged"
    show(data)
    const now = await screen.findByRole("region", { name: "Now" })
    await within(now).findByRole("link", { name: "Open agent" })
    expect(within(now).queryByRole("button", { name: /Resume agent|Send a macro/ })).toBeNull()
  })
})
