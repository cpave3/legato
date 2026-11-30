import { describe, expect, it } from "vitest"
import { prStatus } from "../prStatus"
import type { PRMetaView } from "../board-types"
import type { PullState } from "../pullStatus"
import { pull } from "./fixtures/pullStatuses"

function pr(kinds: PullState | PullState[], overrides: Partial<PRMetaView> = {}): PRMetaView {
  return {
    repo: "acme/app", branch: "b", pr_number: 1, pr_url: "", state: "OPEN", is_draft: false,
    review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "", sync_outcome: "", sync_error: "",
    status: pull(kinds), ...overrides,
  }
}

describe("prStatus", () => {
  it.each<[PullState, string, string]>([
    ["merged", "Merged", "done"], ["closed", "Closed, not merged", "muted"], ["draft", "Draft", "muted"], ["failing", "CI failing: go", "error"],
    ["changes", "Changes requested", "error"], ["running", "Checks running (E2E)", "needs"], ["review", "Blocked: needs a required review", "needs"],
    ["ready", "Ready to merge", "live"], ["conflicts", "Conflicts", "error"], ["unread", "Not read yet", "muted"],
  ])("says the server's verdict: %s", (state, word, tone) => {
    expect(prStatus(pr(state))).toMatchObject({ state, word, tone })
  })

  it("decides nothing of its own: the old fields say one thing, the verdict another", () => {
    expect(prStatus(pr("ready", { check_status: "fail", review_decision: "CHANGES_REQUESTED" }))).toMatchObject({ word: "Ready to merge", needsYou: false })
  })

  it("is not read when the server sends no verdict", () => {
    expect(prStatus(pr("ready", { status: undefined, check_status: "pass", review_decision: "APPROVED" }))).toMatchObject({ state: "unread", word: "Not read yet" })
    expect(prStatus(pr("ready", { status: undefined, state: "MERGED" })).word).toBe("Merged")
  })

  it("holds a ready PR above a layer that is not", () => {
    expect(prStatus(pr("ready"), true)).toMatchObject({ state: "held", word: "Waits on a layer below", needsYou: false })
    expect(prStatus(pr("running"), true).word).toBe("Checks running (E2E)")
  })

  it("adds the other reasons, the notes, the comments, and when it was read", () => {
    expect(prStatus(pr(["running", "review"], { comment_count: 1 }))).toMatchObject({ word: "Checks running (E2E)", detail: ["Blocked: needs a required review", "1 comment"], readAt: "2026-11-30T02:00:00Z" })
    expect(prStatus(pr("ready", { status: pull("ready", { notes: ["Also failing on main: docs"] }), comment_count: 6 })).detail).toEqual(["Also failing on main: docs", "6 comments"])
    expect(prStatus(pr("merged", { comment_count: 4 })).detail).toEqual([])
  })

  it("needs the operator only for their own PR failing or with changes requested, or someone else's awaiting their review", () => {
    expect(prStatus(pr("failing"))).toMatchObject({ needsYou: true, action: "my_pr" })
    expect(prStatus(pr(["conflicts", "changes"]))).toMatchObject({ needsYou: true, action: "my_pr" })
    for (const state of ["ready", "review", "running", "merged", "unread"] as const) expect(prStatus(pr(state)).needsYou).toBe(false)
    expect(prStatus(pr(["draft", "failing"])).needsYou).toBe(false)
    expect(prStatus(pr("running", { pinned: true, comment_count: 3 }))).toMatchObject({ word: "Checks running (E2E)", needsYou: true, action: "others_pr", detail: ["Your review", "3 comments"] })
    expect(prStatus(pr("failing", { pinned: true, status: pull("failing", { review_decision: "APPROVED" }) })).needsYou).toBe(false)
  })
})
