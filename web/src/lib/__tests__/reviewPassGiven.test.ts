import { beforeEach, describe, expect, it, vi } from "vitest"

const apiFetch = vi.hoisted(() => vi.fn())
vi.mock("../api", () => ({ apiFetch }))

import { fetchReviewPassGiven } from "../workflow"

describe("fetchReviewPassGiven", () => {
  beforeEach(() => { apiFetch.mockReset() })

  it("reads a loop's pass by its escaped loop ID", async () => {
    apiFetch.mockResolvedValue(new Response(JSON.stringify({ loop_id: "rl/1", pass: 2 })))
    expect(await fetchReviewPassGiven("", "rl/1", 2)).toMatchObject({ pass: 2 })
    expect(apiFetch).toHaveBeenCalledWith("", "/api/review-loops/rl%2F1/passes/2")
  })

  it("says why the server refused, not its JSON", async () => {
    apiFetch.mockResolvedValue(new Response(JSON.stringify({ error: "no pass 3 of loop rl-1" }), { status: 404 }))
    await expect(fetchReviewPassGiven("", "rl-1", 3)).rejects.toThrow(/^no pass 3 of loop rl-1$/)
  })
})
