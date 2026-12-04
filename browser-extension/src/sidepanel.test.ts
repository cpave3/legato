// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"

const PR = "https://github.com/cpave3/legato/pull/567"
const page = {
  kind: { id: "github.pr", site: "GitHub", label: "Pull request", plural: "pull requests" },
  id: "cpave3/legato #567",
  values: [{ name: "repo", type: "string", value: "cpave3/legato" }],
  runs: [{ id: "wr-1", workflow_name: "discuss-pr", workflow_title: "Discuss pull request", inputs_json: "{}", status: "running", current_step_id: "answer", task_id: "wf-card", created_at: "2026-12-04T00:00:00Z" }],
  workflows: [], favorites: [],
}
const runView = {
  run: page.runs[0],
  steps: [{ step_id: "answer", title: "Answer your questions", status: "waiting_agent" }],
  attempts: [{ id: "a1", step_id: "answer", status: "running", agent_id: "LEG-7", task_id: "LEG-7" }],
  artifacts: [],
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetModules()
  document.body.replaceChildren()
})

function stub() {
  const tab = { id: 7, url: PR, title: "PR", windowId: 1, active: true }
  const listeners: { updated: Array<(id: number, change: { url?: string }, t: typeof tab) => void> } = { updated: [] }
  vi.stubGlobal("chrome", {
    storage: {
      local: { get: async () => ({ legatoConfig: { baseUrl: "http://legato.test", token: "t", openImportsInDesktop: false } }) },
      session: { get: async () => ({}), set: async () => {}, remove: async () => {} },
      onChanged: { addListener() {} },
    },
    permissions: { contains: async () => true },
    tabs: {
      get: async () => ({ ...tab }),
      query: async () => [{ ...tab }],
      sendMessage: async () => { throw new Error("Receiving end does not exist") },
      onActivated: { addListener() {} },
      onUpdated: { addListener: (l: (typeof listeners.updated)[number]) => listeners.updated.push(l) },
    },
    windows: { getCurrent: async () => ({ id: 1 }) },
    runtime: { connect: () => ({}), sendMessage: async () => ({ ok: true }), onMessage: { addListener() {} } },
  })
  const sockets: Array<{ url: string; onopen: (() => void) | null; sent: string[] }> = []
  vi.stubGlobal("WebSocket", class { onopen: (() => void) | null = null; onmessage = null; onclose = null; sent: string[] = []; constructor(readonly url: string) { sockets.push(this) } send(data: string) { this.sent.push(data) } close() {} })
  const fetched: string[] = []
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    fetched.push(url)
    const body = url.includes("/api/page?") ? page : url.includes("/api/workflow-runs/") ? runView : url.includes("/chimera/snapshot") ? { messages: [] } : {}
    return new Response(JSON.stringify(body), { status: 200 })
  }))
  document.body.innerHTML = `<div id="app"></div><div id="jump-notice" hidden></div>`
  return { tab, listeners, fetched, sockets }
}

it("talks to the run's live agent, and keeps the run and its draft on a move within the pull request", async () => {
  const { tab, listeners, fetched, sockets } = stub()
  await import("./sidepanel")
  await vi.waitFor(() => expect(document.querySelector("[data-run='wr-1']")).not.toBeNull())

  document.querySelector<HTMLButtonElement>("[data-run='wr-1']")!.click()
  await vi.waitFor(() => expect(document.querySelector("[role='tab']")).not.toBeNull())
  ;[...document.querySelectorAll<HTMLButtonElement>("[role='tab']")].find((b) => b.textContent?.startsWith("Conversation"))!.click()
  // The attempt's agent, not the run's card.
  await vi.waitFor(() => expect(sockets.length).toBeGreaterThan(1))
  for (const socket of sockets) socket.onopen?.()
  await vi.waitFor(() => expect(fetched.some((url) => url.includes("/api/agents/LEG-7/chimera/snapshot"))).toBe(true))
  expect(fetched.some((url) => url.includes("/api/agents/wf-card/"))).toBe(false)

  const box = document.querySelector<HTMLTextAreaElement>("[data-focus='composer']")!
  box.value = "Why the archive filter?"
  box.dispatchEvent(new Event("input"))

  tab.url = `${PR}/files#diff-abc`
  for (const listener of listeners.updated) listener(7, { url: tab.url }, tab)
  await vi.waitFor(() => expect(fetched.filter((url) => url.includes("/api/page?")).length).toBe(2))
  await new Promise((resolve) => setTimeout(resolve, 50))

  expect(document.querySelector(".runh h2")?.textContent).toContain("Discuss pull request")
  expect(document.querySelector<HTMLTextAreaElement>("[data-focus='composer']")?.value).toBe("Why the archive filter?")
})
