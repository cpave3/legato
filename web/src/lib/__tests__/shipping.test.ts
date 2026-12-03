import { describe, expect, it } from "vitest"
import { authorAwayWords, phaseWords, refreshErrorWords, replacedWords, updatedWords, type ShippingLoop } from "../shipping"
import type { CardWork } from "../card-work-types"
import { pull } from "./fixtures/pullStatuses"

// The Shipping page's words for a loop's own threads, and for its list; what
// a row says of its state is shippingStatus.test.ts.

const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "run", caller: "review-loop", link: "/workflows/runs/wr-1", repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, status: pull("ready") }],
  phase: "watching", summary: "", pass: 1, max_passes: 5, checks: "passing", needs_you: false, open: true, ready: false, ...over,
})

const work = (state: string, lane?: CardWork["lane"], over: Partial<CardWork> = {}): CardWork => ({ task_id: "LEG-7", key: "LEG-7", state, lane, behind: [], as_of: "2026-11-30T05:21:08Z", ...over })
const of = (state: string, lane: CardWork["lane"], over: Partial<ShippingLoop> = {}) => loop({ work: work(state, lane), ready: state === "ready_to_merge", needs_you: lane === "needs_you" && state !== "ready_to_merge", ...over })

describe("a row's own threads", () => {
  it("says since when an author is away", () => {
    const away = of("in_review", "moving", { phase: "author_away", author: { task: "LEG-7", state: "stopped" }, author_away: { since: "2026-11-30T03:55:00Z", why: "agent LEG-7 has not bound its native endpoint" } })
    expect(phaseWords(away)).toBe("Waiting for the author to come back")
    expect(authorAwayWords(away.author_away!, Date.parse("2026-11-30T04:00:00Z"))).toBe("Away 5m: agent LEG-7 has not bound its native endpoint")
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

describe("a loop a newer one replaced", () => {
  // LEG-787: a review-loop run again on a card's pull requests keeps a loop
  // of its own; the newer row lists it, with how it ended and when.
  it("says how it ended, on which pull requests, and when", () => {
    const now = Date.parse("2026-12-02T09:30:00Z")
    expect(replacedWords({ loop_id: "rl-1", link: "/workflows/runs/wr-1", outcome: "approved", summary: "Approved", closed_at: "2026-12-01T23:37:04Z", prs: [533, 534] }, now))
      .toBe("Replaced an earlier loop: Approved · #533, #534 · 9h ago")
    expect(replacedWords({ loop_id: "rl-2", link: "", summary: "Closed, not merged", prs: [523] }, now)).toBe("Replaced an earlier loop: Closed, not merged · #523")
  })
})
