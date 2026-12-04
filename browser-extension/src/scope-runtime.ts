// Scope in the service worker: its keyboard command, the sidebar's Scope
// section, the script registrations, and the messages of the options page
// and the content script.
import { LegatoClient } from "./legato"
import { warnFailure } from "./log"
import { hasOriginPermission } from "./permissions"
import { handleScopeAction, type ScopeActionResult } from "./scope-action"
import { createScopeLive, type LiveSocket } from "./scope-live"
import { scopeOriginOf, scopeOrigins } from "./scope-origins"
import { draftsKey } from "./scope-drafts"
import { SCOPE_MENU, SCOPE_MENU_TITLE } from "./scope-menu"
import { cropScreenshot } from "./scope-screenshot"
import { fetchTextOn } from "./scope-source/fetch-text"
import { resolvePinSource } from "./scope-source/lookup"
import { createScopeMessageHandler } from "./scope-service"
import { loadConfig } from "./storage"
import { hostPatternFor, normalizeTicketProviders, TICKET_PROVIDERS_KEY } from "./ticket-providers"

// An origin's access is given back on Remove, unless the extension still
// needs it for Legato itself or for a ticket site.
async function releasePermission(origin: string): Promise<void> {
  // codeeval-ignore lost-errors/error-to-success: loadConfig throws only for a stored address that is not a valid origin, which names no origin to keep
  const config = await loadConfig().catch(() => undefined)
  if (config && new URL(config.baseUrl).origin === origin) return
  const providers = normalizeTicketProviders((await chrome.storage.local.get(TICKET_PROVIDERS_KEY))[TICKET_PROVIDERS_KEY])
  if (providers.some((provider) => provider.web_origin === origin)) return
  // The site is removed either way; the access Chrome kept is reported.
  await chrome.permissions.remove({ origins: [hostPatternFor(origin)] }).catch(warnFailure(`Legato Scope could not give back access to ${origin}`))
}

// Pin mode is toggled in the tab. A tab that was open before the script was
// registered has no script yet, so it is put there first.
async function toggleInTab(tabId: number, force?: boolean): Promise<unknown> {
  const message = { type: "scopeTogglePin", force }
  try {
    return await chrome.tabs.sendMessage(tabId, message)
  } catch {
    await chrome.scripting.executeScript({ target: { tabId }, files: ["scope.js"] })
    return chrome.tabs.sendMessage(tabId, message)
  }
}

function problemOf(result: ScopeActionResult): string {
  switch (result.kind) {
    case "denied": return `Chrome did not allow Scope on ${result.origin}.`
    case "error": return `Scope could not start on ${result.origin}: ${result.message}`
    case "unsupported": return "Scope works on http and https pages only."
    default: return ""
  }
}

// The button says what went wrong on its badge and its tooltip.
function report(tabId: number | undefined, result: ScopeActionResult): void {
  if (tabId === undefined) return
  const problem = problemOf(result)
  // A tab that has closed has no badge; the problem then reaches the console only.
  const warnBadge = warnFailure(`Legato Scope badge${problem ? ` (${problem})` : ""}`)
  void chrome.action.setBadgeText({ tabId, text: problem ? "!" : "" }).catch(warnBadge)
  if (problem) void chrome.action.setTitle({ tabId, title: problem }).catch(warnBadge)
}

// The configured Legato, once the person has let the extension reach it.
async function legato(): Promise<{ baseUrl: string; token: string; client: LegatoClient }> {
  const config = await loadConfig()
  if (!(await hasOriginPermission(config.baseUrl))) throw new Error("Open extension options and grant access to the configured Legato origin")
  return { baseUrl: config.baseUrl, token: config.token, client: new LegatoClient(config.baseUrl, config.token) }
}

const live = createScopeLive({
  target: legato,
  connect: (url) => new WebSocket(url) as unknown as LiveSocket,
  fetchPins: async (origin) => (await legato()).client.listScopePins(origin),
  notify: (tabId, message) => chrome.tabs.sendMessage(tabId, message),
  setTimeout: (callback, ms) => setTimeout(callback, ms) as unknown as number,
  clearTimeout: (id) => clearTimeout(id),
  setInterval: (callback, ms) => setInterval(callback, ms) as unknown as number,
  clearInterval: (id) => clearInterval(id),
})

