import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { describe, expect, it, vi } from "vitest"
import { EvalTrials } from "../EvalTrials"
import type { EvalTrial } from "../../../lib/evalScorecard"

const now = Date.parse("2026-12-07T12:00:00Z")
const trial = (over: Partial<EvalTrial>): EvalTrial => ({ id: "et-1", eval: "health", eval_digest: "d", mode: "shadow", variant: "chimera", status: "applied", created_ms: now - 5 * 60_000, updated_ms: now, ...over })

describe("an eval's recent trials", () => {
  it("says in words why a shadow was skipped or not scored, keeping its code", () => {
    render(<MemoryRouter><EvalTrials now={now} error={null} trials={[
      trial({ id: "et-sandbox", status: "skipped", reason: "sandbox_off", primary_run_id: "wr-primary" }),
      trial({ id: "et-meter", status: "skipped", reason: "meter_ceiling: claude 92% of 90%" }),
      trial({ id: "et-infra", status: "unscored", reason: "infra: spawn_refused", run_id: "wr-shadow", primary_run_id: "wr-primary" }),
    ]} /></MemoryRouter>)
    const rows = screen.getAllByRole("listitem")
    expect(rows[0].textContent).toContain("Legato's sandbox is off")
    expect(rows[0].textContent).toContain("sandbox_off")
    expect(within(rows[0]).getByRole("link", { name: /wr-primary/ }).getAttribute("href")).toBe("/workflows/runs/wr-primary")
    expect(rows[1].textContent).toContain("at the eval's meter_ceiling")
    expect(rows[1].textContent).toContain("claude 92% of 90%")
    expect(rows[2].textContent).toContain("Infrastructure failed its run")
    expect(within(rows[2]).getByRole("link", { name: /Run wr-shadow/ }).getAttribute("href")).toBe("/workflows/runs/wr-shadow")
  })

  it("shows an unknown reason as it is", () => {
    render(<MemoryRouter><EvalTrials now={now} error={null} trials={[trial({ status: "skipped", reason: "something_new" })]} /></MemoryRouter>)
    expect(screen.getByRole("listitem").textContent).toContain("something_new")
  })

  it("offers Cancel on pending and running trials only, saying what it does first", async () => {
    const onCancel = vi.fn().mockResolvedValue(undefined)
    render(<MemoryRouter><EvalTrials now={now} error={null} onCancel={onCancel} trials={[
      trial({ id: "et-pending", mode: "pure", status: "pending", reason: "queued" }),
      trial({ id: "et-running", mode: "pure", status: "applied", run_id: "wr-1", run_status: "running" }),
      trial({ id: "et-done", mode: "pure", status: "applied", run_id: "wr-2", run_status: "succeeded" }),
      trial({ id: "et-skipped", mode: "pure", status: "skipped", reason: "cancelled" }),
    ]} /></MemoryRouter>)
    const rows = screen.getAllByRole("listitem")
    expect(within(rows[0]).getByRole("button", { name: "Cancel trial et-pending" })).toBeTruthy()
    expect(within(rows[2]).queryByRole("button", { name: /Cancel/ })).toBeNull()
    expect(within(rows[3]).queryByRole("button", { name: /Cancel/ })).toBeNull()
    expect(rows[3].textContent).toContain("The operator cancelled it")

    fireEvent.click(within(rows[1]).getByRole("button", { name: "Cancel trial et-running" }))
    const dialog = await screen.findByRole("dialog")
    expect(dialog.textContent).toContain("Its run is cancelled")
    expect(onCancel).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel trial" }))
    await waitFor(() => expect(onCancel).toHaveBeenCalledTimes(1))
    expect(onCancel.mock.calls[0][0].id).toBe("et-running")
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("offers no Cancel without a way to cancel", () => {
    render(<MemoryRouter><EvalTrials now={now} error={null} trials={[trial({ status: "pending" })]} /></MemoryRouter>)
    expect(screen.queryByRole("button", { name: /Cancel/ })).toBeNull()
  })

  it("offers Release on a trial a budget holds, and marks one over budget", async () => {
    const onRelease = vi.fn().mockResolvedValue(undefined)
    render(<MemoryRouter><EvalTrials now={now} error={null} onRelease={onRelease} trials={[
      trial({ id: "et-held", mode: "pure", status: "pending", reason: "budget: trials_per_day 15 of 15 trials today" }),
      trial({ id: "et-queued", mode: "pure", status: "pending", reason: "queued" }),
      trial({ id: "et-over", mode: "pure", status: "applied", run_id: "wr-1", run_status: "running", over_budget: true }),
    ]} /></MemoryRouter>)
    const rows = screen.getAllByRole("listitem")
    expect(rows[0].textContent).toContain("A budget is spent")
    expect(within(rows[1]).queryByRole("button", { name: /Release/ })).toBeNull()
    expect(within(rows[2]).queryByRole("button", { name: /Release/ })).toBeNull()
    expect(rows[2].textContent).toContain("Over budget")
    fireEvent.click(within(rows[0]).getByRole("button", { name: "Release trial et-held" }))
    await waitFor(() => expect(onRelease).toHaveBeenCalledTimes(1))
    expect(onRelease.mock.calls[0][0].id).toBe("et-held")
  })
})
