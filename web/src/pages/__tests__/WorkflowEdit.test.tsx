import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { Link, MemoryRouter, Route, Routes } from "react-router-dom"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { WorkflowEditPage } from "../WorkflowEditPage"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useWorkflow", () => ({
  useWorkflows: () => ({ data: { definitions: [], errors: null, folders: [{ id: "global", label: "Your workflows", path: "/g" }, { id: "project", label: "This project", path: "/p" }] }, refresh: vi.fn() }),
}))
// The editor is CodeMirror in its own chunk; here it is a text box.
vi.mock("../../components/workflow-editor/LazyWorkflowYamlEditor", () => ({
  // Like CodeMirror's keymap, Ctrl+Z and Ctrl+Shift+Z go to the page.
  LazyWorkflowYamlEditor: ({ value, onChange, readOnly, onUndo, onRedo }: { value: string; onChange: (v: string) => void; readOnly?: boolean; onUndo?: () => void; onRedo?: () => void }) =>
    <textarea aria-label="Workflow YAML" value={value} readOnly={readOnly} onChange={event => onChange(event.target.value)}
      onKeyDown={event => { if (event.ctrlKey && event.key.toLowerCase() === "z") (event.shiftKey ? onRedo : onUndo)?.() }} />,
}))
vi.mock("../../components/workflow-graph/LazyWorkflowGraph", () => ({ LazyWorkflowGraph: () => <div>graph</div> }))

const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }))
const fileText = "# kept\nschema_version: 1\nname: review\ntitle: Review\nsteps:\n  - {id: a, title: A, type: agent.run, with: {prompt: hi}}\n"
const badType = { severity: "error", message: "step \"a\" has unsupported type \"agent.nope\"", path: "steps[0].type", line: 6, column: 30, end_line: 6, end_column: 40 }

let puts: { yaml: string; digest: string; confirm_triggers: boolean }[]
let creates: { yaml: string; folder: string }[]
let putReply: (body: { confirm_triggers: boolean }) => Promise<Response>

let fileReply: () => Promise<Response>
let deletes: { digest: string }[]
let deleteReply: () => Promise<Response>

beforeEach(() => {
  localStorage.clear()
  fileReply = () => json({ name: "review", yaml: fileText, path: "/g/review.yaml", folder: "global", digest: "sha256:old", editable: true })
  localStorage.setItem("legato:workflow-editor-mode", "yaml")
  puts = []
  creates = []
  deletes = []
  deleteReply = () => json({ name: "review", removed: "/g/review.yaml", remains: false })
  putReply = () => json({ name: "review", path: "/g/review.yaml", folder: "global", digest: "sha256:new", diagnostics: [] })
  apiFetch.mockReset()
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : {}
    if (path === "/api/workflow-files/check") {
      const bad = String(body.yaml).includes("agent.nope")
      return json({ definition: bad ? null : { name: "review" }, graph: bad ? null : { nodes: [], edges: [] }, diagnostics: bad ? [badType] : [] })
    }
    if (path === "/api/workflows/review/file" && !init?.method) return fileReply()
    if (path === "/api/workflows/review/file" && init?.method === "PUT") { puts.push(body); return putReply(body) }
    if (path === "/api/workflows/review/file" && init?.method === "DELETE") { deletes.push(body); return deleteReply() }
    if (path === "/api/workflow-files" && init?.method === "POST") { creates.push(body); return json({ name: "my-workflow", path: "/p/my-workflow.workflow.yaml", folder: body.folder, digest: "sha256:x", diagnostics: [] }, 201) }
    return json({}, 404)
  })
})
afterEach(cleanup)

function renderAt(path: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}>
    <Routes>
      <Route path="/workflows/new" element={<WorkflowEditPage mode="new" />} />
      <Route path="/workflows/:name/edit" element={<WorkflowEditPage mode="edit" />} />
      <Route path="/workflows/:name" element={<p>workflow page</p>} />
      <Route path="/board" element={<p>board page</p>} />
      <Route path="/workflows" element={<p>workflows list</p>} />
    </Routes>
    <Link to="/board">Board</Link>
  </MemoryRouter></QueryClientProvider>)
}

