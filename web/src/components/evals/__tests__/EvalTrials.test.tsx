import { render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { describe, expect, it } from "vitest"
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
})
