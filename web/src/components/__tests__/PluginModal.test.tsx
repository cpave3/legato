import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"

import type { WSMessage } from "../../lib/agentWire"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
const sockets = vi.hoisted(() => ({ handlers: new Set<(message: WSMessage) => void>() }))
vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({ subscribe: (handler: (message: WSMessage) => void) => { sockets.handlers.add(handler); return () => sockets.handlers.delete(handler) } }),
}))

import { PluginModal } from "../PluginModal"
import { PluginsButton } from "../PluginsButton"
import { buildPluginDocument, type AgentPlugin, type PluginEntry } from "../../lib/plugins"

// A plugin as a Legato from before menu entries lists it: one button.
const plugin: AgentPlugin = { name: "report", label: "Report", description: "A report", missing: [] }
const entry: PluginEntry = { label: "Report", page: "" }
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })

let requests: { method: string; url: string; body?: unknown; signal?: AbortSignal | null }[]
let hold: (() => void) | null

beforeEach(() => {
  requests = []
  hold = null
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    requests.push({ method: init?.method ?? "GET", url: String(url), body: init?.body ? JSON.parse(String(init.body)) : undefined, signal: init?.signal })
    if (String(url).includes("/page")) return json({ html: "<h1>Report</h1>" })
    if (String(url).includes("/records/gone")) return json({ error: "not found" }, 404)
    if (String(url).includes("/records/")) return json({ id: "rec_1", tool: "note", input: { text: "hi" } })
    if (String(url).includes("/records")) return json({ records: [{ id: "rec_2", tool: "note", input: { text: "new" } }] })
    if (String(url).endsWith("/files/clip_1/stream")) return json({ url: "/plugin-media/abc", media_type: "video/mp4", size: 20, expires_at: "2026-12-10T10:00:00Z" })
    if (String(url).endsWith("/files/elsewhere/stream")) return json({ url: "https://evil.example/plugin-media/abc" })
    if (String(url).includes("/files/")) return new Response("PNG", { headers: { "Content-Type": "image/png" } })
    if (String(url).includes("/context")) return json({ version: 1, branch: "work" })
    if (String(url).includes("/actions/held")) return new Promise<Response>((resolve) => { hold = () => resolve(json({})) })
    if (String(url).includes("/actions/")) return json({ exit_code: 0, stdout: "{}" })
    if (String(url).endsWith("/values/none")) return json({ error: "not found" }, 404)
    return json({ error: "no" }, 409)
  }))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

async function open(onClose = () => {}, shown: PluginEntry = entry) {
  const view = render(<QueryClientProvider client={createQueryClient()}><PluginModal agentId="t 1" title="Login" plugin={plugin} entry={shown} onClose={onClose} /></QueryClientProvider>)
  const frame = await screen.findByTitle<HTMLIFrameElement>(`Plugin: ${shown.label}`)
  const replies: unknown[] = []
  vi.spyOn(frame.contentWindow!, "postMessage").mockImplementation((message: unknown) => { replies.push(message) })
  let id = 0
  const ask = (method: string, params: object = {}, source: Window | null = frame.contentWindow) => {
    id += 1
    act(() => { window.dispatchEvent(new MessageEvent("message", { source, data: { jsonrpc: "2.0", id, method, params } })) })
    return id
  }
  return { view, frame, replies, ask }
}