const editor = () => screen.getByRole("textbox", { name: "Workflow YAML" }) as HTMLTextAreaElement
const type = (text: string) => fireEvent.change(editor(), { target: { value: text } })
// A new workflow starts on the start page: Blank opens the editor.
const blank = async () => { fireEvent.click(await screen.findByRole("button", { name: /^Blank/ })); await screen.findByRole("textbox", { name: "Workflow YAML" }) }

it("creates a new workflow from Blank, in the folder chosen", async () => {
  renderAt("/workflows/new")
  await blank()
  expect(editor().value).toBe("schema_version: 2\nname: new-workflow\ntitle: New workflow\nsteps: []\n")
  const create = screen.getByRole("button", { name: "Create" })
  expect(create).toHaveProperty("disabled", true)
  await waitFor(() => expect(create).toHaveProperty("disabled", false))
  fireEvent.change(screen.getByRole("combobox", { name: "Folder" }), { target: { value: "project" } })
  fireEvent.click(create)
  expect(await screen.findByText("workflow page")).toBeTruthy()
  expect(creates).toEqual([{ yaml: expect.stringContaining("name: new-workflow"), folder: "project", confirm_triggers: false }])
})

it("keeps Save off while the server finds an error, and lists it by line", async () => {
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  type(fileText.replace("agent.run", "agent.nope"))
  const problems = await screen.findByRole("list", { name: "Problems" })
  expect(within(problems).getByText(/unsupported type/).textContent).toContain("6:30")
  expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true)
  type(fileText.replace("Review", "Review it"))
  await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", false))
})

// Upgrade to v2 (LEG-484) puts the server's upgrade of the text in the
// editor as one change, which Undo takes back, and lists what it left to do
// by hand at its line until the text changes.
it("upgrades a version 1 file to version 2 in the editor", async () => {
  const upgraded = fileText.replace("schema_version: 1", "schema_version: 2")
  const left = { severity: "warning", message: "steps.a.outputs.extra: the step has no extra; change this reference by hand", line: 6, column: 3, end_line: 6, end_column: 9 }
  const upgrades: string[] = []
  const reply = apiFetch.getMockImplementation()!
  apiFetch.mockImplementation((baseUrl: string, path: string, init?: RequestInit) => {
    if (path === "/api/workflow-files/upgrade") { upgrades.push(JSON.parse(String(init?.body)).yaml); return json({ yaml: upgraded, changed: true, notes: [left] }) }
    return reply(baseUrl, path, init)
  })
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  const banner = screen.getByRole("region", { name: "Schema version 1" })
  fireEvent.click(within(banner).getByRole("button", { name: "Upgrade to v2" }))
  await waitFor(() => expect(editor().value).toBe(upgraded))
  expect(upgrades).toEqual([fileText])
  expect(screen.queryByRole("region", { name: "Schema version 1" })).toBeNull()
  expect(await screen.findByText(/the step has no extra; change this reference by hand/)).toBeTruthy()
  fireEvent.keyDown(editor(), { key: "z", ctrlKey: true })
  expect(editor().value).toBe(fileText)
  expect(screen.queryByText(/the step has no extra/)).toBeNull()
})

