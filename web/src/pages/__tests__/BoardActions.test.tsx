import { renderWithQueryClient as render } from "../../test/renderWithQueryClient"
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter } from "react-router-dom"
import { AgentSelectionProvider } from "../../hooks/useAgentSelection"
import { BoardPage } from "../Board"
import type { BoardCard, BoardColumn, CardDetail } from "../../lib/board-types"

// What the board's keys open, and what its dialogs and a task's details send.

function card(id: string, title: string, status: string, more: Partial<BoardCard> = {}): BoardCard {
  return {
    id, title, priority: "", issue_type: "", status, provider: "", has_warning: false, agent_active: false, agent_state: "",
    working_seconds: 0, waiting_seconds: 0, error_seconds: 0, workspace_id: null, workspace_name: "", workspace_color: "", ...more,
  }
}

const away = {
  worker_instance_id: "srv-1", worker: "vm-1", handoff_id: "ho-1", worker_task_id: "w-1", purpose: "find-out" as const, kind: "new-branch" as const,
  repo: "acme/widget", branch: "legato/t-9", left_column: "Ready", handed_off_at: "2026-11-05T09:00:00Z", state: "pending" as const,
}

const { mockFetch, addToast, refresh, settings, board, filters } = vi.hoisted(() => ({
  mockFetch: vi.fn(),
  addToast: vi.fn(),
  refresh: vi.fn(),
  settings: { data: {} as Record<string, unknown> },
  board: { columns: [] as BoardColumn[], workers: [] as unknown[] },
  filters: [] as string[],
}))
vi.stubGlobal("fetch", mockFetch)
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => settings }))
vi.mock("../../hooks/useBoard", () => ({
  useBoard: (filter: string) => {
    filters.push(filter)
    return { ...board, workspaces: [{ id: 1, name: "Work", color: "#fff" }], loading: false, error: null, refresh }
  },
}))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast }) }))
vi.mock("../../hooks/useWorkflow", () => ({ useWorkflows: () => ({ data: null, loading: false, error: null }) }))

let detail: Partial<CardDetail>
let answers: Record<string, () => Response | Promise<Response>>
const writeText = vi.fn()
const windowOpen = vi.fn()

const refused = (reason: string) => () => new Response(JSON.stringify({ error: reason }), { status: 409 })

beforeEach(() => {
  for (const spy of [mockFetch, addToast, refresh, writeText, windowOpen]) spy.mockReset()
  localStorage.clear()
  filters.length = 0
  settings.data = { repositories: [], working_dir: "/home/me/legato", worktrees_enabled: true }
  board.workers = []
  board.columns = [
    { name: "Backlog", cards: [card("T-1", "First task", "Backlog"), card("T-2", "Second task", "Backlog"), card("T-3", "Third task", "Backlog", { provider: "jira" })] },
    { name: "Doing", cards: [card("T-4", "Doing task", "Doing")] },
    { name: "Done", cards: [card("T-5", "Old task", "Done")] },
  ]
  detail = {}
  answers = {}
  vi.stubGlobal("open", windowOpen)
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("768px"), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true })
  mockFetch.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const answer = answers[`${init?.method ?? "GET"} ${url}`]
    if (answer) return answer()
    const task = /\/api\/tasks\/(T-\d)(\?format=full)?$/.exec(url)
    if (task && !init?.method) {
      if (task[2]) return new Response(`Full ${task[1]}`)
      const of = board.columns.flatMap((column) => column.cards).find((candidate) => candidate.id === task[1])
      return new Response(JSON.stringify({ ...of, description_md: `Details of ${task[1]}`, local_description_md: "Mine", remote_description_md: "", remote_meta: {}, resumable_agent_kinds: [], pr_meta: null, code_context: null, ...detail }))
    }
    return new Response(JSON.stringify(init?.method ? { status: "ok" } : []))
  })
})
afterEach(cleanup)

function renderBoard() {
  render(<MemoryRouter><AgentSelectionProvider><BoardPage /></AgentSelectionProvider></MemoryRouter>)
}

const press = (key: string) => fireEvent.keyDown(window, { key })
const cursor = () => screen.getByRole("status", { name: "Board cursor" }).textContent
const closed = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())

