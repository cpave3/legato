import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { PlanPage } from "../PlanPage"
import type { PlanComment, PlanQuestion, PlanResponse } from "../../lib/plan"

// The plan page's feedback panel, verdicts, states and revision choice:
// what the other plan page tests leave out.
const { refresh, addPlanComment, updatePlanComment, respondToPlanQuestion, planAction, revisionsAsked } = vi.hoisted(() => ({
  refresh: vi.fn(async () => undefined),
  addPlanComment: vi.fn(),
  updatePlanComment: vi.fn(),
  respondToPlanQuestion: vi.fn(),
  planAction: vi.fn(),
  revisionsAsked: [] as (number | undefined)[],
}))

const markdown = "# Feedback\n\nFirst paragraph.\n\nSecond paragraph.\n"
const secondStart = markdown.indexOf("Second paragraph.")
const plan = {
  plan: { id: "pl-1", task_id: "T-1", name: "", title: "Feedback", summary: "", status: "proposed", latest_revision: 1, created_at: "", updated_at: "", kind: "plan" },
  revision: { id: "rev-1", plan_id: "pl-1", revision: 1, markdown, manifest_json: "{}", created_at: "" },
  questions: [] as PlanQuestion[], responses: [] as PlanResponse[], comments: [] as PlanComment[], messages: [],
}
const state = { data: plan as typeof plan | null, loading: false, error: null as string | null }

vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: vi.fn() } }))
vi.mock("@wiremark/core", () => ({ render: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: () => ({ live: null, ended: null, related: [], loading: false }) }))
vi.mock("../../hooks/usePlan", () => ({
  usePlan: (_id: string, revision?: number) => { revisionsAsked.push(revision); return { ...state, refresh } },
  usePlanRevisions: () => ({ data: [], loading: false, error: null, refresh }),
}))
vi.mock("../../lib/plan", async importOriginal => ({ ...await importOriginal<object>(), addPlanComment, updatePlanComment, respondToPlanQuestion, planAction }))

const question = (over: Partial<PlanQuestion>): PlanQuestion => ({ id: "q-1", key: "region", kind: "single_choice", prompt: "Which region?", rationale: "", required: true, recommended_json: "[]",
  options_json: JSON.stringify([{ id: "eu", label: "Europe" }, { id: "us", label: "United States", description: "Cheaper" }]), ...over })

afterEach(cleanup)
beforeEach(() => {
  state.data = plan
  state.loading = false
  state.error = null
  plan.plan.status = "proposed"
  plan.plan.latest_revision = 1
  plan.revision.revision = 1
  plan.revision.id = "rev-1"
  plan.questions = []
  plan.responses = []
  plan.comments = []
  revisionsAsked.length = 0
  for (const mock of [addPlanComment, updatePlanComment, respondToPlanQuestion, planAction]) mock.mockReset()
  refresh.mockClear()
})

function renderPage(entry = "/plans/pl-1") {
  return render(<MemoryRouter initialEntries={[entry]}><Routes><Route path="/plans/:planId" element={<PlanPage/>}/><Route path="/plans" element={<div>queue</div>}/></Routes></MemoryRouter>)
}

describe("PlanPage states", () => {
  it("says it is loading before the plan arrives", () => {
    state.data = null
    state.loading = true
    renderPage()
    expect(screen.getByText("Loading the plan…")).toBeInTheDocument()
  })

  it("shows why the plan could not be read", () => {
    state.data = null
    state.error = "plan not found"
    renderPage()
    expect(screen.getByRole("alert")).toHaveTextContent("Could not load the plan: plan not found")
  })
})

