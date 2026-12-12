import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import { ReviewScopeBody } from "../ReviewScopePreview"

// The scope preview's preset picker (LEG-1078, f-a0eb5d6f): a preset list
// that fails to load is said, not dropped.

const { fetchScope, listPresets } = vi.hoisted(() => ({ fetchScope: vi.fn(), listPresets: vi.fn() }))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../lib/reviewScope", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/reviewScope")>()), fetchReviewScope: fetchScope }))
vi.mock("../../lib/reviewPresets", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/reviewPresets")>()), listReviewPresets: listPresets }))

describe("ReviewScopeBody", () => {
  beforeEach(() => {
    cleanup()
    fetchScope.mockReset()
    listPresets.mockReset()
    fetchScope.mockResolvedValue({ repo: "acme/widget", pass: 1, prs: [], preset: "legato-v1", preset_digest: "sha256:0123456789abcdef", manifest: {}, prompt: "# Review pass 1" })
  })

  it("says when the presets could not be listed, and still previews under the default", async () => {
    listPresets.mockRejectedValue(new Error("the server answered 500"))
    const client = createQueryClient()
    client.setDefaultOptions({ queries: { retry: false } })
    render(<QueryClientProvider client={client}><ReviewScopeBody target={{ kind: "pr", repo: "acme/widget", pr: 12 }} /></QueryClientProvider>)
    expect((await screen.findByRole("alert")).textContent).toContain("Could not list the review presets: the server answered 500")
    expect((await screen.findByRole("region", { name: "Prompt" })).textContent).toContain("# Review pass 1")
  })
})
