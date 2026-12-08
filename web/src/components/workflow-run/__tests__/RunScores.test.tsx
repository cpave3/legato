import { QueryClientProvider, type QueryClient } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../../lib/query"
import { invalidationsFor } from "../../../lib/querySync"
import type { EvalScore, RunScores } from "../../../lib/evalScores"
import { RunScoresCard } from "../RunScores"

// LEG-915: the run page's Scores card, each score with its reason, coverage
// and evidence, and the operator's human score as a segmented control of
// the scorer's labels.

const { fetchRunScores, setHumanScore } = vi.hoisted(() => ({ fetchRunScores: vi.fn(), setHumanScore: vi.fn() }))
vi.mock("../../../lib/evalScores", async original => ({ ...(await original<object>()), fetchRunScores, setHumanScore }))
vi.mock("../../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

afterEach(() => { cleanup(); fetchRunScores.mockReset(); setHumanScore.mockReset() })

const NOW = Date.parse("2026-12-07T12:00:00Z")

const score = (extra: Partial<EvalScore>): EvalScore => ({
  id: 1, run_id: "wr-1", scorer: "issues", scorer_digest: "d", kind: "check", eval: "health", eval_digest: "e", subject_digest: "s",
  status: "scored", type: "pass", value: 1, pass: true, reason: "", by: "auto", tries: 1, created_ms: 0, updated_ms: 0,
  evidence: {}, coverage: {}, observed_variant: {}, ...extra,
})

const operator = (extra: Partial<EvalScore> = {}) => score({ id: 9, scorer: "operator", kind: "human", type: "label", status: "pending", value: null, pass: null,
  reason: "awaiting_human", choices: ["good", "mixed", "bad"], ...extra })

const scores = (...list: EvalScore[]): RunScores => ({ run_id: "wr-1", scores: list })

function show(): QueryClient {
  const client = createQueryClient()
  render(<QueryClientProvider client={client}><RunScoresCard runId="wr-1" now={NOW} /></QueryClientProvider>)
  return client
}

// told applies eval_scores_changed as the WebSocket would bring it.
function told(client: QueryClient) {
  for (const { queryKey, exact } of invalidationsFor({ type: "eval_scores_changed", run_ids: ["wr-1"], evals: ["health"] }, "")) void client.invalidateQueries({ queryKey, exact })
}

const row = (name: string) => screen.getByRole("listitem", { name })

describe("the Scores card", () => {
  it("shows each score with its reason, coverage and evidence, and an unknown never as a fail", async () => {
    fetchRunScores.mockResolvedValue(scores(
      score({ scorer: "issues", step_path: "check", attempt: 2, type: "amount", unit: "count", value: 2, pass: true, reason: "2 issues found",
        evidence: { run: "wr-1", attempt: "a-2", execution: "ex-7" }, coverage: { "trace.tool_calls": { state: "partial", reason: "ring_overflow" } } }),
      score({ id: 2, scorer: "staged", status: "unknown", value: null, pass: null, reason: "trace.tool_calls: not captured",
        coverage: { "trace.tool_calls": { state: "not_captured", reason: "no_capability" } } }),
      score({ id: 3, scorer: "quick", status: "pending", value: null, pass: null, reason: "awaiting_token_capture" }),
    ))
    show()
    const issues = await screen.findByRole("listitem", { name: "issues" })
    expect(issues.textContent).toContain("Pass")
    expect(issues.textContent).toContain("2 count")
    expect(issues.textContent).toContain("Step check")
    expect(issues.textContent).toContain("2 issues found")
    expect(issues.textContent).toContain("trace.tool_calls")
    expect(issues.textContent).toContain("Partial")
    expect(issues.textContent).toContain("ex-7")
    const staged = row("staged")
    expect(staged.textContent).toContain("Unknown")
    expect(staged.textContent).not.toContain("Fail")
    expect(staged.textContent).toContain("Not captured")
    expect(row("quick").textContent).toContain("Waiting for the token count")
    expect(screen.getByRole("heading", { name: /health/ })).toBeTruthy()
  })

  it("lets the operator set and change a human score, and shows it when the scores event arrives", async () => {
    fetchRunScores.mockResolvedValueOnce(scores(operator()))
    const client = show()
    const control = await screen.findByRole("group", { name: "Your score for operator" })
    expect(within(control).getAllByRole("button").map(b => [b.textContent, b.getAttribute("aria-pressed")])).toEqual([["good", "false"], ["mixed", "false"], ["bad", "false"]])
    expect(row("operator").textContent).toContain("Waiting for your score")

    setHumanScore.mockResolvedValue(operator({ status: "scored", label: "good", choice: "good" }))
    fireEvent.click(within(control).getByRole("button", { name: "good" }))
    await waitFor(() => expect(setHumanScore).toHaveBeenCalledWith("", "wr-1", { eval: "health", scorer: "operator", label: "good" }))

    // Another process wrote the scores: the card reads them again.
    fetchRunScores.mockResolvedValueOnce(scores(operator({ id: 10, status: "scored", label: "bad", choice: "bad", pass: false, reason: "set by the operator",
      history: [{ choice: "good", label: "good", pass: true, scored_ms: NOW - 2 * 3_600_000, superseded_at_ms: NOW - 60_000 }] })))
    told(client)
    await waitFor(() => expect(within(screen.getByRole("group", { name: "Your score for operator" })).getByRole("button", { name: "bad" }).getAttribute("aria-pressed")).toBe("true"))
    expect(row("operator").textContent).toContain("Fail")
    expect(row("operator").textContent).toMatch(/Earlier.*good/)
  })

  it("says why a human score could not be set", async () => {
    fetchRunScores.mockResolvedValue(scores(operator()))
    setHumanScore.mockRejectedValue(new Error("only the operator sets a human score"))
    show()
    fireEvent.click(within(await screen.findByRole("group", { name: "Your score for operator" })).getByRole("button", { name: "bad" }))
    expect((await screen.findByRole("alert")).textContent).toBe("Could not set the score: only the operator sets a human score.")
  })

  it("shows a label the scorer no longer declares as stale, and a step's human score by its pass", async () => {
    fetchRunScores.mockResolvedValue(scores(
      operator({ status: "scored", label: "bad", choice: "bad", stale: true, choices: ["good", "mixed"], pass: false }),
      operator({ id: 11, scorer: "reviewer", type: "pass", step_path: "each/0/record", attempt: 1, choices: ["pass", "fail"] }),
    ))
    show()
    const stale = await screen.findByRole("listitem", { name: "operator" })
    expect(stale.textContent).toContain("Stale")
    expect(stale.textContent).toContain("bad")
    const control = within(stale).getByRole("group", { name: "Your score for operator" })
    expect(within(control).getAllByRole("button").map(b => b.textContent)).toEqual(["good", "mixed"])

    setHumanScore.mockResolvedValue(operator({ scorer: "reviewer" }))
    fireEvent.click(within(row("reviewer")).getByRole("button", { name: "fail" }))
    await waitFor(() => expect(setHumanScore).toHaveBeenCalledWith("", "wr-1", { eval: "health", scorer: "reviewer", step_path: "each/0/record", label: "fail" }))
  })

  it("shows nothing for a run no eval scores", async () => {
    fetchRunScores.mockResolvedValue(scores())
    const { container } = render(<QueryClientProvider client={createQueryClient()}><RunScoresCard runId="wr-1" now={NOW} /></QueryClientProvider>)
    await waitFor(() => expect(fetchRunScores).toHaveBeenCalled())
    expect(container.textContent).toBe("")
  })
})
