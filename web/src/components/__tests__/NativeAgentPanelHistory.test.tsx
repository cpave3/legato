import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { AgentSelectionProvider, useAgentSelection } from "../../hooks/useAgentSelection"
import { NativeAgentPanel } from "../NativeAgentPanel"

const { listeners } = vi.hoisted(() => ({ listeners: new Set<(message: unknown) => void>() }))
const send = vi.hoisted(() => vi.fn())
const subscribe = vi.hoisted(() => (listener: (message: unknown) => void) => {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
})
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => ({ connected: true, send, subscribe }) }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

const rowHeight = 50
const viewportHeight = 600

// jsdom lays nothing out: every row is 50px, the viewport 600px, and the
// conversation as high as its rows and the space of those left out. As in a
// browser, a scroll stops at the end and is told of afterwards.
function layOut() {
  const isViewport = (el: HTMLElement) => el.dataset.conversationScroll !== undefined
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) {
    return isViewport(this) ? viewportHeight : this.dataset.index !== undefined ? rowHeight : 0
  })
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(800)
  vi.spyOn(Element.prototype, "clientHeight", "get").mockImplementation(function (this: Element) {
    return isViewport(this as HTMLElement) ? viewportHeight : 0
  })
  vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) {
    const column = this.querySelector("[data-conversation-column]")
    return [...column?.children ?? []].reduce((height, child) => height + ((child as HTMLElement).dataset.index !== undefined ? rowHeight : parseFloat((child as HTMLElement).style.height) || 0), 0)
  })
  let top = 0
  vi.spyOn(Element.prototype, "scrollTop", "get").mockImplementation(function (this: Element) {
    return isViewport(this as HTMLElement) ? top : 0
  })
  vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, value: number) {
    const next = Math.max(0, Math.min(value, this.scrollHeight - viewportHeight))
    if (!isViewport(this as HTMLElement) || next === top) return
    top = next
    queueMicrotask(() => { act(() => { this.dispatchEvent(new Event("scroll")) }) })
  })
  Element.prototype.scrollTo = function (this: Element, options?: ScrollToOptions | number) {
    if (typeof options === "object") this.scrollTop = options.top ?? this.scrollTop
  } as typeof Element.prototype.scrollTo
}

const viewport = () => document.querySelector<HTMLElement>("[data-conversation-scroll]")!
const rows = () => document.querySelectorAll("[data-conversation-column] > [data-index]")

function scrollTo(top: number) {
  act(() => { viewport().scrollTop = top })
}

type Answer = (url: URL) => unknown
function answer(snapshot: Answer, other: Answer = () => []) {
  const asked: URL[] = []
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), "http://legato")
    const read = url.pathname.endsWith("/chimera/snapshot")
    if (read) asked.push(url)
    return new Response(JSON.stringify((read ? snapshot : other)(url)), { status: 200 })
  })
  return asked
}

const said = (from: number, to: number) => Array.from({ length: to - from }, (_, index) => ({ role: index % 2 ? "assistant" : "user", content: `message ${from + index}` }))

// A server that holds count messages and gives them out in windows.
function windowed(count: number, limit = 200): Answer {
  return (url) => {
    const before = parseInt(url.searchParams.get("before") ?? "")
    const after = parseInt(url.searchParams.get("after") ?? "")
    const end = before || count
    const start = after || Math.max(0, end - limit)
    return {
      id: "s", status: "idle", messages: said(start, end), toolCalls: [],
      window: { start, total: count, continues: Boolean(after), before: start > 0 ? `${start}:h` : undefined, after: before ? undefined : `${count - 1}:h` },
    }
  }
}

beforeEach(layOut)
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  listeners.clear()
})