describe("PlanPage choices", () => {
  it("holds Approve until a required choice is answered, and sends the one chosen", async () => {
    plan.questions = [question({})]
    respondToPlanQuestion.mockResolvedValue(undefined)
    renderPage()
    const approve = screen.getByRole("button", { name: "Approve" })
    expect(approve).toBeDisabled()
    expect(approve).toHaveAttribute("title", "Answer required choices first")
    expect(screen.getByText("Cheaper")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("radio", { name: /United States/ }))
    await waitFor(() => expect(respondToPlanQuestion).toHaveBeenCalledWith("", "pl-1", "region", { values: ["us"] }))
    expect(refresh).toHaveBeenCalled()
  })

  it("approves once every required choice has a response", () => {
    plan.questions = [question({})]
    plan.responses = [{ id: "r-1", question_id: "q-1", values_json: "[\"eu\"]", text: "" }]
    renderPage()
    expect(screen.getByRole("radio", { name: "Europe" })).toBeChecked()
    expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled()
    expect(screen.getByRole("button", { name: "Approve" })).toHaveAttribute("title", "Approve plan")
  })

  it("adds and removes the options of a multiple choice", async () => {
    plan.questions = [question({ kind: "multiple_choice", required: false })]
    plan.responses = [{ id: "r-1", question_id: "q-1", values_json: "[\"eu\"]", text: "" }]
    respondToPlanQuestion.mockResolvedValue(undefined)
    renderPage()
    fireEvent.click(screen.getByRole("checkbox", { name: /United States/ }))
    await waitFor(() => expect(respondToPlanQuestion).toHaveBeenLastCalledWith("", "pl-1", "region", { values: ["eu", "us"] }))
    fireEvent.click(screen.getByRole("checkbox", { name: "Europe" }))
    await waitFor(() => expect(respondToPlanQuestion).toHaveBeenLastCalledWith("", "pl-1", "region", { values: [] }))
  })

  it("saves a written answer with its button or Ctrl+Enter", async () => {
    plan.questions = [question({ kind: "free_text", options_json: "[]", prompt: "Anything else?" })]
    plan.responses = [{ id: "r-1", question_id: "q-1", values_json: "", text: "Earlier" }]
    respondToPlanQuestion.mockResolvedValue(undefined)
    renderPage()
    const answer = screen.getByLabelText(/Anything else\?/)
    expect(answer).toHaveValue("Earlier")
    fireEvent.change(answer, { target: { value: "Use the cache" } })
    fireEvent.keyDown(answer, { key: "Enter", ctrlKey: true })
    await waitFor(() => expect(respondToPlanQuestion).toHaveBeenCalledWith("", "pl-1", "region", { text: "Use the cache" }))
    fireEvent.click(screen.getByRole("button", { name: "Save answer" }))
    await waitFor(() => expect(respondToPlanQuestion).toHaveBeenCalledTimes(2))
  })
})

describe("PlanPage verdicts", () => {
  it.each([["Reject", "reject"], ["Request changes", "request-changes"]])("%s returns to the queue", async (label, action) => {
    planAction.mockResolvedValue(undefined)
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: label }))
    await waitFor(() => expect(screen.getByText("queue")).toBeInTheDocument())
    expect(planAction).toHaveBeenCalledWith("", "pl-1", action, undefined)
  })

  it("reopens a rejected plan and stays on it", async () => {
    plan.plan.status = "rejected"
    planAction.mockResolvedValue(undefined)
    renderPage()
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull()
    expect(screen.queryByLabelText("Clean up plan files after implementation")).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Reopen" }))
    await waitFor(() => expect(planAction).toHaveBeenCalledWith("", "pl-1", "reopen", undefined))
    await waitFor(() => expect(refresh).toHaveBeenCalled())
    expect(screen.queryByText("queue")).toBeNull()
  })

  it("shows a refused verdict and stays on the plan", async () => {
    planAction.mockRejectedValue(new Error("plan is not proposed"))
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "Reject" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("plan is not proposed")
    expect(screen.queryByText("queue")).toBeNull()
    expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled()
  })

  it("offers no verdicts on an earlier revision", () => {
    plan.plan.latest_revision = 2
    renderPage("/plans/pl-1?revision=1")
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull()
  })
})

