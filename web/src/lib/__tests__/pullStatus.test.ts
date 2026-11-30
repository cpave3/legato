import { describe, expect, it } from "vitest"
import { asOf, oldestRead, pullText } from "../pullStatus"
import { pull } from "./fixtures/pullStatuses"

describe("a pull request's status", () => {
  it("is the whole verdict in a line", () => {
    expect(pullText(pull("ready"))).toBe("Ready to merge")
    expect(pullText(pull(["running", "review"]))).toBe("Checks running (E2E) · Blocked: needs a required review")
  })

  it("says when GitHub was read", () => {
    const now = Date.parse("2026-11-30T02:00:00Z")
    expect(asOf("2026-11-30T01:59:30Z", now)).toBe("as of just now")
    expect(asOf("2026-11-30T01:58:00Z", now)).toBe("as of 2 min ago")
    expect(asOf("2026-11-29T23:00:00Z", now)).toBe("as of 3 h ago")
    expect(asOf(undefined, now)).toBe("")
  })

  it("is as old as its oldest read, and unread while one is", () => {
    expect(oldestRead([pull("ready"), pull("ready", { read_at: "2026-11-30T01:00:00Z" })])).toBe("2026-11-30T01:00:00Z")
    expect(oldestRead([pull("ready"), pull("unread")])).toBeUndefined()
    expect(oldestRead([])).toBeUndefined()
  })
})