// The deprecated inline review step's warning offers its quick fix in the
// problems: the server's upgrade rewrites it to call review-loop, as one
// change Undo takes back (LEG-599).
it("rewrites the deprecated inline review step from its warning's quick fix", async () => {
  const inline = "schema_version: 2\nname: review\ntitle: Review\nsteps:\n  - id: r\n    title: R\n    type: github.pr.review_passes\n    with: {repo: a/b, pr_number: 1}\n"
  const rewritten = inline.replace("type: github.pr.review_passes\n    with: {repo: a/b, pr_number: 1}", "type: workflow.run\n    with:\n      workflow: review-loop\n      inputs: {repo: a/b, pr_number: 1}")
  const deprecated = { severity: "warning", message: "github.pr.review_passes is deprecated: call the built-in review-loop with workflow.run instead. `legato workflow upgrade <file>` makes the change.", path: "steps[0].type", line: 7, column: 11, end_line: 7, end_column: 34, fix: "upgrade" }
  fileReply = () => json({ name: "review", yaml: inline, path: "/g/review.yaml", folder: "global", digest: "sha256:old", editable: true })
  const upgrades: string[] = []
  const reply = apiFetch.getMockImplementation()!
  apiFetch.mockImplementation((baseUrl: string, path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : {}
    if (path === "/api/workflow-files/check") return json({ definition: { name: "review" }, graph: { nodes: [], edges: [] }, diagnostics: String(body.yaml).includes("review_passes") ? [deprecated] : [] })
    if (path === "/api/workflow-files/upgrade") { upgrades.push(body.yaml); return json({ yaml: rewritten, changed: true, notes: [] }) }
    return reply(baseUrl, path, init)
  })
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(inline))
  const problems = await screen.findByRole("list", { name: "Problems" })
  expect(problems.textContent).toContain("github.pr.review_passes is deprecated")
  fireEvent.click(within(problems).getByRole("button", { name: "Rewrite to call review-loop" }))
  await waitFor(() => expect(editor().value).toBe(rewritten))
  expect(upgrades).toEqual([inline])
  await waitFor(() => expect(screen.queryByText(/github.pr.review_passes is deprecated/)).toBeNull())
  fireEvent.keyDown(editor(), { key: "z", ctrlKey: true })
  expect(editor().value).toBe(inline)
})

it("saves the file's text over the version it opened, and offers a reload when it changed on disk", async () => {
  putReply = () => json({ error: "the file changed", code: "stale", yaml: "# changed on disk\n" + fileText, digest: "sha256:disk" }, 409)
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  const edited = fileText.replace("title: Review", "title: Review it")
  type(edited)
  const save = screen.getByRole("button", { name: "Save" })
  await waitFor(() => expect(save).toHaveProperty("disabled", false))
  fireEvent.click(save)
  const conflict = await screen.findByRole("alertdialog", { name: "The file changed" })
  expect(puts[0]).toEqual({ yaml: edited, digest: "sha256:old", confirm_triggers: false })
  fireEvent.click(within(conflict).getByRole("button", { name: "Reload" }))
  expect(editor().value).toBe("# changed on disk\n" + fileText)
  expect(screen.queryByRole("alertdialog")).toBeNull()
})

it("asks before a save that switches a trigger on", async () => {
  putReply = body => body.confirm_triggers
    ? json({ name: "review", path: "/g/review.yaml", folder: "global", digest: "sha256:new", diagnostics: [] })
    : json({ error: "this save switches on schedule", code: "confirm_triggers", triggers: ["schedule"] }, 409)
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  type(fileText + "on:\n  schedule: {cron: \"0 9 * * *\"}\n")
  const save = screen.getByRole("button", { name: "Save" })
  await waitFor(() => expect(save).toHaveProperty("disabled", false))
  fireEvent.click(save)
  const ask = await screen.findByRole("alertdialog", { name: "Switch on triggers" })
  expect(ask.textContent).toContain("schedule")
  fireEvent.click(within(ask).getByRole("button", { name: "Save and switch on" }))
  await waitFor(() => expect(puts.map(p => p.confirm_triggers)).toEqual([false, true]))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
})

it("keeps unsaved text as a draft when the page is left, and offers it back", async () => {
  const first = renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  type(fileText.replace("title: Review", "title: Kept"))
  first.unmount()
  renderAt("/workflows/review/edit")
  const offer = await screen.findByRole("alertdialog", { name: "Unsaved changes" })
  fireEvent.click(within(offer).getByRole("button", { name: "Restore them" }))
  expect(editor().value).toContain("title: Kept")
})

