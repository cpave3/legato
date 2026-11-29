import { describe, expect, it } from "vitest"
import { inFilter, refreshErrorWords, shippingStatus, sortShipping, statusLabel, updatedWords, type ShippingLoop } from "../shipping"

// The Shipping page's status of a loop (LEG-714): ready to merge, needs
// you, agent working, in review, approved but not ready yet, ended.

const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "run", caller: "review-loop", link: "/workflows/runs/wr-1", repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, mergeable: "MERGEABLE" }],
  phase: "watching", summary: "", pass: 1, max_passes: 5, checks: "passing", needs_you: false, open: true, ...over,
})

describe("shippingStatus", () => {
  it("is ready to merge when approved, checks passing, mergeable and out of draft", () => {
    for (const phase of ["approved", "watching", "waiting_for_merge"] as const) {
      expect(shippingStatus(loop({ phase, open: phase !== "waiting_for_merge" }))).toBe("ready")
    }
    // Checks not counted by the loop do not hold it back.
    expect(shippingStatus(loop({ phase: "approved", checks: undefined }))).toBe("ready")
    // GitHub still working mergeability out does not either.
    expect(shippingStatus(loop({ layers: [{ number: 12, url: "", state: "open", draft: false, mergeable: "UNKNOWN" }] }))).toBe("ready")
  })

  it("is approved but not ready while checks run, a layer is a draft, behind or conflicting", () => {
    expect(shippingStatus(loop({ checks: "pending" }))).toBe("approved")
    expect(statusLabel(loop({ checks: "pending" }))).toBe("Approved · checks running")
    expect(shippingStatus(loop({ layers: [{ number: 12, url: "", state: "open", draft: true }] }))).toBe("approved")
    expect(statusLabel(loop({ layers: [{ number: 12, url: "", state: "open", draft: true }] }))).toBe("Approved · still a draft")
    expect(statusLabel(loop({ layers: [{ number: 12, url: "", state: "open", draft: false, mergeable: "BEHIND" }] }))).toBe("Approved · behind its base")
    expect(statusLabel(loop({ layers: [{ number: 12, url: "", state: "open", draft: false, mergeable: "CONFLICTING" }] }))).toBe("Approved · conflicts")
  })

  it("needs you when held, stuck, failing after approval, or flagged by Legato", () => {
    expect(shippingStatus(loop({ phase: "held", needs_you: true }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "stuck", needs_you: true }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "watching", checks: "failing" }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "waiting_for_merge", open: false, checks: "failing" }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "changes_requested", needs_you: true, author: { task: "LEG-7", state: "waiting" } }))).toBe("needs")
    expect(statusLabel(loop({ phase: "held", needs_you: true }))).toBe("Needs you · steward held")
    expect(statusLabel(loop({ phase: "watching", checks: "failing" }))).toBe("Needs you · checks failing")
    // Pushed past its approval (read by Refresh): not a merge to make.
    const pushed = loop({ phase: "waiting_for_merge", open: false, head_moved: true })
    expect(shippingStatus(pushed)).toBe("needs")
    expect(statusLabel(pushed)).toBe("Needs you · new commits since approval")
  })

  it("is the agent working while the author fixes findings, rebases or answers the steward", () => {
    expect(shippingStatus(loop({ phase: "changes_requested", author: { task: "LEG-7", state: "working" } }))).toBe("agent")
    expect(shippingStatus(loop({ phase: "authoring" }))).toBe("agent")
    // Approved, but its author is at work: a push is coming.
    expect(shippingStatus(loop({ phase: "watching", author: { task: "LEG-7", state: "background" } }))).toBe("agent")
    expect(statusLabel(loop({ phase: "changes_requested", findings: { total: 3, blocking: 2, nits: 1, open: 2 } }))).toBe("Agent working · 2 to fix")
  })

  it("is in review while a pass runs or is due", () => {
    expect(shippingStatus(loop({ phase: "reviewing", pass: 2 }))).toBe("review")
    expect(statusLabel(loop({ phase: "reviewing", pass: 2 }))).toBe("In review · pass 2 of 5")
  })

  it("is ended once closed, or once GitHub says every layer merged", () => {
    expect(shippingStatus(loop({ phase: "ended", open: false, outcome: "merged" }))).toBe("ended")
    const settled = loop({ phase: "ended", open: false, outcome: "merged", settling: true, layers: [{ number: 12, url: "", state: "merged", draft: false }] })
    expect(shippingStatus(settled)).toBe("ended")
    expect(statusLabel(settled)).toBe("Merged")
    expect(inFilter(settled, "active")).toBe(false)
    expect(inFilter(settled, "ended")).toBe(true)
  })
})

describe("sortShipping", () => {
  it("puts ready to merge first, then needs you, agent working, in review, approved, ended", () => {
    const loops = [
      loop({ loop_id: "review", phase: "reviewing" }),
      loop({ loop_id: "ended", phase: "ended", open: false }),
      loop({ loop_id: "agent", phase: "changes_requested" }),
      loop({ loop_id: "approved", checks: "pending" }),
      loop({ loop_id: "needs", phase: "held", needs_you: true }),
      loop({ loop_id: "ready" }),
    ]
    expect(sortShipping(loops).map(l => l.loop_id)).toEqual(["ready", "needs", "agent", "review", "approved", "ended"])
  })

  it("filters Ready to merge on its own", () => {
    expect(inFilter(loop({}), "ready")).toBe(true)
    expect(inFilter(loop({ checks: "pending" }), "ready")).toBe(false)
  })
})

describe("updatedWords", () => {
  const now = Date.parse("2026-11-29T10:00:00Z")
  it("says when the page last read its list", () => {
    expect(updatedWords(now - 2_000, now)).toBe("Updated just now")
    expect(updatedWords(now - 12_000, now)).toBe("Updated 12 s ago")
    expect(updatedWords(now - 5 * 60_000, now)).toBe("Updated 5 min ago")
    expect(updatedWords(now - 3 * 3_600_000, now)).toBe("Updated 3 h ago")
    expect(updatedWords(0, now)).toBe("")
  })
})

describe("refreshErrorWords", () => {
  const now = Date.parse("2026-11-29T10:00:00Z")
  it("says why GitHub was not read", () => {
    expect(refreshErrorWords({ repo: "acme/widget", code: "rate_limited", message: "x", retry_at: "2026-11-29T10:04:00Z" }, now))
      .toBe("GitHub rate-limited the read of acme/widget: try again in 4 min")
    expect(refreshErrorWords({ repo: "acme/widget", code: "unreachable", message: "GitHub answered 502: Bad Gateway" }, now))
      .toBe("Couldn't reach GitHub for acme/widget: GitHub answered 502: Bad Gateway")
    expect(refreshErrorWords({ repo: "acme/widget", code: "refused", message: "GitHub answered 404: Not Found" }, now))
      .toBe("GitHub refused the read of acme/widget: GitHub answered 404: Not Found")
    expect(refreshErrorWords({ code: "unavailable", message: "Legato has no reviewer App to read the pull requests with" }, now))
      .toBe("Legato has no reviewer App to read the pull requests with")
  })
})
