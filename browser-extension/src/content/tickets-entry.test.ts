// @vitest-environment jsdom
// @vitest-environment-options {"url":"https://burnlite.test/project/0b7c6c1e"}
import { afterEach, expect, it, vi } from "vitest"

const providers = [
  { name: "jira", label: "Jira", web_origin: "https://example.atlassian.net", key_pattern: "^[A-Z][A-Z0-9_]*-[0-9]+$" },
  { name: "burnlite", label: "Burnlite", web_origin: "https://burnlite.test", key_pattern: "^[A-Z][A-Z0-9_]*-[0-9]+$" },
]

const drawer = (key: string) => `<div data-testid="task-drawer"><div><span data-testid="item-key">${key}</span></div></div>`

afterEach(() => {
  document.body.replaceChildren()
  vi.unstubAllGlobals()
  vi.resetModules()
})

function stubChrome(stored: Record<string, unknown>) {
  const listeners: Array<(message: unknown, sender: unknown, respond: (answer: unknown) => void) => unknown> = []
  const runtime = {
    id: "",
    sendMessage: vi.fn().mockResolvedValue(undefined),
    onMessage: { addListener: (listener: (typeof listeners)[number]) => listeners.push(listener) },
  }
  vi.stubGlobal("chrome", { runtime, storage: { local: { get: vi.fn().mockResolvedValue(stored) } } })
  const ask = (): unknown => {
    let answer: unknown
    for (const listener of listeners) listener({ type: "legato:pageKey" }, {}, (value) => { answer = value })
    return answer
  }
  return { runtime, ask }
}

it("draws nothing on the page, and tells the sidebar the drawer's ticket", async () => {
  const { runtime, ask } = stubChrome({ ticketProviders: providers })
  document.body.innerHTML = drawer("EST-42")

  const module = await import("./tickets")
  await module.initializeTicketContentScript(document, window, runtime)

  expect(document.querySelector("[data-legato-fab], #legato-ticket-action, #legato-ticket-inline")).toBeNull()
  expect(ask()).toEqual({ key: "EST-42" })
})

it("says when the drawer moves to another ticket, and when it closes", async () => {
  const { runtime, ask } = stubChrome({ ticketProviders: providers })
  document.body.innerHTML = drawer("EST-42")
  const module = await import("./tickets")
  await module.initializeTicketContentScript(document, window, runtime)

  document.body.innerHTML = drawer("EST-43")
  await vi.waitFor(() => expect(runtime.sendMessage).toHaveBeenCalledWith({ type: "legato:pageKeyChanged", key: "EST-43" }))
  expect(ask()).toEqual({ key: "EST-43" })

  document.body.replaceChildren()
  await vi.waitFor(() => expect(runtime.sendMessage).toHaveBeenCalledWith({ type: "legato:pageKeyChanged", key: null }))
})

it("listens for nothing on a site no stored provider names", async () => {
  const { runtime, ask } = stubChrome({ ticketProviders: [providers[0]] })
  const module = await import("./tickets")
  await module.initializeTicketContentScript(document, window, runtime)
  expect(ask()).toBeUndefined()
})