describe("PluginModal", () => {
  it("draws the page in a frame that may only run scripts", async () => {
    const { frame } = await open()
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
    expect(frame.srcdoc).toContain("frame-src 'none'")
    expect(screen.getByRole("dialog", { name: "Report" }).textContent).toContain("Login")
  })

  it("runs nothing until the page asks, then answers it", async () => {
    const { ask, replies } = await open()
    expect(requests.map((request) => request.method)).toEqual(["GET"])
    const context = ask("context", { from: "start" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: context, result: { version: 1, branch: "work" } }))
    const run = ask("run", { action: "run", args: { from: "abc" } })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: run, result: { exit_code: 0, stdout: "{}" } }))
    const none = ask("values.get", { key: "none" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: none, result: null }))
    expect(requests.find((request) => request.method === "POST")).toMatchObject({ url: "/api/agents/t%201/plugins/report/actions/run", body: { args: { from: "abc" } } })
    expect(requests.some((request) => request.url.endsWith("/context?from=start"))).toBe(true)
  })

  it("tells the page what went wrong, and knows no other method", async () => {
    const { ask, replies } = await open()
    const set = ask("values.set", { key: "k", value: 1 })
    const other = ask("delete-everything")
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: set, error: { message: "no" } }))
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: other, error: { message: "legato has no delete-everything" } }))
  })

  it("answers its own frame only", async () => {
    const { ask, replies } = await open()
    ask("run", { action: "run" }, window)
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(requests.some((request) => request.method === "POST")).toBe(false)
    expect(replies).toEqual([])
  })

  it("stops an action that still runs when it closes", async () => {
    const { ask, view } = await open()
    ask("run", { action: "held" })
    await waitFor(() => expect(hold).not.toBeNull())
    view.unmount()
    expect(requests.find((request) => request.method === "POST")?.signal?.aborted).toBe(true)
  })

  it("asks in its own dialog before it opens a link the page gives, naming the plugin and the address", async () => {
    const opened = vi.spyOn(window, "open").mockReturnValue(null)
    const asked = vi.spyOn(window, "confirm")
    const { ask, replies } = await open()
    const first = ask("open-link", { url: "https://example.com/report?id=1" })
    const dialog = await screen.findByRole("dialog", { name: "Open this link?" })
    expect(dialog.textContent).toContain("Report")
    expect(dialog.textContent).toContain("https://example.com/report?id=1")
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: first, result: null }))
    expect(opened).not.toHaveBeenCalled()
    // The plugin stays open behind it.
    expect(screen.getByRole("dialog", { name: "Report" })).toBeTruthy()

    const second = ask("open-link", { url: "https://example.com/report?id=2" })
    fireEvent.click(await screen.findByRole("button", { name: "Open link" }))
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: second, result: null }))
    expect(opened).toHaveBeenCalledWith("https://example.com/report?id=2", "_blank", "noopener,noreferrer")
    expect(asked).not.toHaveBeenCalled()
  })

  it("opens no dialog for what is not a web address", async () => {
    const { ask, replies } = await open()
    const id = ask("open-link", { url: "javascript:alert(1)" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id, result: null }))
    expect(screen.queryByRole("dialog", { name: "Open this link?" })).toBeNull()
  })

  it("opens the entry's page with its view", async () => {
    const { frame } = await open(undefined, { label: "Notes", page: "lib/notes.html", view: "notes" })
    expect(requests[0].url).toBe("/api/agents/t%201/plugins/report/page?page=lib%2Fnotes.html")
    expect(frame.srcdoc).toContain("view: &quot;notes&quot;,")
    expect(screen.getByRole("dialog", { name: "Notes" }).textContent).toContain("Plugin Report")
  })

  it("reads the plugin's records and files for the page", async () => {
    const { ask, replies } = await open()
    const list = ask("records.list", { since: "rec_1", limit: 10 })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: list, result: [{ id: "rec_2", tool: "note", input: { text: "new" } }] }))
    expect(requests.some((request) => request.url.endsWith("/plugins/report/records?since=rec_1&limit=10"))).toBe(true)
    const one = ask("records.get", { id: "rec_1" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: one, result: { id: "rec_1", tool: "note", input: { text: "hi" } } }))
    const gone = ask("records.get", { id: "gone" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: gone, result: null }))
    const file = ask("files.get", { id: "file_1" })
    await waitFor(() => expect(replies.some((reply) => (reply as { id: number }).id === file)).toBe(true))
    const blob = (replies.find((reply) => (reply as { id: number }).id === file) as { result: Blob }).result
    expect(blob.type).toBe("image/png")
    expect(await blob.text()).toBe("PNG")
  })

  it("gives the page an address to stream a file from, at Legato's stream route only", async () => {
    const { ask, replies } = await open()
    const stream = ask("files.stream", { id: "clip_1" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: stream,
      result: { url: `${window.location.origin}/plugin-media/abc`, media_type: "video/mp4", size: 20, expires_at: "2026-12-10T10:00:00Z" } }))
    expect(requests.find((request) => request.method === "POST")?.url).toBe("/api/agents/t%201/plugins/report/files/clip_1/stream")
    const elsewhere = ask("files.stream", { id: "elsewhere" })
    await waitFor(() => expect(replies).toContainEqual({ jsonrpc: "2.0", id: elsewhere, error: { message: "Legato gave no address to stream the file from" } }))
  })

  it("lets the page stream media from Legato's stream route, and nothing else", async () => {
    const { frame } = await open()
    expect(frame.srcdoc).toContain(`media-src data: blob: ${window.location.origin}/plugin-media/;`)
  })

  it("tells the page when its plugin keeps a record for this agent", async () => {
    const { replies } = await open()
    const push = (message: WSMessage) => act(() => { for (const handler of sockets.handlers) handler(message) })
    push({ type: "plugin_records_changed", task_id: "other", plugin: "report" })
    push({ type: "plugin_records_changed", task_id: "t 1", plugin: "scope" })
    expect(replies).toEqual([])
    push({ type: "plugin_records_changed", task_id: "t 1", plugin: "report" })
    expect(replies).toEqual([{ jsonrpc: "2.0", method: "event", params: { name: "records" } }])
  })

  it("closes when the page asks", async () => {
    const onClose = vi.fn()
    const { ask } = await open(onClose)
    ask("close")
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
  })
})

