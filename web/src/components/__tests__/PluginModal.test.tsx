import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

import { PluginModal } from "../PluginModal"
import { PluginsButton } from "../PluginsButton"
import { buildPluginDocument, type AgentPlugin } from "../../lib/plugins"

const plugin: AgentPlugin = { name: "report", label: "Report", description: "A report", missing: [] }
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })

let requests: { method: string; url: string; body?: unknown; signal?: AbortSignal | null }[]
let hold: (() => void) | null

beforeEach(() => {
  requests = []
  hold = null
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    requests.push({ method: init?.method ?? "GET", url: String(url), body: init?.body ? JSON.parse(String(init.body)) : undefined, signal: init?.signal })
    if (String(url).endsWith("/page")) return json({ html: "<h1>Report</h1>" })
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

async function open(onClose = () => {}) {
  const view = render(<QueryClientProvider client={createQueryClient()}><PluginModal agentId="t 1" title="Login" plugin={plugin} onClose={onClose} /></QueryClientProvider>)
  const frame = await screen.findByTitle<HTMLIFrameElement>("Plugin: Report")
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
})

describe("PluginsButton", () => {
  it("opens the one plugin, or a menu of several", async () => {
    const onOpen = vi.fn()
    const { rerender } = render(<PluginsButton items={[plugin]} onOpen={onOpen} />)
    fireEvent.click(screen.getByRole("button", { name: "Report" }))
    expect(onOpen).toHaveBeenLastCalledWith("report")
    rerender(<PluginsButton items={[plugin, { ...plugin, name: "scope", label: "Scope" }]} onOpen={onOpen} />)
    fireEvent.click(screen.getByRole("button", { name: "Plugins (2)" }))
    fireEvent.click(await screen.findByRole("menuitem", { name: /Scope/ }))
    expect(onOpen).toHaveBeenLastCalledWith("scope")
  })
})
