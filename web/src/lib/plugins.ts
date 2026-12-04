import { contentPolicy, themeStyle, withLead } from "./agentUi"
import { apiFetch } from "./api"
import { ok } from "./responseBody"
import { listFolderItems, setFolderItemEnabled } from "./folderItems"
import type { ManagedHookRequirement } from "./managedHooks"

// Plugins: folders in Legato's plugins folder that each add a button to an
// agent's view. It opens the plugin's own page in a large modal, in a frame
// that can reach nothing but Legato's answers to it. See docs/ai/plugins.md.

// A plugin as Settings lists it.
export interface Plugin {
  name: string
  description: string
  label: string
  actions: { name: string; timeout: number }[]
  path: string
  // Why the folder is not a usable plugin; absent when it is.
  error?: string
  enabled: boolean
  requirements: ManagedHookRequirement[]
}

// A plugin an agent's view offers; missing is what its actions need and the
// host lacks.
export interface AgentPlugin {
  name: string
  label: string
  description: string
  missing: string[]
}

const settingsPath = "/api/settings/plugins"

export async function listPlugins(baseUrl: string): Promise<{ dir: string; plugins: Plugin[] }> {
  const { dir, items } = await listFolderItems<Plugin>(baseUrl, settingsPath, "plugins")
  return { dir, plugins: items }
}

export function setPluginEnabled(baseUrl: string, name: string, enabled: boolean): Promise<Plugin> {
  return setFolderItemEnabled<Plugin>(baseUrl, settingsPath, name, enabled)
}

const agentPath = (taskId: string) => `/api/agents/${encodeURIComponent(taskId)}/plugins`

export async function fetchAgentPlugins(baseUrl: string, taskId: string): Promise<AgentPlugin[]> {
  const body = await (await ok(await apiFetch(baseUrl, agentPath(taskId)))).json()
  return Array.isArray(body?.plugins) ? body.plugins : []
}

export async function fetchPluginPage(baseUrl: string, taskId: string, name: string): Promise<string> {
  const body = await (await ok(await apiFetch(baseUrl, `${agentPath(taskId)}/${encodeURIComponent(name)}/page`))).json()
  return typeof body?.html === "string" ? body.html : ""
}

const asText = (value: unknown) => (typeof value === "string" ? value : "")

interface PageCall {
  params: Record<string, unknown>
  // Fetches a path below the plugin's own.
  fetch: (path: string, init?: RequestInit) => Promise<Response>
}

const sent = (method: string, body: unknown): RequestInit => ({ method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })
const valuePath = ({ params }: PageCall) => `/values/${encodeURIComponent(asText(params.key))}`
const read = async (response: Promise<Response>) => (await ok(await response)).json()

// What a plugin's page may ask for, by method.
const answers: Record<string, (call: PageCall) => Promise<unknown>> = {
  "context": ({ params, fetch }) => read(fetch(`/context?from=${params.from === "start" ? "start" : "base"}`)),
  "run": ({ params, fetch }) => read(fetch(`/actions/${encodeURIComponent(asText(params.action))}`, sent("POST", { args: params.args ?? {} }))),
  "values.list": async ({ fetch }) => (await read(fetch("/values"))).values,
  "values.get": async (call) => {
    const response = await call.fetch(valuePath(call))
    if (response.status === 404) return null
    const { value, updated_at } = await (await ok(response)).json()
    return { value, updated_at }
  },
  "values.set": async (call) => ({ updated_at: (await read(call.fetch(valuePath(call), sent("PUT", call.params.value ?? null)))).updated_at }),
  "values.remove": async (call) => {
    await read(call.fetch(valuePath(call), { method: "DELETE" }))
    return null
  },
}

// answerPlugin answers one request of a plugin's page. signal ends when the
// modal closes, which stops an action that still runs.
export async function answerPlugin(baseUrl: string, taskId: string, name: string, method: string, params: Record<string, unknown>, signal: AbortSignal): Promise<unknown> {
  if (!Object.hasOwn(answers, method)) throw new Error(`legato has no ${method}`)
  const base = `${agentPath(taskId)}/${encodeURIComponent(name)}`
  return answers[method]({ params, fetch: (path, init) => apiFetch(baseUrl, base + path, { ...init, signal }) })
}

