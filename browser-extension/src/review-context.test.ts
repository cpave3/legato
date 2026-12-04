import { describe, expect, it } from "vitest"
import { parseGitHubPullRequestUrl } from "./review-context"

describe("parseGitHubPullRequestUrl", () => {
  it("extracts canonical context only from positive-number GitHub PR URLs", () => {
    expect(parseGitHubPullRequestUrl("https://github.com/Owner/Repo/pull/123/files")).toEqual({ repository: "Owner/Repo", pullRequestNumber: 123 })
    expect(parseGitHubPullRequestUrl("https://github.com/Owner/Repo/issues/123")).toBeNull()
    expect(parseGitHubPullRequestUrl("https://github.com/Owner/Repo/pull/0")).toBeNull()
    expect(parseGitHubPullRequestUrl("https://example.com/Owner/Repo/pull/1")).toBeNull()
  })
})
