import { QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import type { SessionDetail, SessionEntry } from "../../lib/sessionHistory"
import { SessionHistoryPage } from "../SessionHistoryPage"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "", activeServerName: "Local" }) }))

const ended: SessionEntry = {
  id: 7, agent_kind: "claude-code", provider_session_id: "conv-1", task_id: "bk50d3h5", task_title: "scn testing gh app",
  task_exists: true, task_archived: false, slot: "main", ephemeral: false, reeve: false, cwd: "/home/me/scn",
  repo: "acme/scn", branch: "gh-app", state: "ended", end_reason: "dismissed",
  first_message: "set up the <b>GitHub</b> app", last_message: "The app is installed.",
  first_seen_at: "2026-11-20T10:00:00Z", last_seen_at: "2026-11-20T12:00:00Z", run_count: 2,
  source: "recorded", transcript_state: "unknown", restorable: true, can_start_fresh: false,
}
const recovered: SessionEntry = { ...ended, id: 8, task_id: "t-2", task_title: "Older work", source: "recovered", first_message: "", last_message: "" }
const detail: SessionDetail = { ...ended, runs: [{ execution_id: "ex-1", started_at: "2026-11-20T10:00:00Z", ended_at: "2026-11-20T12:00:00Z", end_reason: "dismissed", sandboxed: true, resources: [] }] }

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

function Where() {
  const location = useLocation()
  return <p data-testid="where">{location.pathname + location.search}</p>
}

function page(path = "/agents/history") {
  return render(<QueryClientProvider client={createQueryClient()}>
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/agents/history" element={<SessionHistoryPage />} />
        <Route path="/agents" element={<Where />} />
      </Routes>
    </MemoryRouter>
  </QueryClientProvider>)
}

