import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { EvalPage } from "../EvalPage"
import type { EvalDetail, EvalScorecard, EvalTrial, ScorecardCell, ScorecardCost, ScorecardFilter } from "../../lib/evalScorecard"

const median = (value: number | null, n: number, of = 3) => ({ value, n, partial: 0, of })
const cost: ScorecardCost = {
  wall_s: median(42, 3), working_s: median(30, 3), tokens: median(null, 0), cost_usd: median(null, 0), tool_calls: median(12, 3), retries: median(0, 3),
}
const cell = (over: Partial<ScorecardCell>): ScorecardCell => ({
  scorer: "issues", n: 0, passed: 0, failed: 0, pass_rate: null, mean: null, min: null, max: null, pending: 0, unknown: 0, errors: 0, skipped: 0, thin: true, ...over,
})

const card: EvalScorecard = {
  eval: "prod-errors", definition_missing: false, valid: true, workflow: "autopilot-prod-errors", digest: "sha256:e1", subject_digest: "sha256:aaaaaaaaaaaaaaaa",
  scorers: [{ name: "issues", kind: "check", type: "pass", at: "run", digest: "sha256:0123456789abcdef" }],
  rows: [
    { variant: { observed: true, agent: "tool-a", tier: "fast", model: "model-1", label: "tool-a · fast · model-1" }, assigned: ["baseline"], runs: 3, cost,
      cells: [cell({ n: 3, passed: 2, failed: 1, pass_rate: 2 / 3, unknown: 1, errors: 1, thin: false })] },
    { variant: { observed: true, label: "tool-b · deep · model-2" }, runs: 2, cost,
      cells: [cell({ n: 2, passed: 2, pass_rate: 1 })] },
  ],
  totals: { variant: { observed: false, label: "All variants" }, runs: 5, cost, cells: [cell({ n: 5, passed: 4, failed: 1, pass_rate: 0.8, thin: false })] },
  versions: [
    { subject_digest: "sha256:aaaaaaaaaaaaaaaa", first_at: "2026-12-01 10:00:00", last_at: "2026-12-06 10:00:00", runs: 5, cells: [cell({ n: 5, passed: 4, failed: 1, pass_rate: 0.8, thin: false })] },
    { subject_digest: "sha256:bbbbbbbbbbbbbbbb", first_at: "2026-11-01 10:00:00", last_at: "2026-11-20 10:00:00", runs: 2, cells: [cell({ n: 2, failed: 2, pass_rate: 0 })] },
  ],
  not_counted: [{ run_id: "wr-mixed", observed: "tool-a · fast · model-1", reason: "mixed: an unlisted step started a fresh agent" }],
  options: { variants: [], agent_tools: ["tool-a", "tool-b"], tool_versions: ["2.1.0"], modes: ["live", "shadow"] },
  truncated: false,
}
const detail: EvalDetail = {
  name: "prod-errors", path: "/home/me/.config/legato/evals/prod-errors.eval.yaml", valid: true, kind: "live", mode: "shadow",
  subject: { workflow: "autopilot-prod-errors" }, scorers: 1, errors: [], warnings: [], diagnostics: [],
}
const trials: EvalTrial[] = [
  { id: "t2", eval: "prod-errors", eval_digest: "d", mode: "shadow", variant: "deep-b", status: "skipped", reason: "sandbox_off", created_ms: Date.now(), updated_ms: Date.now() },
  { id: "t1", eval: "prod-errors", eval_digest: "d", mode: "shadow", variant: "deep-b", status: "applied", run_id: "wr-shadow", run_status: "succeeded", created_ms: Date.now(), updated_ms: Date.now() },
  { id: "t0", eval: "prod-errors", eval_digest: "d", mode: "pure", variant: "thrifty", status: "pending", reason: "queued", created_ms: Date.now(), updated_ms: Date.now() },
]