function sent(method: string) {
  return mockFetch.mock.calls.filter(([, init]) => init?.method === method).map(([url, init]) => [String(url), init?.body ? JSON.parse(String(init.body)) : undefined])
}

const descriptionBox = () => screen.getByRole("textbox", { name: "Description" }) as HTMLTextAreaElement
const titleBox = (dialog: HTMLElement) => within(dialog).getAllByRole("textbox")[0] as HTMLInputElement

// The details of the card under the cursor, open.
async function openDetails(title = "First task") {
  renderBoard()
  press("Enter")
  return screen.findByRole("dialog", { name: title })
}

describe("Moving the cursor", () => {
  it("steps through a column's cards and stops at its ends", () => {
    renderBoard()
    press("k")
    expect(cursor()).toBe("First task, Backlog")
    press("ArrowDown")
    expect(cursor()).toBe("Second task, Backlog")
    press("G")
    expect(cursor()).toBe("Third task, Backlog")
    press("j")
    expect(cursor()).toBe("Third task, Backlog")
    press("ArrowUp")
    expect(cursor()).toBe("Second task, Backlog")
    press("g")
    expect(cursor()).toBe("First task, Backlog")
  })

  it("goes to a column by its number, and to the top of it", () => {
    renderBoard()
    press("G")
    press("2")
    expect(cursor()).toBe("Doing task, Doing")
    press("5")
    expect(cursor()).toBe("Doing task, Doing")
    press("ArrowLeft")
    expect(cursor()).toBe("First task, Backlog")
    press("ArrowRight")
    expect(cursor()).toBe("Doing task, Doing")
  })

  it("keeps to the last card when the board shrinks under it", () => {
    renderBoard()
    press("G")
    board.columns = [{ ...board.columns[0], cards: board.columns[0].cards.slice(0, 2) }, ...board.columns.slice(1)]
    press("z")
    expect(cursor()).toBe("Second task, Backlog")
  })

  it("goes to the last column when its own is gone", () => {
    renderBoard()
    press("3")
    board.columns = board.columns.slice(0, 2)
    press("z")
    expect(cursor()).toBe("Doing task, Doing")
  })

  it("leaves keys with a modifier, and keys typed in a box", () => {
    renderBoard()
    fireEvent.keyDown(window, { key: "j", ctrlKey: true })
    const box = within(screen.getByTestId("board-header")).getByRole("textbox", { name: "Filter cards" })
    fireEvent.keyDown(box, { key: "j" })
    expect(cursor()).toBe("First task, Backlog")
  })

  it("goes through the workspaces with w", () => {
    renderBoard()
    for (const filter of ["unassigned", "1", "all"]) {
      press("w")
      expect(filters.at(-1)).toBe(filter)
    }
  })
})