let restoreAnswer: Response
let detailOverride: SessionDetail | null
beforeEach(() => {
  detailOverride = null
  restoreAnswer = json({ status: "ok", task_id: "bk50d3h5" })
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (url.includes("/restore")) return restoreAnswer
    if (url === "/api/adapters") return json({ adapters: ["claude-code"], default: "claude-code", accounts: [{ name: "spare", label: "Spare", provider: "claude" }] })
    if (init?.method === "DELETE") return json({ status: "ok" })
    if (/\/api\/sessions\/\d+$/.test(url)) return json(detailOverride ?? detail)
    return json({ sessions: [ended, recovered] })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

function urls() {
  return vi.mocked(fetch).mock.calls.map(([input]) => String(input))
}

it("lists sessions with where they ran, how they ended and what was said", async () => {
  page()
  const row = await screen.findByRole("listitem", { name: "scn testing gh app" })
  expect(within(row).getByText("Ended · dismissed")).toBeTruthy()
  expect(within(row).getByText("acme/scn · gh-app")).toBeTruthy()
  expect(within(row).getByText("The app is installed.")).toBeTruthy()
  expect(within(screen.getByRole("listitem", { name: "Older work" })).getByText("found by folder and time")).toBeTruthy()
})

it("searches as one types, after a pause, and keeps the task filter of the address", async () => {
  page("/agents/history?task=bk50d3h5")
  await screen.findByRole("listitem", { name: "scn testing gh app" })
  expect(urls().some((u) => u.includes("task=bk50d3h5"))).toBe(true)
  fireEvent.change(screen.getByRole("searchbox", { name: "Search sessions" }), { target: { value: "gh app" } })
  await waitFor(() => expect(urls().some((u) => u.includes("q=gh+app") && u.includes("task=bk50d3h5"))).toBe(true))
})

it("shows a session's messages as text, its runs, and opens the agent once restored", async () => {
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  expect(await within(panel).findByText("set up the <b>GitHub</b> app")).toBeTruthy()
  expect(within(panel).getByText("Runs · 1")).toBeTruthy()
  fireEvent.click(within(panel).getByRole("button", { name: "Restore" }))
  expect((await screen.findByTestId("where")).textContent).toBe("/agents?task=bk50d3h5")
  const restore = vi.mocked(fetch).mock.calls.find(([input]) => String(input).endsWith("/api/sessions/7/restore"))
  expect(JSON.parse(String(restore?.[1]?.body))).toEqual({ target: "task" })
})

it("says why a restore was refused", async () => {
  restoreAnswer = json({ error: "the task's agent is running: stop it first, or restore into a new task", new_task_possible: true }, 409)
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  fireEvent.click(await within(panel).findByRole("button", { name: "Restore" }))
  expect((await within(panel).findByRole("alert")).textContent).toContain("the task's agent is running")
})

it("asks before forgetting, saying what is left alone", async () => {
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  fireEvent.click(await within(panel).findByRole("button", { name: "Forget" }))
  const dialog = screen.getByRole("dialog")
  expect(within(dialog).getByText(/transcript, and the task's Resume, are left as they are/)).toBeTruthy()
  fireEvent.click(within(dialog).getByRole("button", { name: "Forget" }))
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([input, init]) => String(input).endsWith("/api/sessions/7") && init?.method === "DELETE")).toBe(true))
})

it("restores into a new task, opening the agent there, and offers it when the task is busy", async () => {
  restoreAnswer = json({ error: "the task's agent is running: stop it first, or restore into a new task", new_task_possible: true }, 409)
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  fireEvent.click(await within(panel).findByRole("button", { name: "Restore" }))
  await within(panel).findByRole("alert")
  restoreAnswer = json({ status: "ok", task_id: "new-task" })
  fireEvent.click(within(panel).getByRole("button", { name: "Restore into a new task" }))
  expect((await screen.findByTestId("where")).textContent).toBe("/agents?task=new-task")
  const calls = vi.mocked(fetch).mock.calls.filter(([input]) => String(input).endsWith("/restore"))
  expect(JSON.parse(String(calls[calls.length - 1][1]?.body))).toEqual({ target: "new_task" })
})

it("offers only a new task for a deleted task's session", async () => {
  const deleted = { ...detail, task_exists: false, new_task_only: true, reason: "its task is gone, so it can be restored into a new task only" }
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => /\/api\/sessions\/\d+$/.test(String(input)) ? json(deleted) : json({ sessions: [ended] }))
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  expect(await within(panel).findByRole("button", { name: "Restore into a new task" })).toBeTruthy()
  expect(within(panel).queryByRole("button", { name: "Restore" })).toBeNull()
  expect(within(panel).getByText(deleted.reason)).toBeTruthy()
})

it("never offers a new task for a Reeve session", async () => {
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => /\/api\/sessions\/\d+$/.test(String(input)) ? json({ ...detail, reeve: true }) : json({ sessions: [ended] }))
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  expect(await within(panel).findByRole("button", { name: "Restore" })).toBeTruthy()
  expect(within(panel).queryByRole("button", { name: "Restore into a new task" })).toBeNull()
})

it("shows the newest messages of the transcript, as text", async () => {
  const withPreview = { ...detail, transcript_state: "present", transcript_path: "/home/me/.claude/projects/x/conv-1.jsonl", preview: [
    { role: "user", text: "<script>alert(1)</script>", at: "2026-11-20T10:00:00Z" },
    { role: "assistant", text: "Done.", at: "2026-11-20T10:01:00Z" },
  ] }
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => /\/api\/sessions\/\d+$/.test(String(input)) ? json(withPreview) : json({ sessions: [ended] }))
  page("/agents/history?session=7")
  const recent = await screen.findByRole("region", { name: "Recent messages" })
  expect(within(recent).getByText("<script>alert(1)</script>")).toBeTruthy()
  expect(within(recent).getByText("Done.")).toBeTruthy()
  expect(screen.getByText(withPreview.transcript_path)).toBeTruthy()
})