const { state, api } = vi.hoisted(() => ({
  state: { card: null as EvalScorecard | null, detail: null as EvalDetail | null, detailError: null as string | null, filters: [] as unknown[] },
  api: { preview: vi.fn(), rescore: vi.fn(), run: vi.fn(), cancel: vi.fn(), refreshTrials: vi.fn() },
}))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useEvalPage", () => ({
  useEval: () => ({ data: state.detail, loading: false, error: state.detailError }),
  useEvalScorecard: (_name: string, filter: ScorecardFilter) => {
    state.filters.push(filter)
    return { data: state.card, loading: false, refreshing: false, updatedAt: Date.now(), error: null, refresh: vi.fn() }
  },
  useEvalTrials: () => ({ data: trials, loading: false, error: null, refresh: api.refreshTrials }),
}))
vi.mock("../../lib/evalScorecard", async importOriginal => ({
  ...(await importOriginal<typeof import("../../lib/evalScorecard")>()),
  previewEvalRescore: api.preview,
  runEvalRescore: api.rescore,
  runEval: api.run,
  cancelEvalTrials: api.cancel,
}))

function open() {
  render(<MemoryRouter initialEntries={["/workflows/evals/prod-errors"]}><Routes><Route path="/workflows/evals/:evalName" element={<EvalPage />} /></Routes></MemoryRouter>)
}

afterEach(() => {
  cleanup()
  state.card = card
  state.detail = detail
  state.detailError = null
  state.filters = []
  api.preview.mockReset()
  api.rescore.mockReset()
  api.run.mockReset()
  api.cancel.mockReset()
  api.refreshTrials.mockReset()
})
state.card = card
state.detail = detail