it("saves a restored draft over the version it was begun at", async () => {
  const kept = fileText.replace("title: Review", "title: Kept")
  localStorage.setItem("legato:workflow-draft::review", JSON.stringify({ text: kept, digest: "sha256:draft" }))
  renderAt("/workflows/review/edit")
  const offer = await screen.findByRole("alertdialog", { name: "Unsaved changes" })
  fireEvent.click(within(offer).getByRole("button", { name: "Restore them" }))
  const save = screen.getByRole("button", { name: "Save" })
  await waitFor(() => expect(save).toHaveProperty("disabled", false))
  fireEvent.click(save)
  await waitFor(() => expect(puts).toEqual([{ yaml: kept, digest: "sha256:draft", confirm_triggers: false }]))
})

it("asks in its own dialog before a link elsewhere in the app takes the page away", async () => {
  const native = vi.spyOn(window, "confirm")
  const clean = renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  fireEvent.click(screen.getByRole("link", { name: "Board" }))
  expect(await screen.findByText("board page")).toBeTruthy()
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(native).not.toHaveBeenCalled()
  clean.unmount()

  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  type(fileText.replace("title: Review", "title: Kept"))
  fireEvent.click(screen.getByRole("link", { name: "Board" }))
  const ask = await screen.findByRole("dialog", { name: "Leave without saving?" })
  expect(ask.textContent).toContain("Your changes are kept in this browser as a draft.")
  fireEvent.click(within(ask).getByRole("button", { name: "Cancel" }))
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull())
  expect(screen.queryByText("board page")).toBeNull()
  fireEvent.click(screen.getByRole("link", { name: "Board" }))
  fireEvent.click(within(await screen.findByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name: "Leave" }))
  expect(await screen.findByText("board page")).toBeTruthy()
  expect(native).not.toHaveBeenCalled()
  native.mockRestore()
})

it("retries a file that could not be read", async () => {
  fileReply = () => json({ error: "the server is restarting" }, 503)
  renderAt("/workflows/review/edit")
  const alert = await screen.findByRole("alert")
  fileReply = () => json({ name: "review", yaml: fileText, path: "/g/review.yaml", folder: "global", digest: "sha256:old", editable: true })
  fireEvent.click(within(alert).getByRole("button", { name: "Retry" }))
  await waitFor(() => expect(editor().value).toBe(fileText))
})

it("keeps a new workflow's draft while offering it, until a choice is made", async () => {
  const first = renderAt("/workflows/new")
  await blank()
  type(editor().value.replace("title: New workflow", "title: Kept"))
  first.unmount()
  const second = renderAt("/workflows/new")
  expect(await screen.findByRole("alertdialog", { name: "Unsaved changes" })).toBeTruthy()
  second.unmount()
  renderAt("/workflows/new")
  const offer = await screen.findByRole("alertdialog", { name: "Unsaved changes" })
  fireEvent.click(within(offer).getByRole("button", { name: "Restore them" }))
  expect(editor().value).toContain("title: Kept")
})

it("undoes typing with the keyboard in the one history, a pause making a new step", async () => {
  let now = 1_000_000
  const clock = vi.spyOn(Date, "now").mockImplementation(() => now)
  try {
    renderAt("/workflows/review/edit")
    await waitFor(() => expect(editor().value).toBe(fileText))
    const one = fileText.replace("title: Review", "title: R")
    const two = fileText.replace("title: Review", "title: Re")
    type(one)
    now += 100
    type(two)
    now += 5_000
    const three = two.replace("prompt: hi", "prompt: hello")
    type(three)
    fireEvent.keyDown(editor(), { key: "z", ctrlKey: true })
    expect(editor().value).toBe(two)
    fireEvent.keyDown(editor(), { key: "z", ctrlKey: true })
    expect(editor().value).toBe(fileText)
    fireEvent.keyDown(editor(), { key: "Z", ctrlKey: true, shiftKey: true })
    expect(editor().value).toBe(two)
  } finally {
    clock.mockRestore()
  }
})

it("stays in the editor after creating a workflow with a paused trigger", async () => {
  renderAt("/workflows/new")
  await blank()
  type(editor().value + "on:\n  schedule:\n    every: daily\n    at: \"09:00\"\n    enabled: false\n")
  const create = screen.getByRole("button", { name: "Create" })
  await waitFor(() => expect(create).toHaveProperty("disabled", false))
  fireEvent.click(create)
  await waitFor(() => expect(creates.length).toBe(1))
  // The editor's route: here it can't read the file the mock never made.
  expect(await screen.findByText(/Could not open the workflow/)).toBeTruthy()
  expect(screen.queryByText("workflow page")).toBeNull()
})

