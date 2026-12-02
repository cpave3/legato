import { MemoryRouter } from "react-router-dom"
import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import { InterruptedAgents } from "../InterruptedAgents"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

let interrupted: Array<Record<string, unknown>>
let posted: Array<{ url: string; body?: string }>
let failResume: string | null

beforeEach(() => {
  interrupted = [
    { task_id: "T-1", title: "Fix the sync", agent_kind: "claude-code", working_dir: "/src/app", resources: [], resumable: true, can_start_new: false, sandboxed: true, ephemeral: false },
    { task_id: "T-2", title: "Write the docs", agent_kind: "codex", resources: [], resumable: false, can_start_new: true, reason: "it never reported its conversation, so there is nothing to resume", sandboxed: false, ephemeral: false },
    { task_id: "T-3", title: "Swarm worker", agent_kind: "claude-code", resources: [], resumable: false, can_start_new: false, reason: "a swarm runs this agent; it starts its agents itself", sandboxed: true, ephemeral: false },
  ]
  posted = []
  failResume = null
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posted.push({ url, body: init.body as string | undefined })
      if (url === "/api/agents/interrupted/resume-all") {
        interrupted = interrupted.filter((a) => !a.resumable)
        return json({ results: [{ task_id: "T-1" }] })
      }
      const id = decodeURIComponent(url.split("/")[3])
      if (url.endsWith("/resume") && failResume) return json({ error: failResume }, 409)
      interrupted = interrupted.filter((a) => a.task_id !== id)
      return json({ task_id: id })
    }
    if (url === "/api/agents/interrupted") return json({ agents: interrupted })
    if (url === "/api/adapters") return json({ adapters: ["claude-code"], default: "claude-code", accounts: [{ name: "work", label: "Work", provider: "claude" }, { name: "spare", label: "Spare", provider: "claude" }] })
    return json({}, 404)
  }))
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function renderIt() {
  render(<QueryClientProvider client={createQueryClient()}><MemoryRouter><InterruptedAgents /></MemoryRouter></QueryClientProvider>)
}

describe("InterruptedAgents", () => {
  it("shows nothing when no agent was interrupted", async () => {
    interrupted = []
    renderIt()
    await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalled())
    expect(screen.queryByText(/Interrupted/)).toBeNull()
  })

  it("names the workflow step a workflow agent's resume goes on with", async () => {
    interrupted = [{ task_id: "LEG-559", title: "Ship v1", agent_kind: "claude-code", resources: [], resumable: true, can_start_new: false, sandboxed: true, ephemeral: false, workflow: { run_id: "wr-1", step_id: "build", run_title: "Milestone to stack" } }]
    renderIt()
    const agent = await screen.findByRole("listitem", { name: "Ship v1" })
    const step = within(agent).getByRole("link", { name: "Workflow step build · Milestone to stack" })
    expect(step.getAttribute("href")).toBe("/workflows/runs/wr-1")
    expect(within(agent).getByRole("button", { name: "Resume" })).toBeTruthy()
  })

  it("lists each interrupted agent with what can be done with it", async () => {
    renderIt()
    expect(await screen.findByText("Interrupted · 3")).toBeTruthy()

    const sync = screen.getByRole("listitem", { name: "Fix the sync" })
    expect(within(sync).getByRole("button", { name: "Resume" })).toBeTruthy()
    expect(within(sync).getByRole("button", { name: "Dismiss" })).toBeTruthy()

    const docs = screen.getByRole("listitem", { name: "Write the docs" })
    expect(within(docs).queryByRole("button", { name: "Resume" })).toBeNull()
    expect(within(docs).getByRole("button", { name: "Start new" })).toBeTruthy()
    expect(within(docs).getByText(/never reported its conversation/)).toBeTruthy()

    const worker = screen.getByRole("listitem", { name: "Swarm worker" })
    expect(within(worker).queryByRole("button", { name: "Resume" })).toBeNull()
    expect(within(worker).queryByRole("button", { name: "Start new" })).toBeNull()
    expect(within(worker).getByText(/a swarm runs this agent/)).toBeTruthy()
  })

  it("says dismissed agents stay in the session history", async () => {
    renderIt()
    await screen.findByText("Interrupted · 3")
    expect(screen.getByRole("link", { name: "Session history" }).getAttribute("href")).toBe("/agents/history")
  })

  it("resumes one, starts a new one in place of another, and dismisses a third", async () => {
    renderIt()
    fireEvent.click(within(await screen.findByRole("listitem", { name: "Fix the sync" })).getByRole("button", { name: "Resume" }))
    await waitFor(() => expect(posted[0]).toEqual({ url: "/api/agents/T-1/resume", body: undefined }))
    await waitFor(() => expect(screen.queryByRole("listitem", { name: "Fix the sync" })).toBeNull())

    fireEvent.click(within(screen.getByRole("listitem", { name: "Write the docs" })).getByRole("button", { name: "Start new" }))
    await waitFor(() => expect(posted[1]).toEqual({ url: "/api/agents/T-2/resume", body: JSON.stringify({ fresh: true }) }))

    fireEvent.click(within(await screen.findByRole("listitem", { name: "Swarm worker" })).getByRole("button", { name: "Dismiss" }))
    await waitFor(() => expect(posted[2]?.url).toBe("/api/agents/T-3/dismiss"))
    await waitFor(() => expect(screen.queryByText(/Interrupted/)).toBeNull())
  })

  it("says why a resume failed", async () => {
    failResume = "interrupted agent cannot be resumed: its folder /src/app is gone"
    renderIt()
    fireEvent.click(within(await screen.findByRole("listitem", { name: "Fix the sync" })).getByRole("button", { name: "Resume" }))
    expect((await screen.findByRole("alert")).textContent).toContain("its folder /src/app is gone")
  })

  it("resumes every resumable agent at once", async () => {
    renderIt()
    fireEvent.click(await screen.findByRole("button", { name: "Resume all" }))
    await waitFor(() => expect(posted.map((p) => p.url)).toEqual(["/api/agents/interrupted/resume-all"]))
    expect(await screen.findByText("Interrupted · 2")).toBeTruthy()
  })

  it("resumes a Claude Code agent on another Claude account, saying what that costs", async () => {
    interrupted[0].account = "work"
    renderIt()
    const sync = await screen.findByRole("listitem", { name: "Fix the sync" })
    expect(within(screen.getByRole("listitem", { name: "Write the docs" })).queryByRole("button", { name: "Resume on account…" })).toBeNull()

    fireEvent.click(within(sync).getByRole("button", { name: "Resume on account…" }))
    const dialog = await screen.findByRole("dialog", { name: "Resume on another account" })
    // The account it is on is not offered.
    expect(within(dialog).queryByRole("radio", { name: "Work" })).toBeNull()
    expect(within(dialog).getByText(/rereads the whole conversation without the cache/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole("radio", { name: "Spare" }))
    failResume = "task session cannot be resumed: Claude account \"spare\" has no readable subscription login"
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume on Spare" }))
    expect(await within(dialog).findByRole("alert")).toHaveProperty("textContent", expect.stringContaining("no readable subscription login"))

    failResume = null
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume on Spare" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(posted.at(-1)).toEqual({ url: "/api/agents/T-1/resume", body: JSON.stringify({ account: "spare" }) })
  })
})
