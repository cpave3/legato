import type { GitHubPullRequestContext } from "./review-context"
import { LegatoClient } from "./legato"
import { warnFailure } from "./log"
import { badgeOf } from "./page-model"
import { hasOriginPermission } from "./permissions"
import { saveDiscussionDraft } from "./review-context"
import { handleScopeMessage, handleScopePanel, startScope } from "./scope-runtime"
import { isScopeMessage } from "./scope-service"
import { loadConfig } from "./storage"
import { normalizeTicketProviders, TICKET_PROVIDERS_KEY } from "./ticket-providers"
import { syncTicketSites, type TicketSitesResult } from "./ticket-sites"
import { consumeTabCreated, loadWindowHistory, predecessorFor, queueActivation, recordTabCreated } from "./tab-history"
import { handleMarkedTab, stripStreamDeckMarker } from "./tab-reuse"

// The service worker: the toolbar button opens the sidebar (the extension's
// one home, LEG-795); it keeps each tab's badge, the ticket sites' and Scope's
// script registrations, and hands Stream Deck links to an open Legato tab.

export type Badge = ReturnType<typeof badgeOf>

function validGitHubContext(value: unknown): value is GitHubPullRequestContext {
  if (!value || typeof value !== "object") return false
  const candidate = value as Partial<GitHubPullRequestContext>
  return typeof candidate.repository === "string"
    && /^[^/]+\/[^/]+$/.test(candidate.repository)
    && Number.isSafeInteger(candidate.pullRequestNumber)
    && (candidate.pullRequestNumber ?? 0) > 0
}

function validBadge(value: unknown): value is Badge {
  if (!value || typeof value !== "object") return false
  const badge = value as Partial<Badge>
  return typeof badge.text === "string" && badge.text.length <= 4 && typeof badge.title === "string"
    && (badge.tone === null || badge.tone === "needs" || badge.tone === "live")
}

// The badge's colours: Legato's needs-you amber and running green.
const BADGE_COLORS = { needs: "#f0b44c", live: "#3ecf8e" } as const

type BadgeAction = {
  setBadgeText: (details: { tabId: number; text: string }) => Promise<void>
  setBadgeBackgroundColor: (details: { tabId: number; color: string }) => Promise<void>
  setBadgeTextColor?: (details: { tabId: number; color: string }) => Promise<void>
  setTitle: (details: { tabId: number; title: string }) => Promise<void>
}

/** Shows a page's badge on its tab. */
export async function applyBadge(action: BadgeAction, tabId: number, badge: Badge): Promise<void> {
  await action.setBadgeText({ tabId, text: badge.text })
  if (badge.tone) {
    await action.setBadgeBackgroundColor({ tabId, color: BADGE_COLORS[badge.tone] })
    await action.setBadgeTextColor?.({ tabId, color: "#111114" })
  }
  await action.setTitle({ tabId, title: badge.title })
}

/** Whether the service worker asks Legato for a page's badge by itself: a
 * GitHub page or a ticket provider's, which Legato reads. Other pages get a
 * badge only while the sidebar shows them. */
export function readsBadge(url: string | undefined, providerOrigins: string[]): boolean {
  let parsed: URL
  // codeeval-ignore lost-errors/error-to-success: what is not an address is no page Legato reads
  try { parsed = new URL(url ?? "") } catch { return false }
  if (parsed.protocol === "https:" && parsed.hostname === "github.com") return true
  return providerOrigins.includes(parsed.origin)
}

type Dependencies = {
  syncTicketSites: () => Promise<TicketSitesResult>
  applyBadge: (tabId: number, badge: Badge) => Promise<void>
}

type MessageResponse = { ok: true } | ({ ok: true } & TicketSitesResult) | { ok: false; error: string }

