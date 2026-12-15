import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { CodeEvalSettings } from "../settings/CodeEvalSettings"
import type { CodeEvalStatus } from "../../lib/codeeval"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

const root = "/home/me/.local/share/codeeval"
let status: CodeEvalStatus
let posts: string[]
let bodies: string[]

const managed = (): CodeEvalStatus => ({
  state: "managed", mode: "ask", platform: "linux/amd64", root, path: `${root}/0.10.0`, version: "0.10.0",
  latest: "0.11.0", latest_url: "https://github.com/cpave3/code-analyzer/releases/tag/v0.11.0", available: true,
  checked_at: "2026-12-10T06:00:00Z", previous: "0.9.0", can_rollback: true, installing: false,
  parts: [
    { name: "hook", path: "/home/me/.legato/managed-hooks/codeeval", target: `${root}/current/legato-hook`, state: "linked" },
    { name: "plugin", path: "/home/me/.legato/plugins/codeeval", target: `${root}/current/legato-plugin`, state: "linked" },
  ],
})

beforeEach(() => {
  status = managed()
  posts = []
  bodies = []
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if ((init?.method ?? "GET") === "GET") return json(status)
    posts.push(String(url))
    bodies.push(String(init?.body ?? ""))
    if (String(url).endsWith("/install") && status.state === "manual") return json({ error: "CodeEval is installed by hand" }, 409)
    return json(status, String(url).endsWith("/check") || String(url).endsWith("/rollback") ? 200 : 202)
  }))
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("CodeEvalSettings", () => {
  it("shows the installed and latest versions, the mode and the last check, and offers the update and a rollback", async () => {
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect((await screen.findByTestId("codeeval-version")).textContent).toBe("0.10.0")
    expect(screen.getByRole("link", { name: "0.11.0" })).toBeTruthy()
    expect(screen.getByText(/ask: offers a new release in Attention/)).toBeTruthy()
    expect(screen.getAllByText(/follows current/)).toHaveLength(2)

    fireEvent.click(screen.getByRole("button", { name: "Update to 0.11.0" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/install"))
    fireEvent.click(screen.getByRole("button", { name: "Roll back to 0.9.0" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/rollback"))
  })

  it("says where a hand install is and offers to manage it", async () => {
    status = { ...managed(), state: "manual", version: undefined, available: false, can_rollback: false, previous: undefined,
      manual: [`${root}/current → /home/me/Projects/code-evaluator/bin`] }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect(await screen.findByText(/installed by hand, so Legato leaves it alone/)).toBeTruthy()
    expect(screen.getByText(`${root}/current → /home/me/Projects/code-evaluator/bin`)).toBeTruthy()
    expect(screen.queryByRole("button", { name: /Update to/ })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Let Legato manage it" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/manage"))
  })

  it("shows a failed install with its error, and tries that version again", async () => {
    status = { ...managed(), latest: "0.12.0", available: false, error: "CodeEval 0.11.0 failed its check", error_version: "0.11.0" }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect((await screen.findByRole("alert")).textContent).toMatch(/Installing CodeEval 0.11.0 failed.*failed its check/)
    fireEvent.click(screen.getByRole("button", { name: "Update to 0.11.0" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/install"))
    expect(JSON.parse(bodies[0])).toEqual({ version: "0.11.0" })
  })

  it("names no version in a failed install that has none", async () => {
    status = { ...managed(), available: false, error: "403 rate limit exceeded", error_version: "" }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect((await screen.findByRole("alert")).textContent).toBe("Installing CodeEval failed: 403 rate limit exceeded")
  })

  it("shows a failed check as an alert, and Check now asks again", async () => {
    status = { ...managed(), available: false, check_error: "403 rate limit exceeded" }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect((await screen.findByRole("alert")).textContent).toMatch(/The last check failed: 403 rate limit exceeded/)
    fireEvent.click(screen.getByRole("button", { name: "Check now" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/check"))
  })

  it("shows an install the moment it is started, from the answer", async () => {
    status = { ...managed(), state: "missing", version: undefined, previous: undefined, can_rollback: false }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    const install = await screen.findByRole("button", { name: "Install CodeEval 0.11.0" })
    status = { ...status, installing: true }
    fireEvent.click(install)
    expect(await screen.findByRole("button", { name: "Installing…" })).toBeTruthy()
    expect(screen.getByText("CodeEval is not installed on this server.")).toBeTruthy()
  })

  it("offers Unpin for a pinned build", async () => {
    status = { ...managed(), state: "pinned", version: undefined, available: false, can_rollback: false, pinned: "/home/me/dev/dist" }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    expect(await screen.findByText(/Pinned to your own build/)).toBeTruthy()
    expect(screen.getByTestId("codeeval-version").textContent).toBe("your own build")
    fireEvent.click(screen.getByRole("button", { name: "Unpin" }))
    await waitFor(() => expect(posts).toContain("/api/codeeval/unpin"))
  })

  it("says a failed action as Could not", async () => {
    status = { ...managed(), state: "manual", available: false, manual: ["x"] }
    renderWithQueryClient(<CodeEvalSettings baseUrl="" />)
    vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) =>
      (init?.method ?? "GET") === "GET" ? json(status) : json({ error: "CodeEval is being installed already" }, 409)))
    fireEvent.click(await screen.findByRole("button", { name: "Let Legato manage it" }))
    expect((await screen.findByRole("alert")).textContent).toBe("Could not install CodeEval: CodeEval is being installed already")
  })
})
