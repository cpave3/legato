import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { CloneHookDetails, CloneHookSection } from "../CloneHookSection"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato" }) }))

const fetchMock = vi.fn()
const record = {
  state: "files_skipped", event: "create", exit_code: 0, started_at: "2026-12-04T03:00:00Z", duration_ms: 1200,
  placed: [".env.local", "apps/web/.env.local"], skipped: [{ name: "notes.txt", why: "git would track it" }],
}

function answer(body: object | string, status = 200) {
  const text = typeof body === "string" ? body : JSON.stringify(body)
  const type = typeof body === "string" ? "text/plain" : "application/json"
  fetchMock.mockImplementationOnce(() => Promise.resolve(new Response(text, { status, headers: { "Content-Type": type } })))
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal("fetch", fetchMock)
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("CloneHookSection", () => {
  it("names the files the hook gave and those it could not", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: true, on_failure: "warn", record, has_log: true })
    render(<CloneHookSection clone={{ id: 3 }} />)

    expect(await screen.findByText("apps/web/.env.local")).toBeTruthy()
    expect(screen.getByLabelText("Not placed").textContent).toContain("notes.txt: git would track it")
    expect(screen.getByLabelText("Last run").textContent).toContain("Some files could not go into the clone")
  })

  it("says how a failed hook ended", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: true, on_failure: "refuse", has_log: true,
      record: { state: "failed", event: "create", exit_code: 4, started_at: "2026-12-04T03:00:00Z", duration_ms: 300 } })
    render(<CloneHookSection clone={{ id: 3 }} />)
    expect((await screen.findByLabelText("Last run")).textContent).toContain("Failed with exit 4")
  })

  it("runs the hook again and says whose agent was told", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: true, has_log: false })
    render(<CloneHookSection clone={{ id: 3 }} />)
    const button = await screen.findByRole("button", { name: "Run hook" })

    answer({ clone_id: 3, repo: "acme/widget", configured: true, has_log: true, record: { ...record, state: "ok", event: "again", skipped: [] }, told: ["TASK-1"] })
    fireEvent.click(button)

    expect(await screen.findByText(".env.local")).toBeTruthy()
    expect(screen.getByRole("status").textContent).toBe("Told TASK-1 which files changed.")
    expect(fetchMock.mock.lastCall?.[0]).toContain("/api/job-clones/3/hook")
    expect(fetchMock.mock.lastCall?.[1]).toMatchObject({ method: "POST" })
    expect(screen.getByRole("button", { name: "Run hook again" })).toBeTruthy()
  })

  it("shows the hook's output only when asked", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: true, has_log: true, record: { ...record, state: "ok", skipped: [] } })
    render(<CloneHookSection clone={{ id: 3 }} />)
    const show = await screen.findByRole("button", { name: "Show output" })
    expect(screen.queryByText(/fetched secret/)).toBeNull()

    answer("fetched secret\n")
    fireEvent.click(show)

    expect((await screen.findByLabelText("Hook output")).textContent).toContain("fetched secret")
    expect(fetchMock.mock.lastCall?.[0]).toContain("/api/job-clones/3/hook/log")
  })

  it("says why it could not run it", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: true, has_log: false })
    render(<CloneHookSection clone={{ id: 3 }} />)
    const button = await screen.findByRole("button", { name: "Run hook" })

    answer({ error: "this repository has no clone hook" }, 409)
    fireEvent.click(button)

    expect((await screen.findByRole("alert")).textContent).toContain("no clone hook")
  })

  it("is not there for an agent in no clone", () => {
    const { container } = render(<CloneHookSection />)
    expect(container.textContent).toBe("")
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it("is not there for a repository with no hook that never ran one", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: false, has_log: false })
    const { container } = render(<CloneHookSection clone={{ id: 3 }} />)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(container.textContent).toBe("")
  })

  it("still names what a hook gave once its repository's hook is gone, without offering to run it", async () => {
    answer({ clone_id: 3, repo: "acme/widget", configured: false, has_log: true, record: { ...record, state: "ok", skipped: [] } })
    render(<CloneHookSection clone={{ id: 3 }} />)
    expect(await screen.findByText(".env.local")).toBeTruthy()
    expect(screen.queryByRole("button", { name: /Run hook/ })).toBeNull()
  })
})

describe("CloneHookDetails", () => {
  it("reads a clone's hook only once opened", async () => {
    const { container } = render(<CloneHookDetails clone={{ id: 3 }} />)
    expect(fetchMock).not.toHaveBeenCalled()

    answer({ clone_id: 3, repo: "acme/widget", configured: false, has_log: false })
    const details = container.querySelector("details")!
    details.open = true
    fireEvent(details, new Event("toggle"))

    expect(await screen.findByText(/No clone hook is set for this repository/)).toBeTruthy()
    expect(fetchMock.mock.lastCall?.[0]).toContain("/api/job-clones/3/hook")
  })
})
