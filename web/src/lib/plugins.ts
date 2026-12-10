import { contentPolicy, themeStyle, withLead } from "./agentUi"
import { apiFetch } from "./api"
import { ok } from "./responseBody"
import { listFolderItems, setFolderItemEnabled } from "./folderItems"
import type { ManagedHookRequirement } from "./managedHooks"

// Plugins: folders in Legato's plugins folder, or built into Legato, that
// add entries to the Plugins menu of an agent's view and tools for agents.
// An entry opens the plugin's own page in a large modal, in a frame that can
// reach nothing but Legato's answers to it. See docs/ai/plugins.md.

// An entry of the Plugins menu. badge is what the plugin counts for the
// agent's task: a number, or a short word.
export interface PluginEntry {
  label: string
  page: string
  view?: string
  badge?: number | string
}

// A plugin as Settings lists it.
export interface Plugin {
  name: string
  description: string
  label: string
  entries?: PluginEntry[]
  // The tools it adds for agents, by the name they see, and what a call does.
  tools?: { name: string; handler: string }[]
  actions: { name: string; timeout: number }[]
  path: string
  // Why the folder is not a usable plugin; absent when it is.
  error?: string
  enabled: boolean
  // Legato ships it; it starts off.
  builtin?: boolean
  // One of the plugins folder that hides a built-in of the same name.
  overrides_builtin?: boolean
  requirements: ManagedHookRequirement[]
}

// A plugin an agent's view offers; missing is what its actions need and the
// host lacks.
export interface AgentPlugin {
  name: string
  label: string
  description: string
  missing: string[]
  entries?: PluginEntry[]
}

// entriesOf is a plugin's menu entries; a Legato from before entries gave
// the one button.
export function entriesOf(plugin: AgentPlugin): PluginEntry[] {
  return plugin.entries && plugin.entries.length > 0 ? plugin.entries : [{ label: plugin.label, page: "" }]
}