describe("Keys that open dialogs", () => {
  it.each([
    ["n", "New card"], ["m", "Move T-1"], ["M", "Move T-1"], ["d", "Delete T-1"], ["p", "Link PR"], ["t", /title/i],
    ["X", /Archive/], ["A", "Archived cards"], ["f", "Search cards"], ["i", /Import/], ["?", /Keyboard|shortcuts|keys|Help/i],
  ] as [string, string | RegExp][])("opens with %s, and Escape closes it", async (key, name) => {
    renderBoard()
    press(key)
    expect(screen.getByRole("dialog", { name })).toBeTruthy()
    press("Escape")
    await closed()
  })

  it("opens no title for a provider's task, and nothing to archive without done tasks", () => {
    board.columns = [{ name: "Backlog", cards: [card("T-3", "Third task", "Backlog", { provider: "jira" })] }, { name: "Done", cards: [] }]
    renderBoard()
    press("t")
    press("X")
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("closes the help with ?, and turns any other dialog into it", async () => {
    renderBoard()
    press("d")
    press("?")
    expect(screen.queryByRole("heading", { name: "Delete T-1" })).toBeNull()
    expect(screen.getByRole("dialog")).toBeTruthy()
    press("?")
    await closed()
  })

  it("moves no cursor while a dialog is open", () => {
    renderBoard()
    press("d")
    press("j")
    expect(cursor()).toBe("First task, Backlog")
  })
})

describe("A task away on a worker", () => {
  beforeEach(() => {
    board.workers = [{ instance_id: "srv-1", name: "vm-1", address: "https://vm-1.lan" }]
    board.columns = [{ name: "Ready", cards: [card("T-9", "Find the leak", "Ready", { away })] }, { name: "Doing", cards: [card("T-4", "Doing task", "Doing")] }]
  })
  const notice = "Find the leak is away on vm-1: it can change only there until it comes back"

  it.each(["m", "M", "d", "p", "t", "s"])("is refused %s on the board", (key) => {
    renderBoard()
    press("3")
    expect(cursor()).toContain("Find the leak")
    press(key)
    expect(addToast).toHaveBeenCalledWith(notice, "info")
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it.each(["t", "e", "m", "D", "s"])("is refused %s in its details", async (key) => {
    renderBoard()
    press("3")
    press("Enter")
    await screen.findByRole("dialog", { name: "Find the leak" })
    press(key)
    expect(addToast).toHaveBeenCalledWith(notice, "info")
    expect(screen.getAllByRole("dialog").length).toBe(1)
  })
})

describe("Keys in a task's details", () => {
  it.each([["t", /title/i], ["e", /description/i], ["m", "Move T-1"], ["D", "Delete T-1"]] as [string, string | RegExp][])("opens with %s", async (key, name) => {
    await openDetails()
    press(key)
    expect(screen.getByRole("dialog", { name })).toBeTruthy()
  })

  it("opens no title for a provider's task", async () => {
    board.columns[0].cards = [card("T-3", "Third task", "Backlog", { provider: "jira" })]
    await openDetails("Third task")
    press("t")
    expect(screen.getAllByRole("dialog").length).toBe(1)
  })

  it("copies the description with y and the whole task with Y", async () => {
    await openDetails()
    press("y")
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("Details of T-1"))
    press("Y")
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("Full T-1"))
  })

  it("says why a copy failed", async () => {
    writeText.mockRejectedValue(new Error("clipboard denied"))
    await openDetails()
    press("y")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("clipboard denied", "error"))
    answers["GET /api/tasks/T-1?format=full"] = () => new Response("", { status: 500 })
    press("Y")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("fetchCardFull failed: 500", "error"))
  })

  it("opens the one address it has with o, and asks which when it has two", async () => {
    detail = { remote_meta: { url: "https://jira.example/T-1" }, provider: "jira" }
    await openDetails()
    press("o")
    expect(windowOpen).toHaveBeenCalledWith("https://jira.example/T-1", "_blank")
  })

  it("asks which of two addresses to open", async () => {
    detail = { remote_meta: { url: "https://jira.example/T-1" }, provider: "jira", pr_meta: { pr_url: "https://github.example/1" } as CardDetail["pr_meta"] }
    await openDetails()
    press("o")
    expect(windowOpen).not.toHaveBeenCalled()
    press("g")
    expect(windowOpen).toHaveBeenCalledWith("https://github.example/1", "_blank")
    await waitFor(() => expect(screen.getAllByRole("dialog").length).toBe(1))
  })

  it("leaves the board's own keys alone", async () => {
    await openDetails()
    press("j")
    press("n")
    expect(cursor()).toBe("First task, Backlog")
    expect(screen.getAllByRole("dialog").length).toBe(1)
  })

  it("says a task's details could not be read, and opens none", async () => {
    answers["GET /api/tasks/T-1"] = () => new Response("", { status: 500 })
    renderBoard()
    press("Enter")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("fetchCard failed: 500", "error"))
    expect(screen.queryByRole("dialog")).toBeNull()
  })
})

describe("A new card's workspace default", () => {
  const workspaceValue = () => (screen.getByRole("combobox", { name: "Workspace" }) as HTMLSelectElement).value

  it("defaults to the configured default in All", () => {
    settings.data.default_workspace_id = 1
    renderBoard()
    press("n")
    expect(workspaceValue()).toBe("1")
  })

  it("defaults to the selected project over a conflicting global default", () => {
    settings.data.default_workspace_id = 99
    renderBoard()
    press("w") // unassigned
    press("w") // workspace 1
    press("n")
    expect(workspaceValue()).toBe("1")
  })

  it("uses an explicit null for Unassigned", () => {
    settings.data.default_workspace_id = 1
    renderBoard()
    press("w") // unassigned
    press("n")
    expect(workspaceValue()).toBe("")
  })
})