it("keeps the edits over a file changed on disk, then saves them over its new version", async () => {
  let stale = true
  putReply = () => stale
    ? json({ error: "the file changed", code: "stale", yaml: "# changed on disk\n" + fileText, digest: "sha256:disk" }, 409)
    : json({ name: "review", path: "/g/review.yaml", folder: "global", digest: "sha256:new", diagnostics: [] })
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  const edited = fileText.replace("title: Review", "title: Mine")
  type(edited)
  const save = screen.getByRole("button", { name: "Save" })
  await waitFor(() => expect(save).toHaveProperty("disabled", false))
  fireEvent.click(save)
  const conflict = await screen.findByRole("alertdialog", { name: "The file changed" })
  fireEvent.click(within(conflict).getByRole("button", { name: "Keep my edits" }))
  expect(editor().value).toBe(edited)
  stale = false
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(puts.map(p => p.digest)).toEqual(["sha256:old", "sha256:disk"]))
  await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toHaveProperty("disabled", true))
})

it("throws a kept draft away when asked, and offers it no more", async () => {
  const first = renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  type(fileText.replace("title: Review", "title: Kept"))
  first.unmount()
  const second = renderAt("/workflows/review/edit")
  const offer = await screen.findByRole("alertdialog", { name: "Unsaved changes" })
  fireEvent.click(within(offer).getByRole("button", { name: "Throw them away" }))
  expect(screen.queryByRole("alertdialog", { name: "Unsaved changes" })).toBeNull()
  expect(editor().value).toBe(fileText)
  second.unmount()
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  expect(screen.queryByRole("alertdialog", { name: "Unsaved changes" })).toBeNull()
})

it("deletes the file at the version it opened, after asking, and goes to the list", async () => {
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  fireEvent.click(screen.getByRole("button", { name: "Delete" }))
  const ask = screen.getByRole("alertdialog", { name: "Delete the workflow" })
  expect(ask.textContent).toContain("/g/review.yaml")
  fireEvent.click(within(ask).getByRole("button", { name: "Delete" }))
  expect(await screen.findByText("workflows list")).toBeTruthy()
  expect(deletes).toEqual([{ digest: "sha256:old" }])
})

it("says why when the file changed on disk before a delete", async () => {
  deleteReply = () => json({ error: "the file changed", code: "stale" }, 409)
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  fireEvent.click(screen.getByRole("button", { name: "Delete" }))
  fireEvent.click(within(screen.getByRole("alertdialog", { name: "Delete the workflow" })).getByRole("button", { name: "Delete" }))
  expect((await screen.findByRole("alert")).textContent).toContain("reload the page before deleting it")
  expect(screen.queryByRole("alertdialog", { name: "Delete the workflow" })).toBeNull()
})

it("shows a file it can't edit read only, saying why, with no Save or Delete", async () => {
  fileReply = () => json({ name: "review", yaml: fileText, path: "/g/review.yaml", folder: "global", digest: "sha256:old", editable: false, reason: "it is built in" })
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  expect(screen.getByRole("note").textContent).toContain("This workflow can't be edited here: it is built in")
  expect(editor().readOnly).toBe(true)
  expect(screen.queryByRole("button", { name: "Save" })).toBeNull()
  expect(screen.queryByRole("button", { name: "Delete" })).toBeNull()
  expect(screen.queryByRole("region", { name: "Schema version 1" })).toBeNull()
  expect(screen.queryByRole("region", { name: "Navigator" })).toBeNull()
})

it("counts the problems in the header's button", async () => {
  renderAt("/workflows/review/edit")
  await waitFor(() => expect(editor().value).toBe(fileText))
  expect(await screen.findByRole("button", { name: "No problems" })).toBeTruthy()
  type(fileText.replace("agent.run", "agent.nope"))
  expect(await screen.findByRole("button", { name: "1 problem" })).toBeTruthy()
})