// The script a plugin's page starts with: window.legato, its API. run asks
// for a press in the page first, so that opening the page never runs an
// action. A web link in the page asks the person before it opens.
const PAGE_BOOTSTRAP = `(function () {
  var waiting = {}, next = 1
  function ask(method, params) {
    return new Promise(function (resolve, reject) {
      var id = next++
      waiting[id] = { resolve: resolve, reject: reject }
      parent.postMessage({ jsonrpc: "2.0", id: id, method: method, params: params || {} }, "*")
    })
  }
  addEventListener("message", function (event) {
    var data = event.data
    if (event.source !== parent || !data || data.jsonrpc !== "2.0" || !waiting[data.id]) return
    var call = waiting[data.id]
    delete waiting[data.id]
    if (data.error) call.reject(new Error(String(data.error.message)))
    else call.resolve(data.result)
  })
  window.legato = Object.freeze({
    version: 1,
    context: function (options) { return ask("context", { from: options && options.from }) },
    run: function (action, args) {
      if (navigator.userActivation && !navigator.userActivation.isActive) {
        return Promise.reject(new Error("an action runs only when the person presses something"))
      }
      return ask("run", { action: action, args: args })
    },
    values: Object.freeze({
      list: function () { return ask("values.list") },
      get: function (key) { return ask("values.get", { key: key }) },
      set: function (key, value) { return ask("values.set", { key: key, value: value }) },
      remove: function (key) { return ask("values.remove", { key: key }) }
    }),
    openLink: function (url) { return ask("open-link", { url: url }) },
    close: function () { return ask("close") }
  })
  document.addEventListener("click", function (event) {
    if (event.defaultPrevented || event.button !== 0) return
    var link = event.target && event.target.closest ? event.target.closest("a[href]") : null
    if (!link) return
    var href = link.getAttribute("href") || ""
    if (href.charAt(0) === "#") return
    event.preventDefault()
    if (/^https?:/i.test(href)) window.legato.openLink(href)
  })
  document.addEventListener("keydown", function (event) {
    if (event.key === "Escape" && !event.defaultPrevented) window.legato.close()
  })
})()`

// The outer frame passes messages between Legato and the page. It exists for
// its own policy: frame-src 'none' there keeps the page from taking its frame
// to another address, the one way out of a sandboxed frame that a policy
// inside the page cannot close.
const RELAY = `addEventListener("message", function (event) {
  var page = document.getElementById("page").contentWindow
  if (event.source === page) parent.postMessage(event.data, "*")
  else if (event.source === parent) page.postMessage(event.data, "*")
})`

// The page's own files were put in as data: URLs, its scripts and styles too.
// Nothing is loaded from the network.
export function pluginPolicy(): string {
  return contentPolicy([]).replace("script-src 'unsafe-inline'", "script-src 'unsafe-inline' data:").replace("style-src 'unsafe-inline'", "style-src 'unsafe-inline' data:")
}

const escapeAttribute = (text: string) => text.replaceAll("&", "&amp;").replaceAll('"', "&quot;")

// buildPluginDocument is a plugin's page as the modal's frame draws it: the
// page with its policy, Legato's theme variables and window.legato first in
// its head, inside the outer frame.
export function buildPluginDocument(html: string): string {
  const policy = `<meta http-equiv="Content-Security-Policy" content="${pluginPolicy()}"><meta name="referrer" content="no-referrer">`
  const lead = `${policy}<style>${themeStyle(true)}</style><script>${PAGE_BOOTSTRAP}</script>`
  const page = withLead(html, lead)
  return `<!doctype html><html><head>${policy}<style>html,body{margin:0;height:100%;overflow:hidden}iframe{display:block;width:100%;height:100%;border:0}</style></head>`
    + `<body><iframe id="page" title="Plugin" sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="${escapeAttribute(page)}"></iframe><script>${RELAY}</script></body></html>`
}
