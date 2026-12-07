import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter } from "react-router-dom"

const reeve = vi.hoisted(() => ({ fetch: vi.fn() }))
vi.mock("../../lib/reeve", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/reeve")>()),
  fetchReeve: (...a: unknown[]) => reeve.fetch(...a),
}))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato" }) }))

import { AgentChatHeader } from "../AgentChatHeader"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

// The window as a phone (Tailwind's max-sm) or wider.
function at(width: number) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === "(max-width: 639px)" && width < 640, media: query,
    addEventListener: () => {}, removeEventListener: () => {},
  }))
}

describe("AgentChatHeader", () => {
  it("says what the agent is doing, on which task, with which tool", () => {
    render(<AgentChatHeader state="running" time="5h 44m" title="Complete the Cover section" taskId="AG-10100" agentKind="claude-code" native menu={[]} />)
    const header = screen.getByRole("banner")
    expect(within(header).getByText(/Running/).textContent).toBe("● Running 5h 44m")
    expect(within(header).getByRole("heading", { name: "Complete the Cover section" })).toBeTruthy()
    expect(within(header).getByText("AG-10100")).toBeTruthy()
    expect(within(header).getByLabelText("Claude Code, native session")).toBeTruthy()
  })

  it("says where the agent's work stands and offers its decision, which the list row no longer does (LEG-873)", () => {
    at(1280)
    const work = {
      task_id: "AG-11188", key: "AG-11188", state: "needs_review", lane: "needs_you", reason: "#2379 waits only on you", behind: [], as_of: "",
      decision: { id: "d1", kind: "review", verb: "Review #2379", target: "https://github.com/acme/app/pull/2379", reason: "" },
    } as const
    render(<MemoryRouter><AgentChatHeader state="idle" title="Stack review" taskId="AG-11188" work={{ ...work, behind: [] }} menu={[]} /></MemoryRouter>)
    const header = screen.getByRole("banner")
    expect(within(header).getByTestId("work-line").textContent).toContain("Needs your review")
    const decision = within(header).getByRole("link", { name: "Review #2379" })
    expect(decision.getAttribute("href")).toBe("https://github.com/acme/app/pull/2379")
  })

  it("shows no work line for an agent tied to no work item", () => {
    at(1280)
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} />)
    expect(within(screen.getByRole("banner")).queryByTestId("work-line")).toBeNull()
  })

  it("says what a held stop waits on while the agent works, and clears", () => {
    const { rerender } = render(<AgentChatHeader state="running" time="2m" gate="checking codeeval" title="T" taskId="t-1" menu={[]} />)
    expect(within(screen.getByRole("banner")).getByText(/Running/).textContent).toBe("● Running · checking codeeval 2m")
    rerender(<AgentChatHeader state="running" time="2m" title="T" taskId="t-1" menu={[]} />)
    expect(within(screen.getByRole("banner")).getByText(/Running/).textContent).toBe("● Running 2m")
    rerender(<AgentChatHeader state="idle" time="1s" gate="checking codeeval" title="T" taskId="t-1" menu={[]} />)
    expect(within(screen.getByRole("banner")).getByText(/Idle/).textContent).toBe("○ Idle 1s")
  })

  it("leaves the state to the agent picker on a phone, except a request to bring into view", () => {
    const { rerender } = render(<AgentChatHeader state="running" time="5h 44m" title="T" taskId="t-1" menu={[]} />)
    const chip = within(screen.getByRole("banner")).getByText(/Running/)
    expect(chip.className.split(" ")).toContain("max-sm:hidden")

    rerender(<AgentChatHeader state="needs-you" time="3m" title="T" taskId="t-1" menu={[]} onShowRequest={() => {}} />)
    const request = screen.getByRole("button", { name: "Needs you" })
    expect(request.className.split(" ")).not.toContain("max-sm:hidden")
    // The picker above it already says how long.
    expect(within(request).getByText("3m", { exact: false }).className.split(" ")).toContain("max-sm:hidden")
  })

  it("says how much the agent's work changed, and opens the Changes panel", () => {
    const onSelect = vi.fn()
    const panels = { open: null, related: { count: 1, live: false }, artifacts: { count: 0, fresh: 0 }, onSelect }
    const { rerender } = render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={{ ...panels, changes: { files: 7, added: 283, removed: 58 } }} />)
    const button = screen.getByRole("button", { name: "Changes (7 files, 283 lines added, 58 removed)" })
    expect(button.textContent).toContain("+283 −58")
    fireEvent.click(button)
    expect(onSelect).toHaveBeenCalledWith("changes")
    // Not known, or not readable: the panel says why.
    rerender(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={{ ...panels, changes: null }} />)
    expect(screen.getByRole("button", { name: "Changes" }).textContent).toBe("Changes")
  })

  it("makes the needs-you state a button that brings the request into view", () => {
    const onShowRequest = vi.fn()
    render(<AgentChatHeader state="needs-you" title="T" taskId="t-1" menu={[]} onShowRequest={onShowRequest} />)
    fireEvent.click(screen.getByRole("button", { name: "Needs you" }))
    expect(onShowRequest).toHaveBeenCalledTimes(1)
  })

  it("names the task's pull request beside its ID, and offers no Open card", () => {
    render(<AgentChatHeader state="running" title="T" taskId="AG-10100" pullRequest={1334} menu={[]} />)
    const header = screen.getByRole("banner")
    expect(within(header).getByText("AG-10100 · PR #1334")).toBeTruthy()
    expect(within(header).queryByRole("button", { name: "Open card" })).toBeNull()
  })

  it("switches the side column between related work and artifacts", () => {
    const onSelect = vi.fn()
    const panels = { open: "related" as const, related: { count: 3, live: true }, artifacts: { count: 2, fresh: 1 }, onSelect }
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={panels} />)
    const sides = screen.getByRole("group", { name: "Side panel" })

    const related = within(sides).getByRole("button", { name: "Related work (3), in progress" })
    const artifacts = within(sides).getByRole("button", { name: "Artifacts (2), 1 new" })
    expect(related.getAttribute("aria-pressed")).toBe("true")
    expect(artifacts.getAttribute("aria-pressed")).toBe("false")
    fireEvent.click(artifacts)
    expect(onSelect).toHaveBeenCalledWith("artifacts")
    fireEvent.click(related)
    expect(onSelect).toHaveBeenCalledWith("related")
  })

  it("offers artifacts only once the agent has shown some", () => {
    const panels = { open: null, related: { count: 1, live: false }, artifacts: { count: 0, fresh: 0 }, onSelect: vi.fn() }
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={panels} />)
    expect((screen.getByRole("button", { name: "Artifacts (0)" }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByRole("button", { name: "Related work (1)" }).getAttribute("aria-pressed")).toBe("false")
  })

  it("offers a studio as a tool of its own, apart from what the agent made", () => {
    const onSelect = vi.fn()
    const onOpen = vi.fn()
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={{ open: null, related: { count: 1, live: false }, artifacts: { count: 2, fresh: 0 }, onSelect, studio: { onOpen } }} />)

    // A studio is somewhere the person works, not one more thing to read:
    // it has its own button, and is not counted among the artifacts.
    fireEvent.click(screen.getByRole("button", { name: "Studio" }))
    expect(onOpen).toHaveBeenCalledTimes(1)
    expect(onSelect).not.toHaveBeenCalled()
    expect(screen.getByRole("button", { name: "Artifacts (2)" })).toBeTruthy()
  })

  it("lists the agent's other actions under More actions, the dangerous ones last", () => {
    const refresh = vi.fn()
    const kill = vi.fn()
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[
      { label: "Kill agent", onSelect: kill, danger: true },
      { label: "Refresh from snapshot", onSelect: refresh },
    ]} />)
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    const menu = screen.getByRole("menu")
    expect(within(menu).getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Refresh from snapshot", "Kill agent"])
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Refresh from snapshot" }))
    expect(refresh).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole("menu")).toBeNull()
  })

  it("shows notes beside the title, such as a mode or an error", () => {
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} notes={<span>Syncing…</span>} />)
    expect(screen.getByText("Syncing…")).toBeTruthy()
  })

  it("offers to ask the Reeve about an agent that needs the person", () => {
    render(<MemoryRouter><AgentChatHeader state="needs-you" title="T" taskId="t-1" menu={[]} askReeve="t-1 waits" /></MemoryRouter>)
    expect(within(screen.getByRole("banner")).getByRole("button", { name: "Ask the Reeve" })).toBeTruthy()
  })

  it("keeps the way back to a workflow run on a line above the header on a wider screen", () => {
    render(<MemoryRouter><AgentChatHeader state="running" title="T" taskId="t-1" menu={[]} workflowRun="wr-1" /></MemoryRouter>)
    const back = screen.getByRole("link", { name: "Back to workflow" })
    expect(back.getAttribute("href")).toBe("/workflows/runs/wr-1")
    expect(screen.getByRole("banner").contains(back)).toBe(false)
  })

  it("keeps related work, artifacts and the studio in More actions on a phone", () => {
    at(390)
    const onSelect = vi.fn()
    const onOpen = vi.fn()
    render(<AgentChatHeader state="idle" title="T" taskId="t-1" menu={[]} panels={{ open: null, related: { count: 3, live: true }, artifacts: { count: 2, fresh: 1 }, onSelect, studio: { onOpen } }} />)
    expect(screen.queryByRole("group", { name: "Side panel" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Studio" })).toBeNull()

    // Something new to look at is marked on the menu itself.
    fireEvent.click(screen.getByRole("button", { name: "More actions, 1 new artifact" }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Artifacts (2), 1 new" }))
    expect(onSelect).toHaveBeenCalledWith("artifacts")
    fireEvent.click(screen.getByRole("button", { name: /^More actions/ }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Related work (3), in progress" }))
    expect(onSelect).toHaveBeenCalledWith("related")
    fireEvent.click(screen.getByRole("button", { name: /^More actions/ }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Studio" }))
    expect(onOpen).toHaveBeenCalledTimes(1)
  })

  it("asks the Reeve from More actions on a phone", async () => {
    at(390)
    reeve.fetch.mockReset().mockReturnValue(new Promise(() => {}))
    render(<MemoryRouter><AgentChatHeader state="needs-you" title="T" taskId="t-1" menu={[]} askReeve="t-1 waits" onShowRequest={() => {}} /></MemoryRouter>)
    expect(within(screen.getByRole("banner")).queryByRole("button", { name: "Ask the Reeve" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Ask the Reeve" }))
    await waitFor(() => expect(reeve.fetch).toHaveBeenCalledWith("http://legato"))
  })

  it("puts Needs you on the line back to the workflow run on a phone", () => {
    at(390)
    render(<MemoryRouter><AgentChatHeader state="needs-you" title="T" taskId="t-1" menu={[]} workflowRun="wr-1" onShowRequest={() => {}} /></MemoryRouter>)
    const back = screen.getByRole("link", { name: "Back to workflow" })
    expect(back.parentElement).toBe(screen.getByRole("button", { name: "Needs you" }).parentElement)
    expect(screen.getByRole("banner").contains(back)).toBe(true)
  })

  it("keeps the sub-agent view in More actions on a phone, where the row has no room for it", () => {
    at(390)
    const onView = vi.fn()
    const { rerender } = render(<AgentChatHeader state="running" title="T" taskId="t-1" menu={[]} subagents={{ total: 2, running: 1, view: "inline", onView }} />)
    expect(screen.queryByRole("group", { name: "Sub-agents" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Sub-agents as tiles (2)" }))
    expect(onView).toHaveBeenCalledWith("tiles")

    rerender(<AgentChatHeader state="running" title="T" taskId="t-1" menu={[]} subagents={{ total: 2, running: 1, view: "tiles", onView }} />)
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    fireEvent.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Sub-agents in the conversation" }))
    expect(onView).toHaveBeenCalledWith("inline")
  })

  it("keeps the sub-agent switch in the header on a wider screen", () => {
    at(1024)
    render(<AgentChatHeader state="running" title="T" taskId="t-1" menu={[{ label: "Rename", onSelect: () => {} }]} subagents={{ total: 2, running: 0, view: "inline", onView: () => {} }} />)
    expect(screen.getByRole("group", { name: "Sub-agents" })).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "More actions" }))
    expect(within(screen.getByRole("menu")).getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Rename"])
  })

  it("gives the full title when it is cut short", () => {
    const title = "Web UI agent view on mobile: the bar holding related items is overcrowded"
    render(<AgentChatHeader state="running" title={title} taskId="t-1" menu={[]} />)
    expect(screen.getByRole("heading", { name: title }).getAttribute("title")).toBe(title)
  })
})