describe("buildPluginDocument", () => {
  it("puts the policy and the API before anything of the page's", () => {
    const outer = new DOMParser().parseFromString(buildPluginDocument(`<html><head><title>"T"</title></head><body>x</body></html>`), "text/html")
    const page = outer.querySelector("iframe")!
    expect(page.getAttribute("sandbox")).toBe("allow-scripts")
    const inner = new DOMParser().parseFromString(page.getAttribute("srcdoc")!, "text/html")
    expect(inner.head.firstElementChild?.getAttribute("http-equiv")).toBe("Content-Security-Policy")
    for (const doc of [outer, inner]) {
      const policy = doc.querySelector("meta[http-equiv]")!.getAttribute("content")!
      expect(policy).toContain("default-src 'none'")
      expect(policy).toContain("connect-src 'none'")
      expect(policy).not.toContain("https:")
    }
    expect(inner.title).toBe(`"T"`)
  })

  it("allows media from the stream route it is given, and from nowhere else", () => {
    const policies = (media: string | null) => {
      const outer = new DOMParser().parseFromString(buildPluginDocument("<p>x</p>", undefined, media), "text/html")
      const inner = new DOMParser().parseFromString(outer.querySelector("iframe")!.getAttribute("srcdoc")!, "text/html")
      return [outer, inner].map((doc) => doc.querySelector("meta[http-equiv]")!.getAttribute("content")!)
    }
    for (const policy of policies("https://legato.local:3000/plugin-media/")) {
      expect(policy).toContain("media-src data: blob: https://legato.local:3000/plugin-media/;")
      expect(policy).toContain("connect-src 'none'")
      expect(policy).toContain("img-src data: blob:;")
    }
    for (const media of [null, "https://legato.local:3000/", "https://x/plugin-media/; script-src *"]) {
      for (const policy of policies(media)) expect(policy).toContain("media-src data: blob:;")
    }
  })
})

