import { cleanup, render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { apiFetch } from "../../lib/api"
import { useLoopUsage } from "../../hooks/useTokenUsage"
import { UsageLine } from "../UsageLine"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/api", () => ({ apiFetch: vi.fn() }))

const mockedApiFetch = vi.mocked(apiFetch)
const answer = (requests: number, rows: unknown[] = []) => ({ ok: true, json: async () => ({ totals: { requests, tokens: 1_200_000, subscriptions: [{ id: "claude:work", name: "Claude · Work", requests, tokens: 1_000_000, windows: [{ meter: "five_hour", label: "5-hour", percent: 18.2 }, { meter: "weekly", label: "weekly", percent: 3.12 }] }, { id: "", name: "Unknown subscription", requests, tokens: 200_000, windows: [] }] }, rows }) } as Response)

afterEach(() => { cleanup(); mockedApiFetch.mockReset() })

describe("UsageLine", () => {
  it("says what a run used and leads to its steps", async () => {
    mockedApiFetch.mockResolvedValue(answer(9))
    render(<MemoryRouter><UsageLine filter="run" value="wr-1" group="step" /></MemoryRouter>)
    const link = await screen.findByRole("link", { name: "1.2M tokens · 18% of Claude · Work 5-hour · 3.1% of Claude · Work weekly" })
    expect(link.getAttribute("href")).toBe("/reports/usage?run=wr-1&group=step&range=all")
    expect(mockedApiFetch.mock.calls[0][1]).toBe("/api/report/usage?group_by=step&run=wr-1")
  })

  it("shows nothing before anything was used, or when it cannot be read", async () => {
    mockedApiFetch.mockResolvedValueOnce(answer(0)).mockRejectedValueOnce(new Error("offline"))
    const { container } = render(<MemoryRouter><UsageLine filter="run" value="wr-1" group="step" /><UsageLine filter="run" value="wr-2" group="step" /></MemoryRouter>)
    await vi.waitFor(() => expect(mockedApiFetch).toHaveBeenCalledTimes(2))
    await Promise.resolve()
    expect(container.textContent).toBe("")
  })
})

describe("useLoopUsage", () => {
  function Loops({ ids }: { ids: string[] }) {
    const usage = useLoopUsage(ids)
    return <p>{Object.keys(usage).join(" ")}</p>
  }

  it("reads every loop's usage in one request, and none without loops", async () => {
    mockedApiFetch.mockResolvedValue(answer(2, [{ key: "rl-1" }, { key: "rl-2" }]))
    render(<Loops ids={[]} />)
    expect(mockedApiFetch).not.toHaveBeenCalled()
    render(<Loops ids={["rl-2", "rl-1"]} />)
    await screen.findByText("rl-1 rl-2")
    expect(mockedApiFetch).toHaveBeenCalledTimes(1)
    expect(mockedApiFetch.mock.calls[0][1]).toBe("/api/report/usage?group_by=loop&loop=rl-1%2Crl-2")
  })
})