export function createMessageHandler(deps: Dependencies) {
  return async (message: unknown): Promise<MessageResponse> => {
    try {
      const request = (message ?? {}) as { type?: string; tabId?: unknown; badge?: unknown }
      if (request.type === "syncTicketSites") return { ok: true, ...(await deps.syncTicketSites()) }
      if (request.type === "pageBadge") {
        if (!Number.isSafeInteger(request.tabId) || !validBadge(request.badge)) throw new Error("Invalid badge")
        await deps.applyBadge(request.tabId as number, request.badge)
        return { ok: true }
      }
      throw new Error("Unsupported extension message")
    } catch (error) {
      return { ok: false, error: error instanceof Error ? error.message : String(error) }
    }
  }
}

/** Opens the sidebar for Ask Legato. Chrome opens a side panel only while
 * the click lasts, so it is asked first; the draft is kept, then the panel
 * is told. An open panel is not opened again, which would close it. */
export function openPanelFromGesture(
  tabId: number,
  effects: { open: (tabId: number) => Promise<void>; persist: (tabId: number) => Promise<void>; notify: (tabId: number) => void },
  options: { alreadyOpen?: boolean } = {},
): Promise<void> {
  const opening = options.alreadyOpen ? Promise.resolve() : effects.open(tabId)
  return effects.persist(tabId).then(() => {
    effects.notify(tabId)
    return opening
  })
}

// Which windows have the side panel open: each open panel holds a port named
// for its window. A count, since a window may briefly have two while one
// reloads.
export function createPanelTracker() {
  const open = new Map<number, number>()
  return {
    opened: (windowId: number): (() => void) => {
      open.set(windowId, (open.get(windowId) ?? 0) + 1)
      let closed = false
      return () => {
        if (closed) return
        closed = true
        const left = (open.get(windowId) ?? 1) - 1
        if (left > 0) open.set(windowId, left)
        else open.delete(windowId)
      }
    },
    isOpen: (windowId: number | undefined): boolean => windowId !== undefined && open.has(windowId),
  }
}

const browserBadge = (tabId: number, badge: Badge): Promise<void> => applyBadge(chrome.action as unknown as BadgeAction, tabId, badge)

// A GitHub or ticket page's badge, asked of Legato when the page loads.
async function refreshBadge(tabId: number, url: string | undefined): Promise<void> {
  const stored = await chrome.storage.local.get(TICKET_PROVIDERS_KEY)
  const origins = normalizeTicketProviders(stored[TICKET_PROVIDERS_KEY]).map((provider) => provider.web_origin)
  if (!readsBadge(url, origins)) {
    await browserBadge(tabId, badgeOf(null))
    return
  }
  const config = await loadConfig()
  if (!(await hasOriginPermission(config.baseUrl))) return
  const page = await new LegatoClient(config.baseUrl, config.token).page(url!)
  await browserBadge(tabId, badgeOf(page))
}

