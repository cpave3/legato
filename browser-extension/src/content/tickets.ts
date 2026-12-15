import { matchesKeyPattern, normalizeTicketProviders, TICKET_PROVIDERS_KEY, type TicketProvider } from "../ticket-providers"
import { warnFailure } from "../log"

// The ticket content script, registered on each ticket provider's site
// Legato reports (ticket-sites.ts). It draws nothing (LEG-795): the sidebar
// shows the ticket and imports it. It tells the sidebar which ticket the
// page shows when the address cannot (Burnlite's drawer), and when that
// changes. On a Jira site it also names the Confluence page shown under
// /wiki/ by its page ID (LEG-1104), which a short link's address lacks;
// Legato reads such a page as a document to work from, not a ticket.

// How each provider's pages name a ticket.
type ProviderPages = { keyIn: (url: URL, doc: Document) => string | null }

const CONFLUENCE_PAGE = /^\/wiki\/spaces\/[^/]+\/pages\/(?:edit-v2\/)?(\d+)(?:\/|$)/
const PAGE_ID = /^[1-9]\d*$/

// The ID of the Confluence page a Jira site shows under /wiki/: the
// address's (/wiki/spaces/<space>/pages/<id>/<title>), else the one the page
// names in its ajs-page-id meta (a short link, /wiki/x/<code>).
export function confluencePageId(url: URL, doc: Document): string | null {
  if (!url.pathname.startsWith("/wiki/")) return null
  const match = url.pathname.match(CONFLUENCE_PAGE)
  if (match) return PAGE_ID.test(match[1]) ? match[1] : null
  const named = doc.querySelector('meta[name="ajs-page-id"]')?.getAttribute("content")?.trim() ?? ""
  return PAGE_ID.test(named) ? named : null
}

const pages: Record<string, ProviderPages> = {
  // https://<site>/browse/AG-9804
  jira: {
    keyIn: (url) => url.pathname.match(/^\/browse\/([A-Za-z][A-Za-z0-9_]*-\d+)(?:\/|$)/)?.[1].toUpperCase() ?? null,
  },
  // https://<host>/EST-42 (a key link, before Burnlite redirects it), or a
  // project page: /project/<uuid>?item=EST-42 while a task's drawer is open,
  // and without ?item= the open task or milestone drawer itself. A
  // milestone's key is from the same series as its project's task keys.
  burnlite: {
    keyIn: (url, doc) => {
      const link = url.pathname.match(/^\/([A-Za-z][A-Za-z0-9_]*-\d+)\/?$/)
      if (link) return link[1]
      if (url.pathname.startsWith("/project/")) {
        const item = url.searchParams.get("item")
        if (item) return item
      }
      return doc.querySelector('[data-testid="task-drawer"] [data-testid="item-key"], [data-testid="milestone-drawer"] [data-testid="item-key"]')?.textContent?.trim() || null
    },
  },
}

export function providerForOrigin(providers: TicketProvider[], origin: string): TicketProvider | undefined {
  return providers.find((provider) => provider.web_origin === origin && provider.name in pages)
}

// The key of the ticket the page shows, when it is the provider's page and
// the key is one of the provider's; on a Jira site's Confluence page, the
// page's ID.
export function parseTicketKey(provider: TicketProvider, href: string, doc: Document): string | null {
  const reader = pages[provider.name]
  if (!reader) return null
  let url: URL
  // codeeval-ignore lost-errors/error-to-success: what is not an address names no ticket
  try { url = new URL(href) } catch { return null }
  if (url.origin !== provider.web_origin) return null
  if (provider.name === "jira" && url.pathname.startsWith("/wiki/")) return confluencePageId(url, doc)
  const key = reader.keyIn(url, doc)
  return key && matchesKeyPattern(provider, key) ? key : null
}

async function storedProviders(): Promise<TicketProvider[]> {
  const stored = await chrome.storage.local.get(TICKET_PROVIDERS_KEY)
  return normalizeTicketProviders(stored[TICKET_PROVIDERS_KEY])
}

type Runtime = {
  onMessage: { addListener: (listener: (message: unknown, sender: unknown, respond: (answer: unknown) => void) => boolean | void) => void }
  sendMessage: (message: unknown) => Promise<unknown>
}

// Burnlite moves ?item= with history.replaceState, which fires no event; the
// drawer that opens with it changes the page, so a change to the page is
// when to look again.
export async function initializeTicketContentScript(doc: Document = document, win: Window = window, runtime: Runtime = chrome.runtime as unknown as Runtime): Promise<() => void> {
  const provider = providerForOrigin(await storedProviders().catch((error: unknown) => {
    warnFailure("Legato ticket sites")(error)
    return []
  }), win.location.origin)
  if (!provider) return () => undefined
  const read = (): string | null => parseTicketKey(provider, win.location.href, doc)
  let last = read()
  runtime.onMessage.addListener((message, _sender, respond) => {
    if ((message as { type?: string })?.type !== "legato:pageKey") return false
    respond({ key: read() })
    return false
  })
  let scheduled = false
  const check = (): void => {
    if (scheduled) return
    scheduled = true
    queueMicrotask(() => {
      scheduled = false
      const key = read()
      if (key === last) return
      last = key
      // codeeval-ignore lost-errors/error-to-success: with no sidebar open no one listens; an opened sidebar asks for the key itself
      void runtime.sendMessage({ type: "legato:pageKeyChanged", key }).catch(() => undefined)
    })
  }
  const observer = new MutationObserver(check)
  observer.observe(doc.documentElement, { childList: true, subtree: true, characterData: true })
  win.addEventListener("popstate", check)
  return () => {
    observer.disconnect()
    win.removeEventListener("popstate", check)
  }
}

if (typeof chrome !== "undefined" && chrome.runtime?.id) void initializeTicketContentScript()
