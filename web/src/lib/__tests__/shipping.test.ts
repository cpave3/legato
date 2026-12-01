import { describe, expect, it } from "vitest"
import { authorAwayWords, ciWords, inFilter, phaseWords, refreshErrorWords, shippingLook, shippingPlace, shippingWords, sortShipping, updatedWords, type ShippingLoop } from "../shipping"
import type { CardWork } from "../card-work-types"
import { pull } from "./fixtures/pullStatuses"

// A row of the Shipping page (LEG-747): led by the state of its work item, as
// the server has it, whatever its own phase or pull requests say.

const loop = (over: Partial<ShippingLoop>): ShippingLoop => ({
  loop_id: "rl-1", kind: "run", caller: "review-loop", link: "/workflows/runs/wr-1", repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, status: pull("ready") }],
  phase: "watching", summary: "", pass: 1, max_passes: 5, checks: "passing", needs_you: false, open: true, ready: false, ...over,
})

const work = (state: string, lane?: CardWork["lane"], over: Partial<CardWork> = {}): CardWork => ({ task_id: "LEG-7", key: "LEG-7", state, lane, behind: [], as_of: "2026-11-30T05:21:08Z", ...over })
const of = (state: string, lane: CardWork["lane"], over: Partial<ShippingLoop> = {}) => loop({ work: work(state, lane), ready: state === "ready_to_merge", needs_you: lane === "needs_you" && state !== "ready_to_merge", ...over })

describe("a row's state", () => {
  it("is its item's, and not its phase's, its pull requests' or its author's", () => {
    const held = of("building", "moving", { phase: "held", author: { task: "LEG-7", state: "waiting" }, layers: [{ number: 12, url: "", state: "open", draft: false, status: pull("failing") }] })
    expect(shippingWords(held)).toBe("Building")
    expect(shippingPlace(held)).toBe("moving")
    expect(shippingLook(held)).toMatchObject({ glyph: "▸", tone: "live" })
    expect(inFilter(held, "needs")).toBe(false)
    expect(phaseWords(held)).toBe("Steward held")
    const ready = of("ready_to_merge", "needs_you", { phase: "reviewing" })
    expect(shippingWords(ready)).toBe("Ready to merge")
    expect(shippingPlace(ready)).toBe("ready")
    expect(inFilter(ready, "ready") && inFilter(ready, "needs")).toBe(true)
    expect(shippingWords(loop({ work: work("in_review", "moving", { pass: 3 }) }))).toBe("Review pass 3")
  })

  it("is none of a loop tied to no work, which claims neither", () => {
    const untied = loop({ untied: true, phase: "stuck" })
    expect(shippingWords(untied)).toBe("Not tied to any work")
    expect(inFilter(untied, "needs") || inFilter(untied, "ready")).toBe(false)
    expect(inFilter(untied, "active")).toBe(true)
  })

  it("is its phase, of a server that says no state", () => {
    expect(shippingWords(loop({ phase: "stuck", summary: "Stuck: out of passes" }))).toBe("Stuck: out of passes")
    expect(shippingLook(loop({ phase: "stuck" })).tone).toBe("plain")
  })

  it("is its outcome once ended, or once GitHub says every layer merged", () => {
    const settled = loop({ phase: "ended", open: false, outcome: "merged", settling: true, layers: [{ number: 12, url: "", state: "merged", draft: false, status: pull("merged") }] })
    expect(shippingWords(settled)).toBe("Merged")
    expect(inFilter(settled, "active")).toBe(false)
    expect(inFilter(settled, "ended")).toBe(true)
  })
})

describe("a row's own threads", () => {
  it("says since when an author is away", () => {
    const away = of("in_review", "moving", { phase: "author_away", author: { task: "LEG-7", state: "stopped" }, author_away: { since: "2026-11-30T03:55:00Z", why: "agent LEG-7 has not bound its native endpoint" } })
    expect(phaseWords(away)).toBe("Waiting for the author to come back")
    expect(authorAwayWords(away.author_away!, Date.parse("2026-11-30T04:00:00Z"))).toBe("Away 5m: agent LEG-7 has not bound its native endpoint")
  })

  it("#2202: checks running and blocked by a required review is neither CI failing nor ready to merge", () => {
    const blocked = loop({ layers: [{ number: 12, url: "", state: "open", draft: false, status: pull(["running", "review"]) }] })
    expect(ciWords(blocked)).toBe("Checks running (E2E) · Blocked: needs a required review")
    const stack = loop({ layers: [{ number: 12, url: "", state: "open", draft: false, status: pull("ready") }, { number: 13, url: "", state: "open", draft: false, status: pull("conflicts") }] })
    expect(ciWords(stack)).toContain("#13 Conflicts")
  })
})

describe("sortShipping", () => {
  it("puts ready to merge first, then needs you, what is tied to none, stalled, moving, blocked, ended", () => {
    const loops = [
      loop({ loop_id: "unknown" }), of("blocked", "blocked", { loop_id: "blocked" }), of("in_review", "moving", { loop_id: "moving" }), of("stalled_nudge", "stalled", { loop_id: "stalled" }),
      loop({ loop_id: "ended", phase: "ended", open: false }), loop({ loop_id: "untied", untied: true }), of("needs_review", "needs_you", { loop_id: "needs" }), of("ready_to_merge", "needs_you", { loop_id: "ready" }),
    ]
    expect(sortShipping(loops).map(l => l.loop_id)).toEqual(["ready", "needs", "untied", "stalled", "moving", "blocked", "unknown", "ended"])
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
