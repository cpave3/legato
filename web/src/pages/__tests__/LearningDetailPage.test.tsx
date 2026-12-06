import "@testing-library/jest-dom/vitest"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { LearningDetailPage } from "../LearningDetailPage"

const server = vi.hoisted(() => ({ baseUrl: "" }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => server }))

const learning = { id: "learn-1", scope: "user", kind: "preference", claim: "Prefer table tests", rationale: "They are clear", status: "candidate", confidence: 0.8, revision: 3, tags: [] as string[], prompt_enabled: false, prompt_decided: false, created_at: "2026-01-01", updated_at: "2026-01-02" }
type LearningFixture = typeof learning & { project_key?: string; category?: string }

function response(body: unknown, status = 200) {
  return Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }))
}
function view(overrides: Partial<LearningFixture> = {}, rest: Record<string, unknown> = {}) {
  return { learning: { ...learning, ...overrides }, evidence: [], incorporations: [], ...rest }
}
function renderPage() {
  return render(<MemoryRouter initialEntries={["/learning/learn-1"]}><Routes><Route path="/learning/:learningId" element={<LearningDetailPage />} /></Routes></MemoryRouter>)
}
function stubFetch(...bodies: unknown[]) {
  const fetchMock = vi.fn()
  for (const body of bodies) fetchMock.mockImplementationOnce(() => response(body))
  fetchMock.mockImplementation(() => response(bodies[bodies.length - 1]))
  vi.stubGlobal("fetch", fetchMock)
  return fetchMock
}

