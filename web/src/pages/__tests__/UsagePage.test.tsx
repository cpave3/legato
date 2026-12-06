import { useEffect } from "react"
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter, useLocation } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { apiFetch } from "../../lib/api"
import { UsagePage } from "../UsagePage"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "https://remote.example" }) }))
vi.mock("../../lib/api", () => ({ apiFetch: vi.fn() }))

const mockedApiFetch = vi.mocked(apiFetch)

const work = (weekly: number) => ({ id: "claude:work", name: "Claude · Work", requests: 10, tokens: 4_000_000, windows: [{ meter: "five_hour", label: "5-hour", percent: 18.4 }, { meter: "weekly", label: "weekly", percent: weekly }] })
const synthetic = { id: "manticore:synthetic", name: "synthetic (Manticore)", requests: 10, tokens: 900_000, windows: [] }

function totals(tokens: number, more: Record<string, unknown> = {}) {
  return { requests: 10, tokens, input_tokens: 100_000, output_tokens: tokens / 10, cache_read_tokens: 300_000, cache_write_tokens: 20_000, subscriptions: [], estimated_requests: 0, subagent_tokens: 0, compaction_tokens: 0, cache_hit_ratio: 0.9, ...more }
}

function reportOf(group: string, apiEquivalent = false) {
  const rows: Record<string, unknown[]> = {
    workflow: [
      { key: "ticket-to-merged-pr", label: "ticket-to-merged-pr", workflow: "ticket-to-merged-pr", run_spread: { runs: 4, median_tokens: 350_000, p90_tokens: 900_000 }, ...totals(5_000_000, { subscriptions: [work(2.5)], api_equivalent_usd: apiEquivalent ? 20 : undefined }),
        versions: [{ digest: "sha256:b", label: "v2026-11-30a", ...totals(1_200_000) }, { digest: "sha256:a", label: "v2026-11-29", ...totals(3_800_000) }] },
      { key: "", label: "Outside workflows", ...totals(900) },
    ],
    run: [{ key: "wr-1", label: "LEG-731", detail: "Fix it", run_id: "wr-1", ...totals(1_000_000) }],
    step: [{ key: "ticket-to-merged-pr/review", label: "review", detail: "ticket-to-merged-pr", ...totals(600_000) }],
  }
  return {
    from: "", to: "", group_by: group, nested: "rollup", totals: totals(5_000_900, { requests: 20, subscriptions: [work(3.12), synthetic] }),
    headline: {
      merged_prs: 2, tokens_per_merged_pr: 650_000, run_spread: { runs: 4, median_tokens: 350_000, p90_tokens: 900_000 },
      top_runs: [{ key: "wr-1", label: "LEG-731", run_id: "wr-1", ...totals(1) }], top_tasks: [{ key: "t", label: "LEG-731", task_id: "t", ...totals(1) }],
      review: totals(600), build: totals(400), other: totals(0, { requests: 0 }),
    },
    rows: rows[group] ?? [],
  }
}

let location = ""
function Where() {
  const at = useLocation()
  useEffect(() => { location = at.pathname + at.search })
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
      const query = new URLSearchParams(String(path).split("?")[1])
      return { ok: true, status: 200, json: async () => reportOf(query.get("group_by") ?? "", query.get("api_equivalent") === "true") } as Response
    })
  })
  afterEach(() => cleanup())

  it("shows the headline figures and the workflows of the last 7 days", async () => {
    renderPage()
    const table = await screen.findByRole("table", { name: "Usage by workflow" })
    expect(lastQuery().get("from")).toMatch(/^\d{4}-\d\d-\d\d$/)
    const headline = within(screen.getByRole("region", { name: "Totals" }))
    const figure = (label: string) => headline.getByText(label).parentElement?.textContent
    expect(figure("Tokens")).toBe("Tokens5.0M20 requests")
    expect(figure("Input")).toBe("Input100.0k")
    expect(figure("Output")).toBe("Output500.1k")
    expect(figure("Cache read")).toBe("Cache read300.0k")
    expect(figure("Cache write")).toBe("Cache write20.0k")
    expect(figure("Cache hits")).toBe("Cache hits90%of input")
    expect(figure("Per merged PR")).toBe("Per merged PR650.0k2 merged")
    expect(figure("Per workflow run")).toBe("Per workflow run350.0kmedian of 4, p90 900.0k")
    const split = within(headline.getByRole("list", { name: "Build and review" }))
    expect(split.getByText("60%")).toBeTruthy()
    const shares = within(headline.getByRole("list", { name: "Subscriptions" })).getAllByRole("listitem").map(item => item.textContent)
    expect(shares[0]).toContain("Claude · Work4.0M tokens")
    expect(shares[0]).toContain("18% of a 5-hour window")
    expect(shares[0]).toContain("3.1% of a weekly window")
    expect(shares[1]).toBe("synthetic (Manticore)900.0k tokens")
    expect(within(table).getByText("v2026-11-30a")).toBeTruthy()
    expect(within(table).getByText("1.2M")).toBeTruthy()
    expect(within(table).getByText("18% of Claude · Work 5-hour")).toBeTruthy()
    expect(within(table).getByText("2.5% of Claude · Work weekly")).toBeTruthy()
    for (const name of ["Tokens", "Input", "Output", "Cache read", "Cache write", "Cache hits"]) expect(within(table).getByRole("columnheader", { name })).toBeTruthy()
  })

  it("is titled Reports, as its rail label is, with Usage the current tab", async () => {
    renderPage()
    await screen.findByRole("table", { name: "Usage by workflow" })
    expect(screen.getAllByRole("heading", { level: 1 }).map(heading => heading.textContent)).toEqual(["Reports"])
    expect(screen.getByRole("link", { name: "Usage" }).getAttribute("aria-current")).toBe("page")
  })

  it("has no dollars until the API-equivalent column is asked for", async () => {
    const { container } = renderPage()
    await screen.findByRole("table", { name: "Usage by workflow" })
    expect(container.textContent).not.toContain("$")
    expect(lastQuery().get("api_equivalent")).toBeNull()
    fireEvent.click(screen.getByRole("checkbox", { name: "Show API-equivalent cost" }))
    expect(await screen.findByRole("columnheader", { name: "API-equivalent" })).toBeTruthy()
    expect(lastQuery().get("api_equivalent")).toBe("true")
    const table = within(screen.getByRole("table"))
    await vi.waitFor(() => expect(table.getByText("$20.00")).toBeTruthy())
    // Outside workflows has requests with no price, so it has no figure.
    expect(container.textContent?.match(/\$/g)).toHaveLength(1)
  })

  it("shows the empty state without headline figures when the range has no requests", async () => {
    const empty = reportOf("workflow")
    empty.rows = []
    empty.totals.requests = 0
    mockedApiFetch.mockResolvedValueOnce({ ok: true, status: 200, json: async () => empty } as Response)
    renderPage()
    expect(await screen.findByRole("heading", { name: "No usage in this range" })).toBeTruthy()
    expect(screen.queryByRole("region", { name: "Totals" })).toBeNull()
    expect(screen.queryByRole("table")).toBeNull()
    expect(screen.getByRole("button", { name: "30 days" })).toBeTruthy()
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
    await screen.findByRole("heading", { name: "No usage in this range" })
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
    expect((await screen.findByRole("alert")).textContent).toBe("Could not load usage: token usage is not available")
    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    await screen.findByRole("table", { name: "Usage by workflow" })
  })
})