it("starts fresh in a folder the operator picks", async () => {
  const gone = { ...detail, restorable: false, reason: "its folder /home/me/scn is gone", can_start_fresh: true }
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.includes("/restore")) return json({ status: "ok", task_id: "bk50d3h5" })
    if (url.includes("/api/directories")) return json({ query: "", resolved: "", exists: true, base: "/home/me/", prefix: "", items: [{ name: "scn2", path: "/home/me/scn2", display: "~/scn2/", git: true, preset: 0 }], total: 1 })
    return /\/api\/sessions\/\d+$/.test(url) ? json(gone) : json({ sessions: [ended] })
  })
  page("/agents/history?session=7")
  const fresh = await screen.findByRole("region", { name: "Start fresh" })
  expect(screen.queryByRole("button", { name: "Restore" })).toBeNull()
  const folder = within(fresh).getByRole("combobox", { name: "Folder to start in" }) as HTMLInputElement
  expect(folder.value).toBe("/home/me/scn")
  fireEvent.change(folder, { target: { value: "/home/me/scn2" } })
  fireEvent.click(within(fresh).getByRole("button", { name: "Start fresh" }))
  expect((await screen.findByTestId("where")).textContent).toBe("/agents?task=bk50d3h5")
  const restore = vi.mocked(fetch).mock.calls.find(([input]) => String(input).endsWith("/restore"))
  expect(JSON.parse(String(restore?.[1]?.body))).toEqual({ target: "task", fresh: true, working_dir: "/home/me/scn2" })
})

it("links an away task's session to its worker's history, with no Restore", async () => {
  const away = { ...detail, state: "away", end_reason: undefined, restorable: false, reason: "its task is away on a worker", away_history_url: "https://worker.lan/agents/history?task=w-1" }
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => /\/api\/sessions\/\d+$/.test(String(input)) ? json(away) : json({ sessions: [ended] }))
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  expect((await within(panel).findByRole("link", { name: "Open its history on the worker" })).getAttribute("href")).toBe(away.away_history_url)
  expect(within(panel).queryByRole("button", { name: "Restore" })).toBeNull()
})

it("restores a Claude Code session on another Claude account, opening the agent", async () => {
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  fireEvent.click(await within(panel).findByRole("button", { name: "Restore on account…" }))
  const dialog = await screen.findByRole("dialog", { name: "Restore on another account" })
  expect(within(dialog).getByRole("radio", { name: "Default" })).toBeTruthy()
  fireEvent.click(within(dialog).getByRole("radio", { name: "Spare" }))
  fireEvent.click(within(dialog).getByRole("button", { name: "Restore on Spare" }))
  await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/agents?task=bk50d3h5"))
  const restore = vi.mocked(fetch).mock.calls.find(([input]) => String(input).includes("/restore"))
  expect(restore?.[1]?.body).toBe(JSON.stringify({ target: "task", account: "spare" }))
})

it("offers no move to another account for a session of another tool", async () => {
  detailOverride = { ...detail, agent_kind: "codex" }
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  await within(panel).findByRole("button", { name: "Restore" })
  expect(within(panel).queryByRole("button", { name: "Restore on account…" })).toBeNull()
})

it("says when there are no sessions, and when none matches the filters", async () => {
  vi.mocked(fetch).mockImplementation(async () => json({ sessions: [] }))
  page()
  expect(await screen.findByRole("heading", { name: "No sessions yet" })).toBeTruthy()
  expect(screen.getByRole("link", { name: "Open Agents" }).getAttribute("href")).toBe("/agents")
  fireEvent.change(screen.getByRole("combobox", { name: "State" }), { target: { value: "running" } })
  expect(await screen.findByRole("heading", { name: "No sessions match" })).toBeTruthy()
  expect(urls().some((u) => u.includes("state=running"))).toBe(true)
})

it("shows more from where the page ends", async () => {
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => String(input).includes("cursor=c2")
    ? json({ sessions: [recovered] }) : json({ sessions: [ended], next_cursor: "c2" }))
  page()
  await screen.findByRole("listitem", { name: "scn testing gh app" })
  expect(screen.queryByRole("listitem", { name: "Older work" })).toBeNull()
  fireEvent.click(screen.getByRole("button", { name: "Show more" }))
  expect(await screen.findByRole("listitem", { name: "Older work" })).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Show more" })).toBeNull()
})