describe("PlanPage comments", () => {
  it("names the selected block, clears it, and adds a general comment", async () => {
    addPlanComment.mockResolvedValue({ id: "c-1", revision_id: "rev-1", body: "Overall fine", selected_text: "", prefix: "", suffix: "", created_at: "" })
    renderPage()
    expect(screen.getByText("General comment", { selector: "label" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Comment on paragraph beginning Second paragraph." }))
    expect(screen.getByText("Comment on selected block", { selector: "label" })).toBeInTheDocument()
    expect(screen.getByLabelText("Comment on selected block")).toHaveAttribute("placeholder", "Comment on this block…")
    fireEvent.click(screen.getByRole("button", { name: "Clear selected block" }))
    expect(screen.getByText("General comment", { selector: "label" })).toBeInTheDocument()
    const box = screen.getByLabelText("General comment")
    expect(box).toHaveAttribute("placeholder", "Leave general feedback…")
    fireEvent.change(box, { target: { value: "  Overall fine  " } })
    fireEvent.click(screen.getByRole("button", { name: "Add draft comment" }))
    await waitFor(() => expect(addPlanComment).toHaveBeenCalledWith("", "pl-1", { body: "Overall fine" }))
    await waitFor(() => expect(box).toHaveValue(""))
    expect(within(screen.getByRole("region", { name: "General feedback" })).getByText("Overall fine")).toBeInTheDocument()
  })

  it("keeps the draft and the selection when a comment is refused", async () => {
    addPlanComment.mockRejectedValue(new Error("plan is closed"))
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "Comment on paragraph beginning Second paragraph." }))
    const box = screen.getByLabelText("Comment on selected block")
    fireEvent.change(box, { target: { value: "Why?" } })
    fireEvent.keyDown(box, { key: "Enter", metaKey: true })
    expect(await screen.findByRole("alert")).toHaveTextContent("plan is closed")
    expect(addPlanComment).toHaveBeenCalledWith("", "pl-1", { body: "Why?", selection_start: secondStart, selection_end: secondStart + "Second paragraph.".length, selected_text: "Second paragraph." })
    expect(box).toHaveValue("Why?")
    expect(screen.getByText("Comment on selected block", { selector: "label" })).toBeInTheDocument()
  })

  it("shows why an edit was refused, and Cancel puts the text back", async () => {
    plan.comments = [{ id: "c-1", revision_id: "rev-1", body: "Original", selected_text: "", prefix: "", suffix: "", created_at: "" }]
    updatePlanComment.mockRejectedValue(new Error("comment was submitted"))
    renderPage()
    fireEvent.click(screen.getByRole("button", { name: "Edit comment" }))
    const edit = screen.getByRole("textbox", { name: "Edit comment" })
    fireEvent.change(edit, { target: { value: "Changed" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("comment was submitted")
    expect(updatePlanComment).toHaveBeenCalledWith("", "pl-1", "c-1", "Changed")
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.getByText("Original")).toBeInTheDocument()
    expect(screen.getByText("Draft")).toBeInTheDocument()
  })

  it("folds the operator's comments on other revisions under prior feedback", () => {
    plan.plan.latest_revision = 2
    plan.revision.revision = 2
    plan.revision.id = "rev-2"
    plan.comments = [
      { id: "old", revision_id: "rev-1", body: "Name the table", selected_text: "Store the rows.", prefix: "", suffix: "", created_at: "", submitted_at: "x" },
      { id: "old-general", revision_id: "rev-1", body: "Overall, fine", selected_text: "", prefix: "", suffix: "", created_at: "" },
    ]
    renderPage()
    const prior = screen.getByText("Prior revision feedback (1)").closest("details") as HTMLElement
    expect(prior).toHaveTextContent("Store the rows.")
    expect(prior).toHaveTextContent("Name the table")
    expect(screen.queryByText("Overall, fine")).toBeNull()
  })
})

describe("PlanPage revisions", () => {
  it("shows one revision as text, with no choice to make", () => {
    renderPage()
    expect(screen.queryByLabelText("Revision")).toBeNull()
    expect(screen.getByText("Revision 1")).toBeInTheDocument()
    expect(screen.getByText("Proposed")).toBeInTheDocument()
  })

  it("reads the revision chosen and goes back to the latest", async () => {
    plan.plan.latest_revision = 3
    plan.revision.revision = 3
    plan.plan.status = "changes_requested"
    renderPage()
    expect(screen.getByText("Changes requested")).toBeInTheDocument()
    const select = screen.getByLabelText("Revision")
    expect(within(select).getAllByRole("option").map(option => option.textContent)).toEqual(["3 (latest)", "2", "1"])
    expect(within(screen.getByLabelText("Compare with revision")).getAllByRole("option").map(option => option.textContent)).toEqual(["None", "2", "1"])
    fireEvent.change(select, { target: { value: "2" } })
    await waitFor(() => expect(revisionsAsked.at(-1)).toBe(2))
    fireEvent.change(select, { target: { value: "3" } })
    await waitFor(() => expect(revisionsAsked.at(-1)).toBeUndefined())
  })

  it("leads from an earlier revision back to the latest", async () => {
    plan.plan.latest_revision = 2
    renderPage("/plans/pl-1?revision=1")
    expect(revisionsAsked.at(-1)).toBe(1)
    fireEvent.click(screen.getByRole("button", { name: "Read the latest" }))
    await waitFor(() => expect(revisionsAsked.at(-1)).toBeUndefined())
  })
})