export const handleScopeMessage = createScopeMessageHandler({
  get extensionUrl() { return chrome.runtime.getURL("") },
  origins: scopeOrigins,
  releasePermission,
  captureTab: (windowId) => chrome.tabs.captureVisibleTab(windowId, { format: "png" }),
  crop: cropScreenshot,
  // scope-source.js is the MAIN-world reader's bundle; its last expression
  // is what it read, which executeScript answers.
  readComponent: async (tabId, frameId) => {
    const [result] = await chrome.scripting.executeScript({ target: { tabId, frameIds: [frameId] }, world: "MAIN", files: ["scope-source.js"] })
    return result?.result
  },
  resolveSource: (reading, origin) => resolvePinSource(reading, { origin, fetchText: fetchTextOn(origin) }),
  legato: async () => {
    const { baseUrl, client } = await legato()
    return { baseUrl, api: client }
  },
  live,
  get storage() { return chrome.storage.local },
})

// The Scope section of the sidebar: how Scope stands on the tab's site. It
// starts nothing: a click in the sidebar gives no activeTab, so pins made
// in a pin mode it started would have no screenshot. Pin mode starts on the
// page, from the shortcut or the page's context menu, which give it.
export type ScopePanelState = { origin: string; allowed: boolean; pinMode: boolean; drafts: number }

async function scopePanelState(tabId: number): Promise<ScopePanelState | null> {
  const tab = await chrome.tabs.get(tabId)
  const origin = scopeOriginOf(tab.url)
  if (!origin) return null
  const allowed = await scopeOrigins.isAllowed(origin)
  let pinMode = false
  if (allowed) {
    // codeeval-ignore lost-errors/error-to-success: a tab with no Scope script yet (opened before it was registered) is not in pin mode
    const answer = await chrome.tabs.sendMessage(tabId, { type: "scopePinState" }).catch(() => undefined) as { pinMode?: unknown } | undefined
    pinMode = answer?.pinMode === true
  }
  const drafts = (await chrome.storage.local.get(draftsKey(origin)))[draftsKey(origin)]
  return { origin, allowed, pinMode, drafts: Array.isArray(drafts) ? drafts.length : 0 }
}

export async function handleScopePanel(message: unknown): Promise<{ ok: true; scope: ScopePanelState | null } | { ok: false; error: string }> {
  const request = (message ?? {}) as { action?: unknown; tabId?: unknown }
  try {
    if (!Number.isSafeInteger(request.tabId)) throw new Error("A tab is required")
    if (request.action !== "state") throw new Error("Unsupported Scope action")
    return { ok: true, scope: await scopePanelState(request.tabId as number) }
  } catch (error) {
    return { ok: false, error: error instanceof Error ? error.message : String(error) }
  }
}

// What allows a site or toggles pin mode: the command (Alt+Shift+P) and
// the page's context menu. Both grant activeTab, which a pin's screenshot
// needs, as the toolbar button did before it opened the sidebar.
export const SCOPE_COMMAND = "scope-pin-mode"

function runScopeAction(tab: chrome.tabs.Tab): void {
  void handleScopeAction(tab, {
    request: (pattern) => chrome.permissions.request({ origins: [pattern] }),
    isListed: (origin) => scopeOrigins.isAllowed(origin),
    add: (origin) => scopeOrigins.add(origin),
    toggle: toggleInTab,
  }).then((result) => report(tab.id, result))
}

export function startScope(): void {
  chrome.commands.onCommand.addListener((command, tab) => {
    if (command === SCOPE_COMMAND && tab) runScopeAction(tab)
  })
  chrome.runtime.onInstalled.addListener(() => {
    chrome.contextMenus.create({ id: SCOPE_MENU, title: SCOPE_MENU_TITLE, contexts: ["page", "frame", "selection", "link", "image"], documentUrlPatterns: ["http://*/*", "https://*/*"] }, () => void chrome.runtime.lastError)
  })
  chrome.contextMenus.onClicked.addListener((info, tab) => {
    if (info.menuItemId === SCOPE_MENU && tab) runScopeAction(tab)
  })
  const sync = (): void => {
    void scopeOrigins.list().catch(warnFailure("Legato Scope sites"))
  }
  chrome.runtime.onInstalled.addListener(sync)
  chrome.runtime.onStartup.addListener(sync)
  chrome.permissions.onAdded.addListener(sync)
  chrome.permissions.onRemoved.addListener(sync)
  chrome.tabs.onRemoved.addListener((tabId) => live.unwatch(tabId))
}