const panels = createPanelTracker()
const handleMessage = createMessageHandler({ syncTicketSites: () => syncTicketSites(), applyBadge: browserBadge })
if (typeof chrome !== "undefined" && chrome.runtime?.onMessage) {
  // The toolbar button opens the sidebar on every page.
  void chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(warnFailure("Legato toolbar button"))

  chrome.runtime.onConnect.addListener((port) => {
    const match = port.name.match(/^sidepanel:(\d+)$/)
    if (!match) return
    port.onDisconnect.addListener(panels.opened(Number(match[1])))
  })

  // Ask Legato in a pull request's comment form: the sidebar opens with the
  // file and lines for the agent answering there.
  chrome.runtime.onMessage.addListener((message: unknown, sender, sendResponse) => {
    const request = message as { type?: string; context?: unknown; draft?: unknown }
    if (request.type !== "openReviewPanel") return false
    const draft = typeof request.draft === "string" && request.draft.length <= 2_000 ? request.draft : undefined
    const tabId = sender.tab?.id
    if (tabId === undefined || !validGitHubContext(request.context)) {
      sendResponse({ ok: false, error: "A valid GitHub pull request tab is required" })
      return false
    }
    void openPanelFromGesture(tabId, {
      open: (id) => chrome.sidePanel.open({ tabId: id }),
      persist: (id) => draft ? saveDiscussionDraft(id, draft) : Promise.resolve(),
      // codeeval-ignore lost-errors/error-to-success: a sidebar still opening has no listener yet; it takes the kept draft when it loads
      notify: (id) => { void chrome.runtime.sendMessage({ type: "sidebarDraft", tabId: id }).catch(() => undefined) },
    }, { alreadyOpen: panels.isOpen(sender.tab?.windowId) }).then(() => sendResponse({ ok: true })).catch((error: unknown) => {
      sendResponse({ ok: false, error: error instanceof Error ? error.message : String(error) })
    })
    return true
  })

  chrome.runtime.onMessage.addListener((message: unknown, sender, sendResponse) => {
    const type = (message as { type?: string }).type
    if (type === "openReviewPanel" || type === "sidebarDraft" || type?.startsWith("legato:")) return false
    if (type === "scopePanel") {
      void handleScopePanel(message).then(sendResponse)
      return true
    }
    if (isScopeMessage(message)) {
      void handleScopeMessage(message, sender).then(sendResponse)
      return true
    }
    void handleMessage(message).then(sendResponse)
    return true
  })

  startScope()

  // The ticket content script is registered at run time, one per provider
  // site Legato reports (see ticket-sites.ts).
  const syncSites = (refresh: boolean) => {
    void syncTicketSites({ refresh }).then((result) => {
      if (result.error) console.warn("Legato ticket sites:", result.error)
    })
  }
  chrome.runtime.onInstalled.addListener(() => syncSites(true))
  chrome.runtime.onStartup.addListener(() => syncSites(true))
  chrome.permissions.onAdded.addListener(() => syncSites(false))
  chrome.permissions.onRemoved.addListener(() => syncSites(false))

  chrome.tabs.onCreated.addListener((tab) => {
    if (tab.id !== undefined) void recordTabCreated(tab.id, Date.now()).catch(warnFailure("Legato tab history"))
  })

  chrome.tabs.onActivated.addListener((activeInfo) => {
    const activatedAt = Date.now()
    void chrome.tabs.get(activeInfo.tabId).then(async (tab) => {
      if (!tab.url) return
      await queueActivation({
        tabId: activeInfo.tabId,
        windowId: activeInfo.windowId,
        url: tab.url,
        activatedAt,
      })
    }).catch(warnFailure("Legato tab history"))
  })

  chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
    if (changeInfo.status === "complete" || changeInfo.url) {
      // codeeval-ignore lost-errors/error-to-success: Legato not running is ordinary and would warn on every page load; the badge is a hint, and the sidebar says what is wrong
      void refreshBadge(tabId, tab.url).catch(() => undefined)
    }
    if (!changeInfo.url || tab.windowId === undefined) return
    if (!stripStreamDeckMarker(changeInfo.url).marked) return
    const fallbackCreatedAt = Date.now()
    // codeeval-ignore lost-errors/log-and-continue: the end of an event handler; the new tab is left open as it is (failing open), and no one else is waiting
    void Promise.all([
      loadConfig(),
      loadWindowHistory(tab.windowId),
      consumeTabCreated(tabId, fallbackCreatedAt),
      chrome.windows.get(tab.windowId),
    ]).then(([config, history, createdAt, window]) => handleMarkedTab({
      destination: changeInfo.url!,
      newTabId: tabId,
      newWindowId: tab.windowId,
      createdAt,
      normalWindow: window.type === "normal",
      configuredOrigin: new URL(config.baseUrl).origin,
      prior: predecessorFor(history, tabId),
    }, chrome.tabs)).catch((error: unknown) => {
      console.warn("Legato Stream Deck tab handoff failed open", error instanceof Error ? error.message : String(error))
    })
  })
}