// The page's own script, run on a stand-in window: what window.legato
// does with Legato's messages.
function runBootstrap(view?: string) {
  const inner = new DOMParser().parseFromString(new DOMParser().parseFromString(buildPluginDocument("<p>x</p>", view), "text/html").querySelector("iframe")!.getAttribute("srcdoc")!, "text/html")
  const script = inner.querySelector("script")!.textContent!
  const sent: { id?: number; method: string; params: Record<string, unknown> }[] = []
  const parent = { postMessage: (message: { id?: number; method: string; params: Record<string, unknown> }) => sent.push(message) }
  const listeners: ((event: { source: unknown; data: unknown }) => void)[] = []
  const page = { addEventListener: (type: string, listener: (event: { source: unknown; data: unknown }) => void) => { if (type === "message") listeners.push(listener) } }
  const doc = { addEventListener: () => {} }
  new Function("window", "parent", "addEventListener", "document", "navigator", script)(page, parent, page.addEventListener, doc, {})
  const legato = (page as unknown as { legato: Record<string, unknown> }).legato
  const tell = (data: unknown) => listeners.forEach((listener) => listener({ source: parent, data }))
  return { legato, sent, tell }
}

describe("the page's API", () => {
  it("is version 2, with the entry's view", () => {
    expect(runBootstrap("notes").legato).toMatchObject({ version: 2, view: "notes" })
    expect(runBootstrap().legato.view).toBeNull()
  })

  it("asks Legato for records and hears of new ones", async () => {
    const { legato, sent, tell } = runBootstrap()
    const records = legato.records as { list: (options?: object) => Promise<unknown> }
    const listed = records.list({ since: "rec_1" })
    expect(sent[0]).toMatchObject({ method: "records.list", params: { since: "rec_1" } })
    tell({ jsonrpc: "2.0", id: sent[0].id, result: [{ id: "rec_2" }] })
    await expect(listed).resolves.toEqual([{ id: "rec_2" }])
    const heard = vi.fn()
    const stop = (legato.on as (name: string, callback: () => void) => () => void)("records", heard)
    tell({ jsonrpc: "2.0", method: "event", params: { name: "records" } })
    expect(heard).toHaveBeenCalledTimes(1)
    stop()
    tell({ jsonrpc: "2.0", method: "event", params: { name: "records" } })
    expect(heard).toHaveBeenCalledTimes(1)
  })
})

const scope: AgentPlugin = {
  name: "scope", label: "Latest", description: "Scope's notes", missing: [],
  entries: [{ label: "Latest", page: "index.html", view: "latest", badge: 3 }, { label: "Settings", page: "settings.html", badge: 0 }, { label: "Inbox", page: "index.html", badge: "new" }],
}

describe("PluginsButton", () => {
  it("is a menu even for one plugin, whose button is its one entry", async () => {
    const onOpen = vi.fn()
    render(<PluginsButton items={[plugin]} onOpen={onOpen} />)
    expect(screen.queryByRole("button", { name: "Report" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Plugins" }))
    expect(screen.queryByRole("group")).toBeNull()
    fireEvent.click(await screen.findByRole("menuitem", { name: "Report" }))
    expect(onOpen).toHaveBeenLastCalledWith("report", 0)
  })

  it("groups the entries of several plugins under their names, with their badges", async () => {
    const onOpen = vi.fn()
    render(<PluginsButton items={[plugin, scope]} onOpen={onOpen} />)
    fireEvent.click(screen.getByRole("button", { name: "Plugins" }))
    const group = await screen.findByRole("group", { name: "scope" })
    expect(screen.getByRole("group", { name: "report" }).textContent).toContain("Report")
    expect(screen.getByRole("menuitem", { name: "Latest (3)" })).toBeTruthy()
    // A zero is no badge.
    expect(screen.getByRole("menuitem", { name: "Settings" })).toBeTruthy()
    expect(screen.getByRole("menuitem", { name: "Inbox (new)" })).toBeTruthy()
    expect(group.querySelectorAll("[role=menuitem]")).toHaveLength(3)
    fireEvent.click(screen.getByRole("menuitem", { name: "Inbox (new)" }))
    expect(onOpen).toHaveBeenLastCalledWith("scope", 2)
  })
})