describe("the eval page", () => {
  it("shows the scorecard by observed variant, with unknown and error apart and thin cells dimmed", () => {
    open()
    expect(screen.getByRole("heading", { level: 1, name: "Workflows" })).toBeTruthy()
    expect(screen.getByRole("heading", { level: 2, name: "prod-errors" })).toBeTruthy()
    expect(screen.getByRole("link", { name: "autopilot-prod-errors" }).getAttribute("href")).toBe("/workflows/autopilot-prod-errors")

    const table = screen.getByRole("table", { name: "Scorecard" })
    // The scorer's column names its current digest.
    expect(within(table).getByRole("columnheader", { name: /issues/ }).textContent).toContain("0123456789ab")
    const fast = within(table).getByRole("row", { name: /tool-a · fast · model-1/ })
    const issues = within(fast).getByTestId("cell-issues")
    expect(issues.textContent).toContain("67%")
    expect(issues.textContent).toContain("2 of 3")
    expect(issues.textContent).toContain("1 unknown")
    expect(issues.textContent).toContain("1 error")
    expect(issues.getAttribute("data-thin")).toBeNull()
    expect(fast.textContent).toContain("assigned baseline")

    const thin = within(within(table).getByRole("row", { name: /tool-b · deep · model-2/ })).getByTestId("cell-issues")
    expect(thin.getAttribute("data-thin")).toBe("true")
    expect(thin.textContent).toContain("fewer than 3 scores")
  })

  it("says a row's ? tier was not recorded, and names a profile only where the variant named one", () => {
    state.card = { ...card, rows: [...card.rows,
      { variant: { observed: true, agent: "tool-a", tier: "?", model: "model-1", label: "tool-a · ? · model-1" }, runs: 1, cost, cells: [cell({ n: 1, passed: 1, pass_rate: 1 })] },
      { variant: { observed: true, agent: "tool-a", tier: "fast", model: "model-1", profile: "Fallback", label: "tool-a · fast · model-1 · profile Fallback" }, assigned: ["fallback"], runs: 1, cost,
        cells: [cell({ n: 1, passed: 1, pass_rate: 1 })] },
    ] }
    open()
    const table = screen.getByRole("table", { name: "Scorecard" })
    expect(within(table).getByRole("row", { name: /tool-a · \? · model-1/ }).textContent).toContain("tier not recorded")
    expect(within(table).getByRole("row", { name: /tool-a · fast · model-1 · profile Fallback/ }).textContent).toContain("assigned fallback")
    expect(within(table).getByRole("row", { name: /^tool-a · fast · model-1$/ }).textContent).not.toContain("tier not recorded")
  })

  it("puts the cost medians beside the scorecard, an unknown one never as 0", () => {
    open()
    const fast = within(screen.getByRole("table", { name: "Cost medians" })).getByRole("row", { name: /tool-a · fast · model-1/ })
    expect(fast.textContent).toContain("42s")
    expect(within(fast).getByTestId("cost-tokens").textContent).toBe("Not captured")
    expect(within(fast).getByTestId("cost-tokens").textContent).not.toContain("0")
  })

  it("lists the runs shown and not counted, and a table by subject version", () => {
    open()
    expect(screen.getByRole("region", { name: "Not counted" }).textContent).toContain("mixed: an unlisted step started a fresh agent")
    const versions = screen.getByRole("table", { name: "By subject version" })
    expect(within(versions).getAllByRole("row")).toHaveLength(3)
    expect(within(versions).getByRole("row", { name: /bbbbbbbbbbbb/ }).textContent).toContain("0%")
  })

  it("asks for the newest subject version over the last 30 days by default, and changes with the filters", () => {
    open()
    const first = state.filters[0] as ScorecardFilter
    expect(first.subject_digest).toBe("newest")
    expect(first.since).toMatch(/^\d{4}-\d{2}-\d{2}$/)
    fireEvent.change(screen.getByLabelText("Mode"), { target: { value: "shadow" } })
    expect((state.filters.at(-1) as ScorecardFilter).mode).toBe("shadow")
  })

  it("lists recent trials with the reason one was skipped", () => {
    open()
    const recent = screen.getByRole("region", { name: "Recent trials" })
    expect(recent.textContent).toContain("sandbox_off")
    expect(within(recent).getByRole("link", { name: /wr-shadow/ }).getAttribute("href")).toBe("/workflows/runs/wr-shadow")
  })

  it("counts a re-score before it starts", async () => {
    api.preview.mockResolvedValue({ eval: "prod-errors", scorers: ["issues"], runs: 12, scores: 12, judgements: 0, kept: 3 })
    api.rescore.mockResolvedValue({ plan: {}, scored: 10, unknown: 2, errors: 0, pending: 0, skipped: 0 })
    open()
    fireEvent.click(screen.getByRole("button", { name: "Re-score" }))
    const dialog = await screen.findByRole("dialog")
    expect(api.rescore).not.toHaveBeenCalled()
    expect(dialog.textContent).toContain("12 runs")
    expect(dialog.textContent).toContain("3 kept")
    fireEvent.click(within(dialog).getByRole("button", { name: "Re-score 12 runs" }))
    await waitFor(() => expect(api.rescore).toHaveBeenCalledTimes(1))
    expect(api.rescore.mock.calls[0][1]).toBe("prod-errors")
    expect(await screen.findByText(/10 scored/)).toBeTruthy()
  })

  it("runs a pure eval after saying how many trials it makes", async () => {
    state.detail = { ...detail, kind: "pure", mode: undefined, cases: 2, variants: ["baseline", "thrifty"], definition: { repeats: 3 } }
    api.run.mockResolvedValue({ eval: "prod-errors", due_at: "2026-12-07T20:00:00Z", cells: Array.from({ length: 12 }, (_, i) => ({ ...trials[0], id: `c${i}` })) })
    open()
    // A pure eval re-scores its own trials, on their kept files.
    expect(screen.getByRole("button", { name: "Re-score" })).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Run eval" }))
    const dialog = await screen.findByRole("dialog")
    expect(dialog.textContent).toContain("12 trials")
    expect(api.run).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole("button", { name: "Run 12 trials" }))
    await waitFor(() => expect(api.run).toHaveBeenCalledTimes(1))
    expect(api.run.mock.calls[0][1]).toBe("prod-errors")
    expect(await screen.findByText(/Made 12 trials of prod-errors/)).toBeTruthy()
    expect(api.refreshTrials).toHaveBeenCalled()
  })

  it("says why a pure eval did not run", async () => {
    state.detail = { ...detail, kind: "pure", mode: undefined, cases: 1 }
    api.run.mockRejectedValue(new Error("this eval cannot be run"))
    open()
    fireEvent.click(screen.getByRole("button", { name: "Run eval" }))
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Run 1 trial" }))
    expect(await screen.findByText(/Could not run prod-errors: this eval cannot be run/)).toBeTruthy()
  })

  it("cancels a pending trial and says what it did", async () => {
    api.cancel.mockResolvedValue({ eval: "prod-errors", skipped: [{ ...trials[2], status: "skipped", reason: "cancelled" }], cancelled: [] })
    open()
    fireEvent.click(screen.getByRole("button", { name: "Cancel trial t0" }))
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel trial" }))
    await waitFor(() => expect(api.cancel).toHaveBeenCalledTimes(1))
    expect(api.cancel.mock.calls[0].slice(1)).toEqual(["prod-errors", ["t0"]])
    expect(await screen.findByText(/Cancelled trial t0: it will not start/)).toBeTruthy()
    expect(api.refreshTrials).toHaveBeenCalled()
  })

  it("says why a trial could not be cancelled", async () => {
    api.cancel.mockRejectedValue(new Error("eval prod-errors has no trial t0"))
    open()
    fireEvent.click(screen.getByRole("button", { name: "Cancel trial t0" }))
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel trial" }))
    expect(await screen.findByText(/Could not cancel trial t0: eval prod-errors has no trial t0/)).toBeTruthy()
  })

  it("offers no Run eval on a live eval", () => {
    open()
    expect(screen.queryByRole("button", { name: "Run eval" })).toBeNull()
  })

  it("keeps a deleted eval's scorecard, marked definition missing", () => {
    state.card = { ...card, definition_missing: true }
    state.detail = null
    state.detailError = "eval not found: prod-errors"
    open()
    expect(screen.getByText("Definition missing")).toBeTruthy()
    expect(screen.getByRole("table", { name: "Scorecard" })).toBeTruthy()
    expect(screen.queryByRole("button", { name: "Re-score" })).toBeNull()
  })
  // LEG-1094: an eval of review-loop in mode shadow has a row per preset
  // variant, its rates with their counts, a thin row dimmed in words.
  it("shows a row per preset variant of the shadow reviews, even with no counted runs", () => {
    const counts = (over: Record<string, number>) => ({ confirmed_by_reviewer: 0, fixed_by_author: 0, raised_by_person: 0, unconfirmed: 0, matched: 0, missed: 0, ...over })
    state.card = { ...card, rows: [], shadow_reviews: [
      { variant: "scoped", preset: "scoped", reviews: 4, counts: counts({ confirmed_by_reviewer: 2, fixed_by_author: 1, unconfirmed: 1, matched: 3, missed: 1 }), confirmed: 0.75, recall: 0.75, thin: false, outcomes: [] },
      { variant: "strict", reviews: 1, counts: counts({}), confirmed: null, recall: null, thin: true, outcomes: [] },
    ] }
    open()
    expect(screen.queryByText("No counted runs match these filters.")).toBeNull()
    const table = screen.getByRole("table", { name: "Shadow reviews" })
    const scoped = within(table).getByRole("row", { name: /scoped/ })
    expect(scoped.textContent).toContain("preset scoped")
    expect(scoped.textContent).toContain("4 shadow reviews")
    expect(within(scoped).getByTestId("shadow-confirmed").textContent).toBe("75%3 of 4 findings")
    expect(within(scoped).getByTestId("shadow-recall").textContent).toBe("75%3 of 4 real findings")
    expect(within(scoped).getByTestId("shadow-labels").textContent).toContain("2 confirmed by the reviewer")
    const strict = within(table).getByRole("row", { name: /strict/ })
    expect(strict.getAttribute("data-thin")).toBe("true")
    expect(strict.textContent).toContain("1 shadow review, fewer than 3")
    expect(within(strict).getByTestId("shadow-confirmed").textContent).toBe("Not applicable: no shadow findings")
    expect(within(strict).getByTestId("shadow-recall").textContent).toBe("Not applicable: no real findings")
  })
})
