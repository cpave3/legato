import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import type { AgentChanges } from "../../lib/agentChanges"

const { fetchAgentChanges } = vi.hoisted(() => ({ fetchAgentChanges: vi.fn() }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/agentChanges", async (original) => ({ ...(await original<object>()), fetchAgentChanges }))

import { AgentChangesPanel } from "../AgentChangesPanel"

const changes = (overrides: Partial<AgentChanges> = {}): AgentChanges => ({
  task_id: "T-1", from: "base", start: "e07d513aaaa", branch: "work", head: "4be19d0aaaa", base: "7a31f0caaaa", base_ref: "origin/main",
  pull_request: { repo: "o/r", number: 31 },
  totals: { files: 3, added: 162, removed: 5 },
  committed: { files: 2, added: 148, removed: 0, changes: [
    { path: "saved.go", status: "added", added: 148, removed: 0 },
    { path: "filters.ts", old_path: "filter.ts", status: "renamed", added: 0, removed: 0 },
  ] },
  uncommitted: { files: 1, added: 14, removed: 5, changes: [{ path: "saved_test.go", status: "modified", added: 14, removed: 5 }] },
  commits: [{ sha: "4be19d0aaaa", subject: "list page reads saved filters", time: "2026-12-01T04:00:00Z" }],
  truncated: false,
  ...overrides,
})

const show = (activity = "working") => {
  const client = createQueryClient()
  const panel = (state: string) => <QueryClientProvider client={client}><AgentChangesPanel agentId="T-1" activity={state} onClose={() => {}} mobile={false} /></QueryClientProvider>
  const { rerender } = render(panel(activity))
  return (state: string) => rerender(panel(state))
}

beforeEach(() => fetchAgentChanges.mockReset())
afterEach(cleanup)

describe("AgentChangesPanel", () => {
  it("shows what is committed apart from what is not, with the totals and the pull request", async () => {
    fetchAgentChanges.mockResolvedValue(changes())
    show()
    const committed = await screen.findByRole("region", { name: "Committed" })
    expect(committed.textContent).toContain("2 files in 1 commit")
    expect(committed.textContent).toContain("filter.ts → filters.ts")
    const uncommitted = screen.getByRole("region", { name: "Uncommitted" })
    expect(within(uncommitted).getByText("saved_test.go")).toBeTruthy()
    expect(uncommitted.textContent).toContain("+14")
    expect(screen.getByText("+162")).toBeTruthy()
    expect(screen.getByText("From 7a31f0c on origin/main to 4be19d0 · PR #31")).toBeTruthy()
    expect(screen.getByText("list page reads saved filters")).toBeTruthy()
  })

  it("compares with the commit the agent started on when asked", async () => {
    fetchAgentChanges.mockImplementation((_base: string, _task: string, from: string) => Promise.resolve(changes({ from: from as "base" | "start", base: from === "start" ? "e07d513aaaa" : "7a31f0caaaa" })))
    show()
    await screen.findByText(/on origin\/main/)
    fireEvent.change(screen.getByLabelText("Compared with"), { target: { value: "start" } })
    expect(await screen.findByText(/From e07d513, checked out when Legato started the agent/)).toBeTruthy()
    expect(fetchAgentChanges).toHaveBeenLastCalledWith("", "T-1", "start")
  })

  it("says why there is nothing to show, and that no starting commit is recorded", async () => {
    fetchAgentChanges.mockResolvedValue(changes({ start: undefined, unavailable: { reason: "away", message: "The task is away on laptop." } }))
    show()
    expect(await screen.findByText("The task is away on laptop.")).toBeTruthy()
    expect(screen.getByRole<HTMLOptionElement>("option", { name: /not recorded/ }).disabled).toBe(true)
  })

  it("reads again when the agent stops, and on Refresh", async () => {
    fetchAgentChanges.mockResolvedValue(changes())
    const rerender = show("working")
    await screen.findByRole("region", { name: "Committed" })
    expect(fetchAgentChanges).toHaveBeenCalledTimes(1)
    rerender("")
    await waitFor(() => expect(fetchAgentChanges).toHaveBeenCalledTimes(2))
    fireEvent.click(await screen.findByRole("button", { name: "Refresh" }))
    await waitFor(() => expect(fetchAgentChanges).toHaveBeenCalledTimes(3))
  })
})
