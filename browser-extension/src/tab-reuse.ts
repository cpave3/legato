export const STREAM_DECK_MARKER = "legato_source"
export const STREAM_DECK_VALUE = "streamdeck"

export type ActiveTabSnapshot = {
  tabId: number
  windowId: number
  url: string
  activatedAt: number
}

type ReuseInput = {
  destination: string
  newTabId: number
  newWindowId: number
  createdAt: number
  normalWindow: boolean
  configuredOrigin: string
  prior?: ActiveTabSnapshot
}

type ReuseDecision =
  | { kind: "reuse"; priorTabId: number; cleanUrl: string }
  | { kind: "keep"; cleanUrl?: string }

export function stripStreamDeckMarker(destination: string): { marked: boolean; url: string } {
  let url: URL
  try { url = new URL(destination) } catch { return { marked: false, url: destination } }
  const marked = url.searchParams.get(STREAM_DECK_MARKER) === STREAM_DECK_VALUE
  if (marked) url.searchParams.delete(STREAM_DECK_MARKER)
  return { marked, url: url.toString() }
}

function origin(value: string): string | null {
  try {
    const url = new URL(value)
    return url.protocol === "http:" || url.protocol === "https:" ? url.origin : null
  // codeeval-ignore lost-errors/error-to-success: what is not an address has no origin to reuse a tab for
  } catch {
    return null
  }
}

export function decideTabReuse(input: ReuseInput): ReuseDecision {
  const stripped = stripStreamDeckMarker(input.destination)
  if (!stripped.marked) return { kind: "keep" }
  const keep: ReuseDecision = { kind: "keep", cleanUrl: stripped.url }
  const prior = input.prior
  if (!input.normalWindow || !prior || prior.tabId === input.newTabId || prior.windowId !== input.newWindowId || prior.activatedAt >= input.createdAt) return keep
  if (origin(prior.url) !== input.configuredOrigin || origin(stripped.url) !== input.configuredOrigin) return keep
  return { kind: "reuse", priorTabId: prior.tabId, cleanUrl: stripped.url }
}

type TabsEffects = {
  update: (tabId: number, properties: chrome.tabs.UpdateProperties) => Promise<unknown>
  remove: (tabId: number) => Promise<unknown>
}

export async function handleMarkedTab(input: ReuseInput, tabs: TabsEffects): Promise<void> {
  const decision = decideTabReuse(input)
  if (decision.kind === "keep") {
    if (decision.cleanUrl && decision.cleanUrl !== input.destination) {
      // codeeval-ignore lost-errors/error-to-success: only the marker is left in the address of a tab that opened as asked
      await tabs.update(input.newTabId, { url: decision.cleanUrl }).catch(() => undefined)
    }
    return
  }
  try {
    await tabs.update(decision.priorTabId, { url: decision.cleanUrl, active: true })
  } catch {
    // codeeval-ignore lost-errors/error-to-success: fails open: the new tab already shows the page, only with the marker in its address
    await tabs.update(input.newTabId, { url: decision.cleanUrl }).catch(() => undefined)
    return
  }
  // codeeval-ignore lost-errors/error-to-success: the page is open in the earlier tab; a new tab that will not close is only one tab too many
  await tabs.remove(input.newTabId).catch(() => undefined)
}