describe("Buttons in a task's details", () => {
  it("copies the description and the whole task, saying so", async () => {
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Copy description" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Description copied", "success"))
    fireEvent.click(screen.getByRole("button", { name: "Copy full task" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Full task context copied", "success"))
    expect(writeText.mock.calls).toEqual([["Details of T-1"], ["Full T-1"]])
  })

  it("says why a copy failed", async () => {
    writeText.mockRejectedValue(new Error("clipboard denied"))
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Copy description" }))
    fireEvent.click(screen.getByRole("button", { name: "Copy full task" }))
    await waitFor(() => expect(addToast.mock.calls).toEqual([["clipboard denied", "error"], ["clipboard denied", "error"]]))
  })

  it("opens its address, or asks which", async () => {
    detail = { pr_meta: { pr_url: "https://github.example/1" } as CardDetail["pr_meta"] }
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Open in browser" }))
    expect(windowOpen).toHaveBeenCalledWith("https://github.example/1", "_blank")
  })

  it("asks which of two addresses to open", async () => {
    detail = { remote_meta: { url: "https://jira.example/T-1" }, provider: "jira", pr_meta: { pr_url: "https://github.example/1" } as CardDetail["pr_meta"] }
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Open in browser" }))
    expect(windowOpen).not.toHaveBeenCalled()
    press("j")
    expect(windowOpen).toHaveBeenCalledWith("https://jira.example/T-1", "_blank")
  })

  it.each([["Refresh pull request", "refresh-pr", "PR refreshed"], ["Rediscover pull request", "rediscover-pr", "PR rediscovered"]])("%s asks the server, reads the task again, and says why it could not", async (button, route, said) => {
    detail = {
      pr_meta: { pr_number: 7, pr_url: "https://github.example/7", state: "OPEN", repo: "acme/app", branch: "b" } as CardDetail["pr_meta"],
      pull_requests: [{ pr_number: 7, pr_url: "https://github.example/7", state: "OPEN", repo: "acme/app", branch: "b" }] as CardDetail["pull_requests"],
      code_context: { repo: "acme/app", branch: "b" } as CardDetail["code_context"],
    }
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: button }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith(said, "success"))
    expect(sent("POST")).toContainEqual([`/api/tasks/T-1/${route}`, undefined])
    expect(refresh).toHaveBeenCalledTimes(1)
    answers[`POST /api/tasks/T-1/${route}`] = () => new Response("GitHub is down", { status: 502 })
    fireEvent.click(screen.getByRole("button", { name: button }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("GitHub is down", "error"))
    expect(refresh).toHaveBeenCalledTimes(1)
  })

  it("cancels its swarm, and closes the details", async () => {
    detail = { swarm_working_dir: "/tmp/swarm" }
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Cancel swarm" }))
    expect(screen.getByRole("dialog", { name: "Cancel swarm for First task?" })).toBeTruthy()
    press("y")
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Swarm cancelled", "success"))
    await closed()
    expect(refresh).toHaveBeenCalled()
  })

  it("creates a worktree from the folder of the settings, then reads the task again", async () => {
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Create worktree" }))
    const dialog = screen.getByRole("dialog", { name: "Create worktree" })
    expect((within(dialog).getByLabelText("Primary directory") as HTMLInputElement).value).toBe("/home/me/legato")
    expect((within(dialog).getByLabelText("Branch") as HTMLInputElement).value).toBe("t-1")
    fireEvent.submit(within(dialog).getByLabelText("Branch").closest("form")!)
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Worktree created", "success"))
    expect(refresh).toHaveBeenCalled()
  })

  it("links a pull request, and reads the task again", async () => {
    answers["GET /api/repo/detect"] = () => new Response(JSON.stringify({ owner: "acme", repo: "app" }))
    await openDetails()
    fireEvent.click(screen.getByRole("button", { name: "Link pull request" }))
    const dialog = screen.getByRole("dialog", { name: "Link PR" })
    await waitFor(() => expect((within(dialog).getByLabelText("Repository") as HTMLInputElement).value).toBe("acme/app"))
    const preview = mockFetch.getMockImplementation()!
    mockFetch.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => String(input).includes("pr-preview")
      ? new Response(JSON.stringify({ number: 7, state: "OPEN", is_draft: false, title: "x", check_status: "", review_decision: "", comment_count: 0 }))
      : preview(input, init))
    fireEvent.change(within(dialog).getByLabelText("PR #"), { target: { value: "7" } })
    fireEvent.click(within(dialog).getByRole("button", { name: /fetch/i }))
    const reads = () => mockFetch.mock.calls.filter(([url, init]) => String(url) === "/api/tasks/T-1" && !init?.method).length
    const before = reads()
    fireEvent.click(await within(dialog).findByRole("button", { name: /link/i }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Pull request linked", "success"))
    await waitFor(() => expect(reads()).toBe(before + 1))
  })
})

describe("Changing tasks", () => {
  it("creates a task in the column under the cursor", async () => {
    renderBoard()
    press("2")
    press("n")
    const dialog = screen.getByRole("dialog")
    fireEvent.change(titleBox(dialog), { target: { value: "New one" } })
    fireEvent.submit(titleBox(dialog).closest("form")!)
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Task created", "success"))
    expect(sent("POST")[0]).toEqual(["/api/tasks", expect.objectContaining({ title: "New one", column: "Doing" })])
    await closed()
    expect(refresh).toHaveBeenCalled()
  })

  it("keeps the new task's dialog when it could not be created", async () => {
    answers["POST /api/tasks"] = refused("no")
    renderBoard()
    press("n")
    const dialog = screen.getByRole("dialog")
    fireEvent.change(titleBox(dialog), { target: { value: "New one" } })
    fireEvent.submit(titleBox(dialog).closest("form")!)
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("createTask failed: 409", "error"))
    expect(screen.getByRole("dialog")).toBeTruthy()
    expect(refresh).not.toHaveBeenCalled()
  })

  it("moves the card, and the cursor with it once the board shows it there", async () => {
    renderBoard()
    press("m")
    const moved = board.columns
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Doing" }))
    refresh.mockImplementation(() => {
      board.columns = [{ ...moved[0], cards: moved[0].cards.slice(1) }, { name: "Doing", cards: [...moved[1].cards, card("T-1", "First task", "Doing")] }, moved[2]]
    })
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Moved task to Doing", "success"))
    expect(sent("PATCH")).toEqual([["/api/tasks/T-1", { column: "Doing" }]])
    await closed()
    await waitFor(() => expect(cursor()).toBe("First task, Doing"))
  })

  it("asks for what a workflow the move started needs", async () => {
    answers["PATCH /api/tasks/T-1"] = () => new Response(JSON.stringify({ status: "ok", triggers: [{ id: "tr-1", workflow_name: "triage", status: "waiting_confirmation", missing_inputs_json: "[]" }] }))
    renderBoard()
    press("m")
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Doing" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Moved task to Doing", "success"))
    expect(screen.getByRole("dialog").textContent).toContain("triage")
  })

  it("keeps the move open, in the server's words, when it is refused", async () => {
    answers["PATCH /api/tasks/T-1"] = refused("Doing is full")
    renderBoard()
    press("m")
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Doing" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Doing is full", "error"))
    expect(screen.getByRole("dialog", { name: "Move T-1" })).toBeTruthy()
  })

  it("sends one move while another is pending", async () => {
    let answer: (response: Response) => void = () => {}
    answers["PATCH /api/tasks/T-1"] = () => new Promise((resolve) => { answer = resolve })
    renderBoard()
    press("m")
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Doing" }))
    await waitFor(() => expect(sent("PATCH").length).toBe(1))
    press("x")
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Done" }))
    expect(sent("PATCH").length).toBe(1)
    answer(new Response(JSON.stringify({ status: "ok" })))
    await closed()
  })

  it("deletes the task whose details are open, and closes them", async () => {
    await openDetails()
    press("D")
    fireEvent.click(screen.getByRole("button", { name: "Delete card" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Task deleted", "success"))
    expect(sent("DELETE")).toEqual([["/api/tasks/T-1", undefined]])
    await closed()
  })

  it("says why a delete was refused, and keeps the dialog", async () => {
    answers["DELETE /api/tasks/T-1"] = refused("its main holds it")
    renderBoard()
    press("d")
    fireEvent.click(screen.getByRole("button", { name: "Delete card" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("its main holds it", "error"))
    expect(screen.getByRole("heading", { name: "Delete T-1" })).toBeTruthy()
  })

  it("archives the done tasks, and says why it could not", async () => {
    answers["POST /api/board/archive-done"] = refused("no")
    renderBoard()
    press("X")
    fireEvent.click(screen.getByRole("button", { name: "Archive" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("archiveDone failed: 409", "error"))
    delete answers["POST /api/board/archive-done"]
    fireEvent.click(screen.getByRole("button", { name: "Archive" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Done tasks archived", "success"))
    await closed()
  })

  it("restores an archived task", async () => {
    answers["GET /api/tasks/archived"] = () => new Response(JSON.stringify([card("T-8", "Gone task", "Done")]))
    renderBoard()
    press("A")
    fireEvent.click(await screen.findByRole("button", { name: "Restore" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Task restored", "success"))
    expect(refresh).toHaveBeenCalled()
  })

  it("shows a new title in the details at once", async () => {
    await openDetails()
    press("t")
    fireEvent.change(screen.getByDisplayValue("First task"), { target: { value: "Renamed" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Task title updated", "success"))
    expect(sent("PATCH")).toEqual([["/api/tasks/T-1", { title: "Renamed" }]])
    expect(await screen.findByRole("dialog", { name: "Renamed" })).toBeTruthy()
  })

  it("keeps the old title and the box when it is refused", async () => {
    answers["PATCH /api/tasks/T-1"] = refused("too long")
    await openDetails()
    press("t")
    fireEvent.change(screen.getByDisplayValue("First task"), { target: { value: "Renamed" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("too long", "error"))
    expect(screen.getByDisplayValue("Renamed")).toBeTruthy()
    expect(screen.getByText("First task", { selector: "#task-detail-title, #task-detail-title *" })).toBeTruthy()
  })

  it("reads a new description back from the server", async () => {
    await openDetails()
    press("e")
    const box = descriptionBox()
    expect(box.value).toBe("Mine")
    fireEvent.change(box, { target: { value: "Changed" } })
    detail = { description_md: "Changed as saved" }
    fireEvent.submit(box.closest("form")!)
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("Task description updated", "success"))
    expect(sent("PATCH")).toEqual([["/api/tasks/T-1", { description: "Changed" }]])
    expect(await screen.findByText("Changed as saved")).toBeTruthy()
  })

  it("says why a description was refused", async () => {
    answers["PATCH /api/tasks/T-1"] = refused("read only")
    await openDetails()
    press("e")
    fireEvent.submit(descriptionBox().closest("form")!)
    await waitFor(() => expect(addToast).toHaveBeenCalledWith("read only", "error"))
    expect(descriptionBox()).toBeTruthy()
  })
})

describe("Opening what a card names", () => {
  it("opens the pressed card's ticket, and the worker of an away one", () => {
    board.workers = [{ instance_id: "srv-1", name: "vm-1", address: "https://vm-1.lan" }]
    board.columns = [{ name: "Ready", cards: [card("T-9", "Find the leak", "Ready", { away: { ...away, url: "https://vm-1.lan/board?task=w-1" } })] }]
    renderBoard()
    fireEvent.contextMenu(screen.getAllByText("Find the leak")[0].closest("[data-card], [data-away-row], li, div")!)
    const item = screen.queryByRole("menuitem", { name: /Open on/ })
    if (!item) throw new Error(screen.queryAllByRole("menuitem").map((entry) => entry.textContent).join(", "))
    fireEvent.click(item)
    expect(windowOpen).toHaveBeenCalledWith("https://vm-1.lan/board?task=w-1", "_blank", "noopener")
  })
})