describe("NativeAgentPanel with a very long conversation", () => {
  it("mounts only the rows near the viewport of 50,000", async () => {
    answer(() => ({ id: "s", status: "idle", messages: said(0, 50_000), toolCalls: [] }))
    render(<NativeAgentPanel agentId="task" />)

    expect(await screen.findByText("message 49999")).not.toBeNull()
    expect(rows().length).toBeLessThanOrEqual(100)
    expect(rows().length).toBeGreaterThan(viewportHeight / rowHeight - 1)

    scrollTo(viewport().scrollHeight / 2)
    await waitFor(() => expect(screen.queryByText("message 49999")).toBeNull())
    expect(rows().length).toBeLessThanOrEqual(100)
  })

  it("reads only what is new when the agent is picked again", async () => {
    const asked = answer(windowed(5000))
    function Picker() {
      const { selectedAgentId, setSelectedAgentId } = useAgentSelection()
      return <><button onClick={() => setSelectedAgentId("task")}>Pick</button>{selectedAgentId && <NativeAgentPanel agentId={selectedAgentId} />}</>
    }
    render(<AgentSelectionProvider><Picker /></AgentSelectionProvider>)
    fireEvent.click(screen.getByText("Pick"))
    await screen.findByText("message 4999")
    fireEvent.click(screen.getByText("Pick"))
    await waitFor(() => expect(asked.filter((url) => url.searchParams.has("after"))).toHaveLength(1))
    expect(asked.map((url) => url.search)).toEqual(["?initial=true", "?after=4999%3Ah"])
    expect(screen.getByText("message 4999")).not.toBeNull()
    expect(screen.getByText("message 4995")).not.toBeNull()
  })

  it("loads older messages near the top, leaving the reader where they were", async () => {
    let release = () => {}
    const gate = new Promise<void>((resolve) => { release = resolve })
    const serve = windowed(1000)
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(String(input), "http://legato")
      if (!url.pathname.endsWith("/snapshot")) return new Response("[]")
      if (url.searchParams.has("before")) await gate
      return new Response(JSON.stringify(serve(url)))
    })
    render(<NativeAgentPanel agentId="task" />)
    await screen.findByText("message 999")

    scrollTo(rowHeight * 20)
    const row = () => screen.getByText("message 820").closest<HTMLElement>("[data-index]")!
    // How far down the viewport the row is.
    const place = () => {
      const children = [...row().parentElement!.children] as HTMLElement[]
      const above = children.slice(0, children.indexOf(row()))
      return above.reduce((height, child) => height + (child.dataset.index !== undefined ? rowHeight : parseFloat(child.style.height)), 0) - viewport().scrollTop
    }
    const index = Number((await waitFor(row)).dataset.index)
    const before = place()
    await act(async () => { release() })
    await waitFor(() => expect(Number(row().dataset.index)).toBe(index + 200))
    expect(place()).toBe(before)
    expect(rows().length).toBeLessThanOrEqual(100)
  })

  it("says when older messages could not be loaded, and tries again when asked", async () => {
    let fail = true
    const serve = windowed(1000)
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(String(input), "http://legato")
      if (!url.pathname.endsWith("/snapshot")) return new Response("[]")
      if (url.searchParams.has("before") && fail) return new Response("no", { status: 502 })
      return new Response(JSON.stringify(serve(url)))
    })
    render(<NativeAgentPanel agentId="task" />)
    await screen.findByText("message 999")
    scrollTo(0)
    const alert = await screen.findByText(/Could not load earlier messages/)
    fail = false
    fireEvent.click(within(alert.parentElement!).getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(screen.queryByText(/Could not load earlier messages/)).toBeNull())
    await waitFor(() => expect(viewport().scrollTop).toBeGreaterThan(0))
  })

  it("keeps an open request mounted wherever the reader is", async () => {
    answer(() => ({
      id: "s", status: "waiting_for_permission", messages: said(0, 2000), toolCalls: [],
      pendingPermissions: [{ requestId: "r", tool: "bash", target: "host", command: "rm -rf cache", cwd: "/" }],
    }))
    render(<NativeAgentPanel agentId="task" />)
    await screen.findByText("rm -rf cache")
    scrollTo(0)
    await screen.findByText("message 1")
    expect(screen.queryByText("message 1999")).toBeNull()
    expect(screen.getByRole("button", { name: "Allow" })).not.toBeNull()
  })

  it("remembers what the operator opened in a row that was scrolled away", async () => {
    answer(() => ({
      id: "s", status: "idle", messages: [...said(0, 1000), { role: "assistant", content: [{ type: "tool-call" }] }],
      toolCalls: [{ callId: "c", name: "bash", args: { command: "ls" }, result: { stdout: "listing" } }],
    }))
    render(<NativeAgentPanel agentId="task" />)
    fireEvent.click(await screen.findByRole("button", { name: /bash/ }))
    expect(screen.getByText("listing")).not.toBeNull()
    scrollTo(0)
    await waitFor(() => expect(screen.queryByText("listing")).toBeNull())
    scrollTo(viewport().scrollHeight)
    expect(await screen.findByText("listing")).not.toBeNull()
  })

  it("stays at the end as the agent works, and not when the reader scrolled up", async () => {
    answer(() => ({ id: "s", status: "running", messages: said(0, 1000), toolCalls: [] }))
    render(<NativeAgentPanel agentId="task" />)
    await screen.findByText("message 999")
    const say = (text: string) => act(async () => {
      for (const listener of [...listeners]) listener({ type: "chimera_event", agent_id: "task", content: JSON.stringify({ eventId: text, type: "assistant_text_done", id: text, text }) })
      await new Promise((resolve) => requestAnimationFrame(resolve))
    })
    await say("a new reply")
    expect(screen.getByText("a new reply")).not.toBeNull()
    scrollTo(5000)
    const top = viewport().scrollTop
    await say("another reply")
    expect(viewport().scrollTop).toBe(top)
    expect(screen.queryByText("another reply")).toBeNull()
    fireEvent.click(screen.getByTitle("Scroll to bottom"))
    expect(await screen.findByText("another reply")).not.toBeNull()
  })
})

describe("a tool call sent only in part", () => {
  const snapshot = {
    id: "s", status: "idle", messages: [{ role: "assistant", content: [{ type: "tool-call" }] }],
    toolCalls: [{ callId: "c/1", name: "bash", args: { command: "cat log" }, result: { stdout: "the beginning…" }, trimmed: true }],
  }

  it("is read in full once opened", async () => {
    const read: string[] = []
    answer(() => snapshot, (url) => {
      if (!url.pathname.includes("/tool-calls/")) return []
      read.push(url.pathname)
      return { callId: "c/1", args: { command: "cat log" }, result: { stdout: "the beginning and the end" } }
    })
    render(<NativeAgentPanel agentId="task" />)
    const row = await screen.findByRole("button", { name: /bash/ })
    expect(read).toEqual([])
    fireEvent.click(row)
    expect(await screen.findByText("the beginning and the end")).not.toBeNull()
    fireEvent.click(row)
    fireEvent.click(row)
    expect(read).toEqual(["/api/agents/task/chimera/tool-calls/c%2F1"])
  })

  it("shows the beginning, and why the rest is missing", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => String(input).includes("/tool-calls/")
      ? new Response("the session no longer has this tool call", { status: 404 })
      : new Response(JSON.stringify(String(input).includes("/snapshot") ? snapshot : [])))
    render(<NativeAgentPanel agentId="task" />)
    fireEvent.click(await screen.findByRole("button", { name: /bash/ }))
    expect(await screen.findByText(/no longer has this tool call/)).not.toBeNull()
    expect(screen.getByText("the beginning…")).not.toBeNull()
  })
})