// A badge worth showing: not a zero, not nothing.
export function shownBadge(badge: PluginEntry["badge"]): string | null {
  if (typeof badge === "number") return badge > 0 ? String(badge) : null
  return typeof badge === "string" && badge !== "" ? badge : null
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

export async function fetchPluginPage(baseUrl: string, taskId: string, name: string, page = ""): Promise<string> {
  const query = page ? `?page=${encodeURIComponent(page)}` : ""
  const body = await (await ok(await apiFetch(baseUrl, `${agentPath(taskId)}/${encodeURIComponent(name)}/page${query}`))).json()
  return typeof body?.html === "string" ? body.html : ""
}

const asText = (value: unknown) => (typeof value === "string" ? value : "")

interface PageCall {
  params: Record<string, unknown>
  // Fetches a path below the plugin's own.
  fetch: (path: string, init?: RequestInit) => Promise<Response>
  // The server the page talks to (the page's own when empty).
  baseUrl: string
}

// Where the server streams a plugin's file from a short-lived address
// (server.PluginMediaRoute). The page's policy allows media from here only.
export const PLUGIN_MEDIA_ROUTE = "/plugin-media/"

// mediaSource is the one place a plugin's page may load media from: the
// stream route of the server it talks to. null for a server that is not a
// web address.
export function mediaSource(baseUrl: string): string | null {
  try {
    const url = new URL(baseUrl || window.location.origin)
    return url.protocol === "https:" || url.protocol === "http:" ? url.origin + PLUGIN_MEDIA_ROUTE : null
  } catch { // codeeval-ignore lost-errors/error-to-success: a server that is no address has no route to allow, which null says
    return null
  }
}

// streamAddress is a stream's address as the server gave it, made absolute
// at that server; it must be on the stream route.
function streamAddress(baseUrl: string, path: unknown): string {
  const source = mediaSource(baseUrl)
  const address = typeof path === "string" && source ? new URL(path, source).href : ""
  if (!source || !address.startsWith(source)) throw new Error("Legato gave no address to stream the file from")
  return address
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
  "records.list": async ({ params, fetch }) => {
    const query = new URLSearchParams()
    if (typeof params.since === "string" && params.since) query.set("since", params.since)
    if (typeof params.limit === "number") query.set("limit", String(params.limit))
    const text = query.toString()
    return (await read(fetch(`/records${text ? `?${text}` : ""}`))).records
  },
  "records.get": async ({ params, fetch }) => {
    const response = await fetch(`/records/${encodeURIComponent(asText(params.id))}`)
    if (response.status === 404) return null
    return (await ok(response)).json()
  },
  // A file's bytes, as a Blob the page makes its own address for: an
  // address made here would be this origin's, which the page cannot load.
  "files.get": async ({ params, fetch }) => {
    const response = await ok(await fetch(`/files/${encodeURIComponent(asText(params.id))}`))
    return new Blob([await response.arrayBuffer()], { type: response.headers.get("Content-Type") ?? "" })
  },
  // A short-lived address a video or audio element can stream the file
  // from, with ranges, so it plays at once and seeks: the page's policy
  // allows media from the stream route only (LEG-1045).
  "files.stream": async ({ params, fetch, baseUrl }) => {
    const body = await read(fetch(`/files/${encodeURIComponent(asText(params.id))}/stream`, { method: "POST" }))
    return { url: streamAddress(baseUrl, body?.url), media_type: asText(body?.media_type), size: typeof body?.size === "number" ? body.size : 0, expires_at: asText(body?.expires_at) }
  },
}

// answerPlugin answers one request of a plugin's page. signal ends when the
// modal closes, which stops an action that still runs.
export async function answerPlugin(baseUrl: string, taskId: string, name: string, method: string, params: Record<string, unknown>, signal: AbortSignal): Promise<unknown> {
  if (!Object.hasOwn(answers, method)) throw new Error(`legato has no ${method}`)
  const base = `${agentPath(taskId)}/${encodeURIComponent(name)}`
  return answers[method]({ params, baseUrl, fetch: (path, init) => apiFetch(baseUrl, base + path, { ...init, signal }) })
}

// The script a plugin's page starts with: window.legato, its API. run asks
// for a press in the page first, so that opening the page never runs an
// action. A web link in the page asks the person before it opens. Legato
// tells the page of events (records) with a message that has no id.
const PAGE_BOOTSTRAP = `(function () {
  var waiting = {}, next = 1, listeners = {}
  function ask(method, params) {
    return new Promise(function (resolve, reject) {
      var id = next++
      waiting[id] = { resolve: resolve, reject: reject }
      parent.postMessage({ jsonrpc: "2.0", id: id, method: method, params: params || {} }, "*")
    })
  }
  addEventListener("message", function (event) {
    var data = event.data
    if (event.source !== parent || !data || data.jsonrpc !== "2.0") return
    if (data.method === "event" && data.id === undefined) {
      var name = data.params && data.params.name
      ;(listeners[name] || []).slice().forEach(function (callback) {
        try { callback(data.params) } catch (error) { setTimeout(function () { throw error }) }
      })
      return
    }
    if (!waiting[data.id]) return
    var call = waiting[data.id]
    delete waiting[data.id]
    if (data.error) call.reject(new Error(String(data.error.message)))
    else call.resolve(data.result)
  })
  window.legato = Object.freeze({
    version: 2,
    view: VIEW,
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
    records: Object.freeze({
      list: function (options) { return ask("records.list", { since: options && options.since, limit: options && options.limit }) },
      get: function (id) { return ask("records.get", { id: id }) }
    }),
    files: Object.freeze({
      blob: function (id) { return ask("files.get", { id: id }) },
      url: function (id) { return ask("files.get", { id: id }).then(function (blob) { return URL.createObjectURL(blob) }) },
      stream: function (id) { return ask("files.stream", { id: id }) }
    }),
    on: function (name, callback) {
      ;(listeners[name] = listeners[name] || []).push(callback)
      return function () { listeners[name] = (listeners[name] || []).filter(function (other) { return other !== callback }) }
    },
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
// Nothing else is loaded from the network but media from media, the stream
// route of Legato's server (mediaSource): an address there works only with a
// token Legato gave the page for one of its files.
export function pluginPolicy(media: string | null = null): string {
  const policy = contentPolicy([]).replace("script-src 'unsafe-inline'", "script-src 'unsafe-inline' data:").replace("style-src 'unsafe-inline'", "style-src 'unsafe-inline' data:")
  return media && /^https?:\/\/[^\s;,'"]+\/plugin-media\/$/.test(media) ? policy.replace("media-src data: blob:", `media-src data: blob: ${media}`) : policy
}

const escapeAttribute = (text: string) => text.replaceAll("&", "&amp;").replaceAll('"', "&quot;")

// The view a menu entry names, as a script literal.
const viewLiteral = (view: string | undefined) => JSON.stringify(view ?? null).replaceAll("<", "\\u003c")

// buildPluginDocument is a plugin's page as the modal's frame draws it: the
// page with its policy, Legato's theme variables and window.legato first in
// its head, inside the outer frame. view is what the menu entry names, as
// legato.view; media is where the page may stream its files from
// (mediaSource). Both frames have the policy: a srcdoc frame keeps its
// parent's as well as its own.
export function buildPluginDocument(html: string, view?: string, media: string | null = null): string {
  const policy = `<meta http-equiv="Content-Security-Policy" content="${pluginPolicy(media)}"><meta name="referrer" content="no-referrer">`
  const lead = `${policy}<style>${themeStyle(true)}</style><script>${PAGE_BOOTSTRAP.replace("VIEW", () => viewLiteral(view))}</script>`
  const page = withLead(html, lead)
  return `<!doctype html><html><head>${policy}<style>html,body{margin:0;height:100%;overflow:hidden}iframe{display:block;width:100%;height:100%;border:0}</style></head>`
    + `<body><iframe id="page" title="Plugin" sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="${escapeAttribute(page)}"></iframe><script>${RELAY}</script></body></html>`
}