describe("LearningDetailPage", () => {
  beforeEach(() => { server.baseUrl = "" })
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })

  it("shows a loading state before the first answer", async () => {
    let finish!: (value: Response) => void
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>(resolve => { finish = resolve })))
    renderPage()
    expect(screen.getByRole("status")).toHaveAttribute("aria-label", "Loading the learning…")
    await act(async () => { finish(await response(view())) })
    expect(await screen.findByLabelText("Claim")).toBeInTheDocument()
  })

  it("shows a failed first load with a way back and a retry", async () => {
    vi.stubGlobal("fetch", vi.fn(() => response({ error: "Learning not found" }, 404)))
    renderPage()
    expect(await screen.findByRole("alert")).toHaveTextContent("Learning not found")
    expect(screen.getByRole("heading", { level: 1, name: "Learning" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "All learnings" })).toHaveAttribute("href", "/learning")
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument()
    expect(screen.queryByLabelText("Claim")).not.toBeInTheDocument()
  })

  it("draws a candidate with its chips, claim, rationale and decisions", async () => {
    stubFetch(view())
    renderPage()
    expect(await screen.findByRole("heading", { level: 2, name: "Prefer table tests" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "All learnings" })).toHaveAttribute("href", "/learning")
    expect(screen.getByRole("heading", { level: 1, name: "Learning" })).toBeInTheDocument()
    expect(screen.getByRole("heading", { level: 2, name: "Prefer table tests" }).closest("[data-page-column]")).toHaveAttribute("data-page-column", "reading")
    expect(screen.getByText("candidate")).toBeInTheDocument()
    expect(screen.getByText("preference")).toBeInTheDocument()
    expect(screen.getByText("Revision 3")).toBeInTheDocument()
    expect(screen.getByText("They are clear", { selector: "p" })).toBeInTheDocument()
    expect(screen.queryByText(/^Project:/)).not.toBeInTheDocument()
    expect(screen.getByText("Edits will submit revision 3.")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Save edit" })).toBeEnabled()
    expect(screen.getByRole("button", { name: "Accept" })).toBeEnabled()
    expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled()
    expect(screen.queryByRole("switch")).not.toBeInTheDocument()
    expect(screen.queryByLabelText("Project key")).not.toBeInTheDocument()
    expect(screen.getByText("No evidence linked.")).toBeInTheDocument()
    expect(screen.getByText("No incorporations yet.")).toBeInTheDocument()
  })

  it("reads a view without incorporations as none", async () => {
    stubFetch({ learning, evidence: [] })
    renderPage()
    expect(await screen.findByText("No incorporations yet.")).toBeInTheDocument()
  })

  it("rejects a candidate with its revision and then allows no edit", async () => {
    const fetchMock = stubFetch(view(), view({ status: "rejected", revision: 4 }))
    renderPage()
    fireEvent.click(await screen.findByRole("button", { name: "Reject" }))
    await screen.findByText("rejected")
    expect(fetchMock.mock.calls[1][0]).toBe("/api/learnings/learn-1/reject")
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ revision: 3 })
    expect(screen.getByRole("button", { name: "Save edit" })).toBeDisabled()
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument()
  })

  it("shows and submits a project learning's key", async () => {
    const project = view({ scope: "project", project_key: "github.com/acme/app", category: "testing", tags: ["go", "tests"] })
    const fetchMock = stubFetch(project, project)
    renderPage()
    expect(await screen.findByText("Project: github.com/acme/app")).toBeInTheDocument()
    expect(screen.getByLabelText("Project key")).toHaveValue("github.com/acme/app")
    expect(screen.getByLabelText("Category")).toHaveValue("testing")
    expect(screen.getByLabelText("Tags")).toHaveValue("go, tests")
    fireEvent.change(screen.getByLabelText("Tags"), { target: { value: " go , ,tables " } })
    fireEvent.click(screen.getByRole("button", { name: "Save edit" }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toEqual({ revision: 3, claim: "Prefer table tests", rationale: "They are clear", scope: "project", project_key: "github.com/acme/app", category: "testing", tags: ["go", "tables"] })
  })

  it("drops the project key when the scope is changed to user", async () => {
    const project = view({ scope: "project", project_key: "github.com/acme/app" })
    const fetchMock = stubFetch(project, project)
    renderPage()
    fireEvent.change(await screen.findByLabelText("Edit scope"), { target: { value: "user" } })
    expect(screen.queryByLabelText("Project key")).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Save edit" }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    expect(JSON.parse(fetchMock.mock.calls[1][1].body)).toMatchObject({ scope: "user", project_key: "" })
  })

  it.each([
    { status: "validated", scope: "user", project_key: undefined, text: "Applies to new agents in every repository." },
    { status: "incorporated", scope: "project", project_key: "github.com/acme/app", text: "Applies only when the task resolves to github.com/acme/app." },
  ])("offers prompt activation for a $status $scope learning", async ({ status, scope, project_key, text }) => {
    stubFetch(view({ status, scope, project_key }))
    renderPage()
    const toggle = await screen.findByRole("switch", { name: "Disabled" })
    expect(toggle).toHaveAttribute("aria-checked", "false")
    expect(screen.getByText(text, { exact: false })).toHaveTextContent("Existing sessions are unchanged.")
    expect(screen.getByText("Newly accepted learnings start disabled. Choose whether to enable this one.")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument()
  })

  it("shows a decided, enabled prompt without the reminder", async () => {
    stubFetch(view({ status: "validated", prompt_enabled: true, prompt_decided: true }))
    renderPage()
    expect(await screen.findByRole("switch", { name: "Enabled" })).toHaveAttribute("aria-checked", "true")
    expect(screen.queryByText(/Newly accepted learnings/)).not.toBeInTheDocument()
  })

  it.each(["action_proposed", "stale"])("offers no prompt activation or decisions for a %s learning", async status => {
    stubFetch(view({ status }))
    renderPage()
    expect(await screen.findByText(status)).toBeInTheDocument()
    expect(screen.queryByRole("switch")).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Save edit" })).toBeEnabled()
  })

  it("lists evidence and incorporations with what each has", async () => {
    stubFetch(view({}, {
      evidence: [
        { id: "ev-1", source_kind: "reflection", source_ref: "req-1", content: "Saw a flaky table", content_digest: "sha256:abc", author: "agent", task_id: "task-9", created_at: "2026-01-01" },
        { id: "ev-2", source_kind: "explicit", source_ref: "settings", content: "Said so", content_digest: "sha256:def", author: "user", created_at: "2026-01-01" },
      ],
      incorporations: [
        { id: "inc-1", destination: "docs", target: "README.md", action: "update", status: "verified", revision: 2, references_json: "[]", verification_result: "Still present", created_at: "2026-01-01", updated_at: "2026-01-02" },
        { id: "inc-2", destination: "prompt_profile", target: "profile", status: "proposed", revision: 1, references_json: "[]", created_at: "2026-01-01", updated_at: "2026-01-02" },
        { id: "inc-3", destination: "wiki", status: "failed", revision: 1, references_json: "[]", created_at: "2026-01-01", updated_at: "2026-01-02" },
      ],
    }))
    renderPage()
    const first = (await screen.findByText("Saw a flaky table")).closest("li")!
    expect(within(first).getByText("reflection · req-1")).toBeInTheDocument()
    expect(within(first).getByText("agent")).toBeInTheDocument()
    expect(within(first).getByText("task-9")).toBeInTheDocument()
    expect(within(first).getByText("sha256:abc")).toBeInTheDocument()
    const second = screen.getByText("Said so").closest("li")!
    expect(within(second).queryByText(/Task:/)).not.toBeInTheDocument()
    const docs = screen.getByText("docs").closest("li")!
    expect(within(docs).getByText("verified")).toBeInTheDocument()
    expect(within(docs).getByText("update · README.md")).toBeInTheDocument()
    expect(within(docs).getByText("Verification: Still present")).toBeInTheDocument()
    const profile = screen.getByText("prompt_profile").closest("li")!
    expect(within(profile).getByText("profile")).toBeInTheDocument()
    expect(within(profile).queryByText(/Verification:/)).not.toBeInTheDocument()
    const wiki = screen.getByText("wiki").closest("li")!
    expect(wiki.querySelectorAll("p")).toHaveLength(0)
  })

  it("names the latest category and tags when a refresh moves the revision under a draft", async () => {
    stubFetch(view(), view({ revision: 4, category: "testing", tags: ["go", "tables"] }))
    renderPage()
    fireEvent.change(await screen.findByLabelText("Claim"), { target: { value: "My draft" } })
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Your draft uses revision 3. The latest is revision 4.")
    expect(alert).toHaveTextContent("Latest category: testing")
    expect(alert).toHaveTextContent("Latest tags: go, tables")
    expect(screen.getByRole("button", { name: "Accept" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "Reject" })).toBeDisabled()
  })

  it("names no category or tags as None in the conflict", async () => {
    stubFetch(view(), view({ revision: 4 }))
    renderPage()
    fireEvent.change(await screen.findByLabelText("Claim"), { target: { value: "My draft" } })
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Latest category: None")
    expect(alert).toHaveTextContent("Latest tags: None")
  })

  it("says Refreshing while a refresh is under way", async () => {
    let finish!: (value: Response) => void
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => response(view()))
      .mockImplementationOnce(() => new Promise<Response>(resolve => { finish = resolve }))
    vi.stubGlobal("fetch", fetchMock)
    renderPage()
    fireEvent.click(await screen.findByRole("button", { name: "Refresh" }))
    expect(screen.getByRole("button", { name: "Refreshing…" })).toBeDisabled()
    expect(screen.getByLabelText("Claim")).toBeDisabled()
    await act(async () => { finish(await response(view())) })
    expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled()
  })

  it("asks for a refresh after a failed prompt change", async () => {
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => response(view({ status: "validated" })))
      .mockImplementationOnce(() => response({ error: "revision conflict" }, 409))
    vi.stubGlobal("fetch", fetchMock)
    renderPage()
    fireEvent.click(await screen.findByRole("switch"))
    expect(await screen.findByRole("alert")).toHaveTextContent("revision conflict Refresh latest before trying again.")
    expect(screen.getByRole("switch")).toBeDisabled()
    expect(screen.getByRole("button", { name: "Refresh latest" })).toBeEnabled()
  })
})
