import { DEFAULT_CONFIG, normalizeConfig, type ExtensionConfig } from "./config"
import { LegatoClient } from "./legato"
import { replaceOriginPermission } from "./permissions"
import { SCOPE_ORIGINS_KEY } from "./scope-origins"
import { renderScopeOrigins, type ScopeOriginsResult } from "./scope-origins-view"
import { clearToken, loadConfig, saveConfig } from "./storage"
import type { TicketSite, TicketSitesResult } from "./ticket-sites"
import { allowTicketSite, renderTicketSites } from "./ticket-sites-view"
import { renderFavorites, type FavoritesResult } from "./favorites-view"
import { hasOriginPermission } from "./permissions"

const form = document.querySelector<HTMLFormElement>("#settings-form")!
const status = document.querySelector<HTMLParagraphElement>("#status")!
const ticketSites = document.querySelector<HTMLDivElement>("#ticket-sites")!
const scopeOrigins = document.querySelector<HTMLDivElement>("#scope-origins")!
const fields = {
  baseUrl: document.querySelector<HTMLInputElement>("#base-url")!,
  token: document.querySelector<HTMLInputElement>("#token")!,
}

function show(message: string, kind: "success" | "error"): void {
  status.textContent = message
  status.dataset.kind = kind
}

// Imports go to the desktop app, which asks which server; else to Legato here.
const openImportsInDesktop = document.querySelector<HTMLInputElement>("#open-imports-in-desktop")!

function readForm(): ExtensionConfig {
  return { baseUrl: fields.baseUrl.value, token: fields.token.value, openImportsInDesktop: openImportsInDesktop.checked }
}

function fill(config: ExtensionConfig): void {
  fields.baseUrl.value = config.baseUrl
  fields.token.value = config.token
  openImportsInDesktop.checked = config.openImportsInDesktop
}

// The service worker owns the content script registrations; it asks Legato for
// the providers, stores them and registers the script on each allowed site.
async function syncTicketSites(): Promise<TicketSitesResult> {
  try {
    const response = await chrome.runtime.sendMessage({ type: "syncTicketSites" }) as ({ ok: true } & TicketSitesResult) | { ok: false; error: string }
    if (!response.ok) return { sites: [], error: response.error }
    return { sites: response.sites, error: response.error }
  } catch (error) {
    return { sites: [], error: error instanceof Error ? error.message : String(error) }
  }
}

function showTicketSites(result: TicketSitesResult): void {
  renderTicketSites(ticketSites, result, onAllow)
}

function onAllow(site: TicketSite): void {
  void allowTicketSite(site, {
    request: (origins) => chrome.permissions.request({ origins }),
    sync: syncTicketSites,
  }).then(showTicketSites)
}

async function initialize(): Promise<void> {
  try {
    fill(await loadConfig())
  } catch {
    fill(DEFAULT_CONFIG)
  }
}

form.addEventListener("submit", (event) => {
  event.preventDefault()
  void (async () => {
    try {
      let previous: ExtensionConfig | undefined
      try { previous = await loadConfig() } catch { previous = undefined }
      const requested = normalizeConfig(readForm())
      const granted = await replaceOriginPermission(previous?.baseUrl, requested.baseUrl)
      if (!granted) throw new Error("Permission for the configured Legato origin was not granted")
      const config = await saveConfig(requested)
      const discovery = await new LegatoClient(config.baseUrl, config.token).discover()
      show(`Connected. Found ${discovery.definitions?.length ?? 0} workflow(s).`, "success")
      showTicketSites(await syncTicketSites())
      showFavorites(await loadFavorites())
    } catch (error) {
      show(error instanceof Error ? error.message : String(error), "error")
    }
  })()
})

document.querySelector<HTMLButtonElement>("#clear-token")!.addEventListener("click", () => {
  void clearToken().then(() => {
    fields.token.value = ""
    show("Token cleared.", "success")
  }).catch((error: unknown) => show(error instanceof Error ? error.message : String(error), "error"))
})

document.querySelector<HTMLButtonElement>("#refresh-ticket-sites")!.addEventListener("click", () => {
  void syncTicketSites().then(showTicketSites)
})

// Scope's sites, kept by the service worker, which registers its script on
// each one.
async function scopeOriginsRequest(message: Record<string, unknown>): Promise<ScopeOriginsResult> {
  try {
    const response = await chrome.runtime.sendMessage(message) as { ok: true; origins: ScopeOriginsResult["origins"] } | { ok: false; error: string }
    if (!response.ok) return { origins: [], error: response.error }
    return { origins: response.origins }
  } catch (error) {
    return { origins: [], error: error instanceof Error ? error.message : String(error) }
  }
}

function showScopeOrigins(result: ScopeOriginsResult): void {
  renderScopeOrigins(scopeOrigins, result, (origin) => {
    void scopeOriginsRequest({ type: "removeScopeOrigin", origin }).then(showScopeOrigins)
  })
}

// Favourite workflows, which Legato keeps per kind of page; the sidebar's
// star adds them.
const favorites = document.querySelector<HTMLDivElement>("#favorites")!

async function loadFavorites(): Promise<FavoritesResult> {
  try {
    const config = await loadConfig()
    if (!(await hasOriginPermission(config.baseUrl))) return { kinds: [], error: "Save the Legato address above and allow it first." }
    return { kinds: await new LegatoClient(config.baseUrl, config.token).pageFavorites() }
  } catch (error) {
    return { kinds: [], error: error instanceof Error ? error.message : String(error) }
  }
}

function showFavorites(result: FavoritesResult): void {
  renderFavorites(favorites, result, (kind, workflows) => {
    void (async () => {
      const config = await loadConfig()
      await new LegatoClient(config.baseUrl, config.token).setPageFavorites(kind, workflows)
      return loadFavorites()
    })().catch((error: unknown) => ({ kinds: [], error: error instanceof Error ? error.message : String(error) })).then(showFavorites)
  })
}

void initialize()
void loadFavorites().then(showFavorites)
void syncTicketSites().then(showTicketSites)
void scopeOriginsRequest({ type: "listScopeOrigins" }).then(showScopeOrigins)
// The toolbar button adds sites while this page is open.
chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && SCOPE_ORIGINS_KEY in changes) void scopeOriginsRequest({ type: "listScopeOrigins" }).then(showScopeOrigins)
})
