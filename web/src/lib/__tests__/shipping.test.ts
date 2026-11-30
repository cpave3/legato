import { describe, expect, it } from "vitest"
import { authorAwayWords, ciTrouble, ciWords, inFilter, refreshErrorWords, shippingStatus, sortShipping, statusLabel, updatedWords, type ShippingLoop } from "../shipping"
import type { PullState } from "../pullStatus"
import { pull } from "./fixtures/pullStatuses"

// The Shipping page's status of a loop (LEG-714): ready to merge, needs
// you, agent working, in review, approved but not ready yet, ended.

const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "run", caller: "review-loop", link: "/workflows/runs/wr-1", repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, status: pull("ready") }],
  phase: "watching", summary: "", pass: 1, max_passes: 5, checks: "passing", needs_you: false, open: true, ready: true, ...over,
})

// waits is a loop the server says is not ready, its pull request waiting for
// these.
const waits = (kinds: PullState | PullState[], over: Partial<ShippingLoop> = {}) =>
  loop({ ready: false, layers: [{ number: 12, url: "", state: "open", draft: false, status: pull(kinds) }], ...over })

describe("shippingStatus", () => {
  it("is ready to merge only when the server says so", () => {
    for (const phase of ["approved", "watching", "waiting_for_merge"] as const) {
      expect(shippingStatus(loop({ phase, open: phase !== "waiting_for_merge" }))).toBe("ready")
    }
    expect(shippingStatus(loop({ ready: false }))).toBe("approved")
    // An older server, which does not say.
    expect(shippingStatus(loop({ ready: undefined as unknown as boolean }))).toBe("approved")
  })

  it("is approved but not ready, and says what it waits for", () => {
    expect(statusLabel(waits("running"))).toBe("Approved · Checks running (E2E)")
    expect(statusLabel(waits("draft"))).toBe("Approved · Draft")
    expect(statusLabel(waits("behind"))).toBe("Approved · Behind its base")
    expect(statusLabel(waits("unread"))).toBe("Approved · Not read yet")
    expect(statusLabel(waits("unknown"))).toBe("Approved · GitHub is working out if it merges")
    const stack = loop({ ready: false, layers: [{ number: 12, url: "", state: "open", draft: false, status: pull("ready") }, { number: 13, url: "", state: "open", draft: false, status: pull("conflicts") }] })
    expect(statusLabel(stack)).toBe("Approved · #13 Conflicts")
  })

  it("waits for an author that could not be told, and needs no one", () => {
    const away = loop({ phase: "author_away", ready: false, author: { task: "LEG-7", state: "stopped" }, author_away: { since: "2026-11-30T03:55:00Z", why: "agent LEG-7 has not bound its native endpoint" } })
    expect(shippingStatus(away)).toBe("agent")
    expect(statusLabel(away)).toBe("Waiting for the author to come back")
    expect(authorAwayWords(away.author_away!, Date.parse("2026-11-30T04:00:00Z"))).toBe("Away 5m: agent LEG-7 has not bound its native endpoint")
  })

  it("needs you when held, stuck, or the server says so, and says why", () => {
    expect(shippingStatus(loop({ phase: "held", needs_you: true }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "stuck", needs_you: true }))).toBe("needs")
    expect(shippingStatus(loop({ phase: "changes_requested", needs_you: true, author: { task: "LEG-7", state: "waiting" } }))).toBe("needs")
    expect(statusLabel(loop({ phase: "held", needs_you: true }))).toBe("Needs you · steward held")
    expect(statusLabel(waits("failing", { needs_you: true }))).toBe("Needs you · CI failing: go")
    const pushed = loop({ phase: "waiting_for_merge", open: false, ready: false, needs_you: true, head_moved: true })
    expect(statusLabel(pushed)).toBe("Needs you · new commits since approval")
  })

  it("#2202: checks running and blocked by a required review is neither CI failing nor ready to merge", () => {
    const blocked = waits(["running", "review"], { needs_you: true })
    expect(shippingStatus(blocked)).toBe("needs")
    expect(statusLabel(blocked)).toBe("Needs you · Blocked: needs a required review")
    expect(ciWords(blocked)).toBe("Checks running (E2E) · Blocked: needs a required review")
    expect(ciTrouble(blocked)).toBe(true)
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
    const settled = loop({ phase: "ended", open: false, outcome: "merged", settling: true, layers: [{ number: 12, url: "", state: "merged", draft: false, status: pull("merged") }] })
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
      waits("running", { loop_id: "approved" }),
      loop({ loop_id: "needs", phase: "held", needs_you: true }),
      loop({ loop_id: "ready" }),
    ]
    expect(sortShipping(loops).map(l => l.loop_id)).toEqual(["ready", "needs", "agent", "review", "approved", "ended"])
  })

  it("filters Ready to merge on its own", () => {
    expect(inFilter(loop({}), "ready")).toBe(true)
    expect(inFilter(waits("running"), "ready")).toBe(false)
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
