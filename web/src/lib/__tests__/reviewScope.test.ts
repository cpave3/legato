import { describe, expect, it } from "vitest"
import { reviewScopeKey, reviewScopePath, stageLines, type ReviewScopePreview } from "../reviewScope"

// The review scope preview's address and what it says of each stage
// (LEG-1078).

describe("reviewScopePath", () => {
  it("names a loop, or a pull request with its scope, and the preset asked for", () => {
    expect(reviewScopePath({ kind: "loop", loopId: "rl-1" })).toBe("/api/review-loops/rl-1/scope")
    expect(reviewScopePath({ kind: "loop", loopId: "rl-1" }, "ocr-style")).toBe("/api/review-loops/rl-1/scope?preset=ocr-style")
    expect(reviewScopePath({ kind: "pr", repo: "acme/widget", pr: 12 })).toBe("/api/review-scope?repo=acme%2Fwidget&pr=12")
    expect(reviewScopePath({ kind: "pr", repo: "acme/widget", pr: 12, scope: "pr" }, "x")).toBe("/api/review-scope?repo=acme%2Fwidget&pr=12&scope=pr&preset=x")
  })
  it("keys a stack and the pull request alone apart", () => {
    expect(reviewScopeKey({ kind: "pr", repo: "a/b", pr: 1 })).not.toBe(reviewScopeKey({ kind: "pr", repo: "a/b", pr: 1, scope: "pr" }))
  })
})

const preview = (more: Partial<ReviewScopePreview>): ReviewScopePreview => ({ repo: "acme/widget", pass: 2, prs: [], preset: "legato-v1", preset_digest: "sha256:x", manifest: {}, ...more })

describe("stageLines", () => {
  it("says the baseline, each widening reason, the group and the prompt's size", () => {
    expect(stageLines(preview({ manifest: {
      baseline: { pass: 1, module: "last-posted-pass" },
      widening: { full: true, reasons: [{ module: "config-fingerprint", reason: "the review preset changed since pass 1" }] },
      partition: [{ group: "all", prs: [7, 8], paths: [] }],
      prompt: { sections: [{ module: "header", bytes: 10 }], bytes: 10 },
    } }))).toEqual([
      "Baseline: pass 1 (last-posted-pass)",
      "Widened to a full review by config-fingerprint: the review preset changed since pass 1",
      "Group all: #7, #8",
      "Prompt: 1 sections, 10 bytes",
    ])
  })
  it("says a skipped pass runs no reviewer", () => {
    expect(stageLines(preview({ skipped: true, manifest: { skip: { skipped: true, module: "rebase-carry", reason: "a rebase only" } } }))[0]).toContain("rebase-carry skips this pass: a rebase only")
  })
})
