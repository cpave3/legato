import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter, useLocation } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { apiFetch } from "../../lib/api"
import { UsagePage } from "../UsagePage"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "https://remote.example" }) }))
vi.mock("../../lib/api", () => ({ apiFetch: vi.fn() }))

const mockedApiFetch = vi.mocked(apiFetch)

function totals(tokens: number, cost: number, more: Record<string, unknown> = {}) {
  return { requests: 10, tokens, input_tokens: 0, output_tokens: tokens / 10, cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: cost, unpriced_requests: 0, estimated_requests: 0, subagent_tokens: 0, compaction_tokens: 0, cache_hit_ratio: 0.9, ...more }
}

function reportOf(group: string) {
  const rows: Record<string, unknown[]> = {
    workflow: [
      { key: "ticket-to-merged-pr", label: "ticket-to-merged-pr", workflow: "ticket-to-merged-pr", run_spread: { runs: 4, median_tokens: 1, p90_tokens: 2, median_usd: 3.5, p90_usd: 9 }, ...totals(5_000_000, 20),
        versions: [{ digest: "sha256:b", label: "v2026-11-30a", ...totals(1_200_000, 5) }, { digest: "sha256:a", label: "v2026-11-29", ...totals(3_800_000, 15) }] },
      { key: "", label: "Outside workflows", ...totals(900, 0, { unpriced_requests: 10 }) },
    ],
    run: [{ key: "wr-1", label: "LEG-731", detail: "Fix it", run_id: "wr-1", ...totals(1_000_000, 5) }],
    step: [{ key: "ticket-to-merged-pr/review", label: "review", detail: "ticket-to-merged-pr", ...totals(600_000, 3) }],
  }
  return {
    from: "", to: "", group_by: group, nested: "rollup", totals: totals(5_000_900, 20, { requests: 20, unpriced_requests: 10 }),
    headline: {
      merged_prs: 2, cost_per_merged_pr: 6.5, run_spread: { runs: 4, median_tokens: 1, p90_tokens: 2, median_usd: 3.5, p90_usd: 9 },
      top_runs: [{ key: "wr-1", label: "LEG-731", run_id: "wr-1", ...totals(1, 5) }], top_tasks: [{ key: "t", label: "LEG-731", task_id: "t", ...totals(1, 8) }],
      review: totals(1, 12), build: totals(1, 8), other: totals(0, 0, { requests: 0 }),
    },
    rows: rows[group] ?? [],
  }
}

let location = ""
function Where() {
  const at = useLocation()
  location = at.pathname + at.search
  return null
}

function renderPage(at = "/reports/usage") {
  return render(<MemoryRouter initialEntries={[at]}><UsagePage /><Where /></MemoryRouter>)
}

function lastQuery(): URLSearchParams {
  return new URLSearchParams(String(mockedApiFetch.mock.calls.at(-1)?.[1]).split("?")[1])
}

describe("UsagePage", () => {
  beforeEach(() => {
    mockedApiFetch.mockReset()
    mockedApiFetch.mockImplementation(async (_base, path) => {
      const group = new URLSearchParams(String(path).split("?")[1]).get("group_by") ?? ""
      return { ok: true, status: 200, json: async () => reportOf(group) } as Response
    })
  })
  afterEach(() => cleanup())

  it("shows the headline figures and the workflows of the last 7 days", async () => {
    renderPage()
    const table = await screen.findByRole("table", { name: "Usage by workflow" })
    expect(lastQuery().get("from")).toMatch(/^\d{4}-\d\d-\d\d$/)
    const headline = within(screen.getByRole("region", { name: "Totals" }))
    expect(headline.getByText("$20.00+")).toBeTruthy()
    expect(headline.getByText("$6.50")).toBeTruthy()
    expect(headline.getByText("median of 4 · p90 $9.00")).toBeTruthy()
    expect(headline.getByText(/10 requests of models with no price/)).toBeTruthy()
    const split = within(headline.getByRole("list", { name: "Build and review" }))
    expect(split.getByText("60%")).toBeTruthy()
    expect(within(table).getByText("v2026-11-30a")).toBeTruthy()
    expect(within(table).getByText("1.2M")).toBeTruthy()
    expect(within(table).getByText("No price")).toBeTruthy()
  })

  it("drills from a workflow to its runs, steps and executions, and back out", async () => {
    renderPage()
    fireEvent.click(await screen.findByRole("button", { name: /ticket-to-merged-pr/ }))
    await screen.findByRole("table", { name: "Usage by run" })
    expect(lastQuery().get("workflow")).toBe("ticket-to-merged-pr")
    expect(screen.getByRole("link", { name: "Open run" }).getAttribute("href")).toBe("/workflows/runs/wr-1")
    fireEvent.click(within(screen.getByRole("table")).getByRole("button", { name: /LEG-731/ }))
    await screen.findByRole("table", { name: "Usage by step" })
    expect(lastQuery().get("run")).toBe("wr-1")
    fireEvent.click(within(screen.getByRole("table")).getByRole("button", { name: /review/ }))
    await screen.findByText("No usage in this range.")
    expect(lastQuery().get("step")).toBe("ticket-to-merged-pr/review")
    expect(lastQuery().get("group_by")).toBe("execution")
    fireEvent.click(screen.getByRole("button", { name: "Remove Run LEG-731" }))
    await vi.waitFor(() => expect(lastQuery().get("run")).toBeNull())
    expect(location).not.toContain("run")
  })

  it("asks for usage with no value by name", async () => {
    renderPage()
    fireEvent.click(await screen.findByRole("button", { name: /Outside workflows/ }))
    await vi.waitFor(() => expect(lastQuery().get("workflow")).toBe("none"))
  })

  it("opens at a linked view", async () => {
    renderPage("/reports/usage?run=wr-1&group=step&range=all")
    await screen.findByRole("table", { name: "Usage by step" })
    expect(Object.fromEntries(lastQuery())).toEqual({ group_by: "step", from: "2000-01-01", run: "wr-1" })
  })

  it("shows called workflows on their own when asked", async () => {
    renderPage("/reports/usage?group=step")
    fireEvent.click(await screen.findByRole("checkbox", { name: "Show called workflows on their own" }))
    await vi.waitFor(() => expect(lastQuery().get("nested")).toBe("own"))
  })

  it("says why it could not be read, and tries again", async () => {
    mockedApiFetch.mockResolvedValueOnce({ ok: false, status: 503, json: async () => ({ error: "token usage is not available" }) } as Response)
    renderPage()
    expect(await screen.findByText("token usage is not available")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    await screen.findByRole("table", { name: "Usage by workflow" })
  })
})