it("says why the history could not be loaded", async () => {
  vi.mocked(fetch).mockImplementation(async () => json({ error: "the store is locked" }, 500))
  page()
  expect(await screen.findByText("Could not load the history: the store is locked")).toBeTruthy()
})

it("opens a session from the list and closes it again", async () => {
  page()
  fireEvent.click(within(await screen.findByRole("listitem", { name: "scn testing gh app" })).getByRole("button"))
  const panel = await screen.findByRole("complementary", { name: "Session" })
  expect(await within(panel).findByRole("heading", { name: "scn testing gh app" })).toBeTruthy()
  expect(within(screen.getByRole("listitem", { name: "scn testing gh app" })).getByRole("button").getAttribute("aria-current")).toBe("true")
  fireEvent.click(within(panel).getByRole("button", { name: "Close session" }))
  await waitFor(() => expect(screen.queryByRole("complementary", { name: "Session" })).toBeNull())
})

it("keeps Forget for a running session, says its transcript is gone and why it cannot be restored", async () => {
  detailOverride = { ...detail, state: "running", end_reason: undefined, restorable: false, reason: "its agent is running", transcript_state: "missing",
    runs: [{ execution_id: "ex-2", started_at: "2026-11-20T10:00:00Z", sandboxed: false, engram: "scribe", resources: ["docs", "notes"] }] }
  page("/agents/history?session=7")
  const panel = await screen.findByRole("complementary", { name: "Session" })
  const forget = await within(panel).findByRole("button", { name: "Forget" })
  expect(forget.hasAttribute("disabled")).toBe(true)
  expect(forget.getAttribute("title")).toBe("Stop or dismiss its agent first")
  expect(within(panel).getByText("Its transcript is gone from Claude Code's folder.")).toBeTruthy()
  expect(within(panel).getByText("Cannot restore: its agent is running")).toBeTruthy()
  const runs = within(panel).getByRole("region", { name: "Runs" })
  expect(within(runs).getByText("running")).toBeTruthy()
  expect(within(runs).getByText("not sandboxed")).toBeTruthy()
  expect(within(runs).getByText("engram scribe")).toBeTruthy()
  expect(within(runs).getByText("docs, notes")).toBeTruthy()
  expect(within(panel).queryByRole("button", { name: /Restore/ })).toBeNull()
})

it("starts fresh in a new task when its task cannot take it", async () => {
  detailOverride = { ...detail, slot: "reviewer", restorable: false, reason: "its folder is gone", can_start_fresh: true }
  page("/agents/history?session=7")
  const fresh = await screen.findByRole("region", { name: "Start fresh" })
  fireEvent.click(within(fresh).getByRole("button", { name: "Start fresh" }))
  await screen.findByTestId("where")
  const restore = vi.mocked(fetch).mock.calls.find(([input]) => String(input).endsWith("/restore"))
  expect(JSON.parse(String(restore?.[1]?.body))).toEqual({ target: "new_task", fresh: true, working_dir: "/home/me/scn" })
})

it("names every filter with a visible label", async () => {
  page()
  await screen.findByRole("listitem", { name: "scn testing gh app" })
  const search = screen.getByRole("search")
  for (const name of ["Search", "Tool", "State", "Repository"]) {
    expect(within(search).getByText(name, { selector: "label, label > span" })).toBeTruthy()
  }
  expect(within(search).getByLabelText("Repository")).toBeTruthy()
})

it("clears the filters that left no session", async () => {
  vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => json({ sessions: String(input).includes("state=away") ? [] : [ended] }))
  page()
  await screen.findByRole("listitem", { name: "scn testing gh app" })
  fireEvent.change(screen.getByLabelText("State"), { target: { value: "away" } })
  expect(await screen.findByRole("heading", { name: "No sessions match" })).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: "Clear filters" }))
  expect(await screen.findByRole("listitem", { name: "scn testing gh app" })).toBeTruthy()
  expect((screen.getByLabelText("State") as HTMLSelectElement).value).toBe("")
})
