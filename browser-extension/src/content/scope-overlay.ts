import type { ClearedStore, DraftStore } from "../scope-drafts"
import type { PinTarget, ScopeBatchResult, ScopeDraft, ScopePin, SentPin } from "../scope-types"
import { LEGATO_MONO, LEGATO_SANS, loadLegatoFonts } from "./fonts"
import { createMarkerLayer, createPopoverSlot, domBuilders, pinPopover, sentControls, sentPopover, type Marker, type MarkerLayer, type PinEditor, type PopoverSlot, type Say } from "./scope-overlay-parts"
import { STATE_GLYPHS, STATE_LABELS, describeElement, isResolved, messageOf, pathOf, sentTarget, visibleSent, type OverlayState } from "./scope-overlay-pins"
import { createEditTracker, flushEdits, sendBatch, sendDrafts } from "./scope-overlay-send"
import { createTray } from "./scope-overlay-tray"

// screenshotError says why a pin has no screenshot when Chrome refused one;
// the pin is kept without it.
export type CapturedPin = { pin: Omit<ScopePin, "comment" | "screenshot">; screenshot?: string; screenshotError?: string }

export type ScopeOverlayDeps = {
  store: DraftStore
  // The pinned element's context, screenshot included. The overlay is hidden
  // while it runs.
  capture: (element: Element) => Promise<CapturedPin>
  // The element a saved target names on this page, or null.
  locate: (target: PinTarget) => Element | null
  newId: () => string
  now: () => string
  // Told each time pin mode turns on or off, however it was turned.
  onPinMode?: (on: boolean) => void
  // Sending drafts and acting on sent pins, through the service worker.
  sent?: {
    send: (pins: ScopePin[]) => Promise<ScopeBatchResult>
    reopen: (id: string, comment: string) => Promise<void>
    withdraw: (id: string) => Promise<void>
    cleared: ClearedStore
  }
}

export type ScopeOverlay = {
  host: HTMLElement
  root: ShadowRoot
  // Turns pin mode on or off, or toggles it; answers whether it is on.
  setPinMode: (on?: boolean) => boolean
  pinMode: () => boolean
  // Reads the drafts again and redraws (after a change in another tab, or a
  // navigation within the site).
  refresh: () => Promise<void>
  // Finds lost markers' elements again after the page changed.
  relocate: () => void
  // The site's sent pins, as Legato last reported them.
  setSent: (pins: SentPin[]) => void
  setSentError: (message: string) => void
  destroy: () => void
}

// The page's presses and clicks pin mode keeps from the page.
const BLOCKED = ["pointerdown", "mousedown", "pointerup", "mouseup", "click", "dblclick", "auxclick"]

// The web app's lw- colours (web/src/index.css) and Geist, as the sidebar has them.
const STYLE = `
:host { all: initial; }
* { box-sizing: border-box; }
.layer { position: fixed; inset: 0; pointer-events: none; z-index: 2147483647;
  --lw-ground: #111114; --lw-surface: #17171b; --lw-raised: #1d1d22; --lw-line: #26262d; --lw-line-strong: #31313a;
  --lw-text: #e6e5eb; --lw-text-2: #9a99a5; --lw-faint: #66656f; --lw-accent: #6d5ef6; --lw-accent-ring: #4f46b8;
  --lw-accent-text: #c8c0ff; --lw-live: #3ecf8e; --lw-warn: #f0b860; --lw-error: #f0646b;
  font-family: ${LEGATO_SANS}, "Geist Sans", Geist, Inter, ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
  color: var(--lw-text); font-size: 13px; line-height: 1.4; -webkit-font-smoothing: antialiased; }
.mono { font-family: ${LEGATO_MONO}, "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace; }
.outline { position: fixed; display: none; border: 2px solid var(--lw-accent); background: rgba(109, 94, 246, .12);
  border-radius: 3px; pointer-events: none; }
.marker { position: fixed; pointer-events: auto; width: 22px; height: 22px; padding: 0; border-radius: 50% 50% 50% 4px;
  border: 2px solid #fff; background: var(--lw-accent); color: #fff; font: 600 11px/18px inherit; font-family: inherit;
  text-align: center; cursor: pointer; box-shadow: 0 2px 8px rgba(0,0,0,.45); }
.marker[data-lost="true"] { background: var(--lw-faint); border-style: dashed; }
.marker[data-pending="true"] { background: var(--lw-accent-ring); }
.panel { pointer-events: auto; background: var(--lw-surface); border: 1px solid var(--lw-line); border-radius: 10px;
  box-shadow: 0 12px 32px rgba(0,0,0,.5); color: var(--lw-text); }
.popover { position: fixed; width: 280px; padding: 10px; display: flex; flex-direction: column; gap: 8px; }
.popover .meta { color: var(--lw-text-2); font-size: 11px; overflow-wrap: anywhere; }
textarea { width: 100%; min-height: 64px; resize: vertical; padding: 6px 8px; border-radius: 6px; border: 1px solid var(--lw-line-strong);
  background: var(--lw-ground); color: var(--lw-text); font: inherit; }
textarea:focus { outline: 2px solid var(--lw-accent-ring); outline-offset: 0; }
.row { display: flex; gap: 6px; align-items: center; justify-content: flex-end; flex-wrap: wrap; }
button.act { min-height: 28px; padding: 4px 10px; border-radius: 6px; border: 1px solid var(--lw-line-strong); background: transparent;
  color: var(--lw-text); font: 500 12px/1.2 inherit; font-family: inherit; cursor: pointer; }
button.act:hover { background: var(--lw-raised); }
button.act.accent { background: var(--lw-accent); border-color: transparent; color: #fff; }
button.act.accent:hover { filter: brightness(1.1); }
button.act[aria-pressed="true"] { border-color: var(--lw-accent); color: var(--lw-accent-text); }
button.act:disabled { opacity: .5; cursor: default; }
.tray { position: fixed; right: 16px; bottom: 16px; width: min(360px, calc(100vw - 32px)); max-height: min(70vh, 560px);
  display: none; flex-direction: column; overflow: hidden; }
.tray[data-visible="true"] { display: flex; }
.tray header { display: flex; align-items: center; gap: 8px; padding: 8px 10px; border-bottom: 1px solid var(--lw-line); }
.tray[data-collapsed="true"] header { border-bottom: 0; }
.tray[data-collapsed="true"] .body { display: none; }
.mark { display: grid; place-items: center; width: 20px; height: 20px; border-radius: 5px; background: var(--lw-accent); color: #fff; font-weight: 600; }
.title { flex: 1; font-weight: 600; }
.title small { color: var(--lw-text-2); font-weight: 400; }
.body { overflow: auto; padding: 8px 10px; display: flex; flex-direction: column; gap: 8px; }
.empty { color: var(--lw-text-2); }
.draft { display: grid; grid-template-columns: 22px 1fr; gap: 4px 8px; padding-bottom: 8px; border-bottom: 1px solid var(--lw-line); }
.draft .num { width: 20px; height: 20px; border-radius: 50%; background: var(--lw-accent); color: #fff; font-size: 11px; font-weight: 600; text-align: center; line-height: 20px; }
.draft .page { color: var(--lw-text-2); font-size: 11px; overflow-wrap: anywhere; }
.draft textarea, .draft .row { grid-column: 2; }
.draft textarea { min-height: 44px; }
.status { white-space: pre-line; overflow-wrap: anywhere; color: var(--lw-text-2); font-size: 12px; }
.status[data-kind="error"] { color: var(--lw-error); }
.status[data-kind="success"] { color: var(--lw-live); }
.status:empty { display: none; }
.marker[data-state] { border-radius: 50%; font-size: 12px; }
.marker[data-state="sent"] { background: var(--lw-accent-ring); }
.marker[data-state="delivered"] { background: var(--lw-accent); }
.marker[data-state="fixed"] { background: var(--lw-live); color: #0b2a1c; }
.marker[data-state="wont_fix"] { background: var(--lw-faint); }
.section { display: flex; align-items: center; gap: 8px; margin-top: 4px; color: var(--lw-text-2); font-size: 11px;
  text-transform: uppercase; letter-spacing: .04em; }
.section span { flex: 1; }
.sent { display: flex; flex-direction: column; gap: 4px; padding-bottom: 8px; border-bottom: 1px solid var(--lw-line); }
.sent .head { display: flex; gap: 8px; align-items: center; }
.chip { padding: 1px 6px; border-radius: 999px; font-size: 11px; border: 1px solid var(--lw-line-strong); color: var(--lw-text-2); }
.chip[data-state="delivered"] { color: var(--lw-accent-text); border-color: var(--lw-accent-ring); }
.chip[data-state="fixed"] { color: var(--lw-live); border-color: var(--lw-live); }
.sent .page { flex: 1; color: var(--lw-text-2); font-size: 11px; overflow-wrap: anywhere; }
.sent .comment, .popover .comment { overflow-wrap: anywhere; }
.note { padding: 4px 8px; border-left: 2px solid var(--lw-accent-ring); color: var(--lw-text-2); overflow-wrap: anywhere; }
.send { display: flex; justify-content: flex-end; }
`

const PAGE_PRESSES = ["pointerdown", "mousedown", "touchstart", "focusin", "keydown"]

function buildLayer(doc: Document) {
  const host = doc.createElement("legato-scope")
  host.style.cssText = "all: initial; position: fixed; inset: 0; pointer-events: none; z-index: 2147483647;"
  const root = host.attachShadow({ mode: "closed" })
  const style = doc.createElement("style")
  style.textContent = STYLE
  const layer = doc.createElement("div")
  layer.className = "layer"
  const outline = doc.createElement("div")
  outline.className = "outline"
  const markerBox = doc.createElement("div")
  root.append(style, layer)
  layer.append(outline, markerBox)
  // The overlay's own presses stay its own: a page's modal would hear them
  // as a press outside it.
  for (const type of PAGE_PRESSES) layer.addEventListener(type, (event) => event.stopPropagation())
  return { host, root, layer, outline, markerBox }
}

const isElement = (node: unknown): node is Element => (node as Node | null)?.nodeType === 1

function targetOf(event: Event): Element | null {
  const first = event.composedPath()[0]
  if (isElement(first)) return first
  return isElement(event.target) ? event.target : null
}

// A press on the page in pin mode is kept from the page; a click pins its
// element, unless a popover is open. Presses on the overlay are its own.
function pressedElement(event: Event, host: HTMLElement, popoverOpen: boolean): Element | null {
  if (event.composedPath().includes(host)) return null
  event.preventDefault()
  event.stopImmediatePropagation()
  if (event.type !== "click" || popoverOpen) return null
  return targetOf(event)
}

// Outlines the element under the pointer, and nothing over the overlay.
function outlineUnder(event: Event, host: HTMLElement, outline: HTMLElement): void {
  if (event.composedPath().includes(host)) { outline.style.display = "none"; return }
  const target = targetOf(event)
  if (!target) return
  const rect = target.getBoundingClientRect()
  outline.style.display = "block"
  outline.style.left = `${rect.left}px`
  outline.style.top = `${rect.top}px`
  outline.style.width = `${rect.width}px`
  outline.style.height = `${rect.height}px`
}

type PageHandlers = { block: (event: Event) => void; hover: (event: Event) => void; keydown: (event: KeyboardEvent) => void; schedule: () => void }

// The page's events the overlay takes; answers what gives them back.
function listenToPage(win: Window, handlers: PageHandlers): () => void {
  for (const type of BLOCKED) win.addEventListener(type, handlers.block, { capture: true })
  win.addEventListener("pointermove", handlers.hover, { capture: true, passive: true })
  win.addEventListener("keydown", handlers.keydown, { capture: true })
  win.addEventListener("scroll", handlers.schedule, { capture: true, passive: true })
  win.addEventListener("resize", handlers.schedule, { passive: true })
  return () => {
    for (const type of BLOCKED) win.removeEventListener(type, handlers.block, { capture: true })
    win.removeEventListener("pointermove", handlers.hover, { capture: true })
    win.removeEventListener("keydown", handlers.keydown, { capture: true })
    win.removeEventListener("scroll", handlers.schedule, { capture: true })
    win.removeEventListener("resize", handlers.schedule)
  }
}

// Captures a clicked element's context with the overlay hidden, or says why
// it could not.
async function captureHidden(host: HTMLElement, capture: () => Promise<CapturedPin>, say: Say): Promise<CapturedPin | null> {
  host.style.visibility = "hidden"
  try {
    return await capture()
  } catch (error) {
    say(messageOf(error), "error")
    return null
  } finally {
    host.style.visibility = ""
  }
}

// Reads the drafts and the cleared sent pins as stored.
async function readStored(state: OverlayState, deps: ScopeOverlayDeps, drafts = true): Promise<void> {
  if (drafts) state.drafts = await deps.store.list()
  if (deps.sent) state.cleared = new Set(await deps.sent.cleared.list())
}

type MarkerOpeners = { draft: (draft: ScopeDraft, marker: Marker) => void; sent: (pin: SentPin, marker: Marker) => void }

// The markers of this page: its drafts, numbered as in the tray, then its
// sent pins with their states. A pin being placed keeps its marker.
function drawMarkers(markers: MarkerLayer, popover: PopoverSlot, state: OverlayState, page: { href: string; locate: ScopeOverlayDeps["locate"]; open: MarkerOpeners }): void {
  markers.keepOnly(popover.pending())
  const here = pathOf(page.href)
  state.drafts.forEach((draft, index) => {
    if (pathOf(draft.pin.page.url) !== here) return
    const { target } = draft.pin
    const marker = markers.add({ key: draft.id, label: String(index + 1), anchor: page.locate(target), box: target.box, target })
    marker.button.setAttribute("aria-label", `Pin ${index + 1}: ${draft.pin.comment}`)
    marker.button.title = draft.pin.comment
    page.open.draft(draft, marker)
  })
  for (const pin of visibleSent(state).filter((sent) => pathOf(sent.url) === here)) {
    const target = sentTarget(pin)
    const marker = markers.add({ key: `sent:${pin.id}`, label: STATE_GLYPHS[pin.state], anchor: page.locate(target), box: pin.box, target })
    marker.button.dataset.state = pin.state
    marker.button.setAttribute("aria-label", `${STATE_LABELS[pin.state]}: ${pin.comment}`)
    marker.button.title = pin.note ? `${pin.comment}\n— ${pin.note}` : pin.comment
    page.open.sent(pin, marker)
  }
}

export function createScopeOverlay(doc: Document, win: Window, deps: ScopeOverlayDeps): ScopeOverlay {
  loadLegatoFonts(doc)
  const { host, root, layer, outline, markerBox } = buildLayer(doc)
  const build = domBuilders(doc)
  const state: OverlayState = { pinning: false, drafts: [], sentPins: [], cleared: new Set(), sending: false, destroyed: false }
  const markers = createMarkerLayer(build, win, markerBox)
  const popover = createPopoverSlot(layer, win, markers)
  const edits = createEditTracker()
  const sent = deps.sent

  const redraw = (): void => {
    drawMarkers(markers, popover, state, { href: win.location.href, locate: deps.locate, open: { draft: openDraft, sent: (pin, marker) => marker.button.addEventListener("click", () => openSent(pin, marker.button)) } })
    tray.render(state)
  }
  const refresh = async (drafts = true): Promise<void> => {
    await readStored(state, deps, drafts)
    if (!state.destroyed) redraw()
  }
  const say: Say = (message, kind, quiet) => {
    tray.say(message, kind, quiet)
    tray.render(state)
  }

  const openPin = (marker: Marker, editor: PinEditor): void => {
    popover.close(marker)
    const { panel, text } = pinPopover(build, marker.label, editor, {
      done: () => { popover.settle(marker); popover.close(); return refresh() },
      cancel: () => popover.close(),
    })
    popover.show(panel, marker.button, 180)
    text.focus()
  }
  function openDraft(draft: ScopeDraft, marker: Marker): void {
    marker.button.addEventListener("click", () => openPin(marker, {
      comment: draft.pin.comment,
      meta: draft.pin.target.selectors[0] ?? "",
      onSave: (comment) => deps.store.update(draft.id, comment),
      onDelete: () => deps.store.remove(draft.id),
    }))
  }
  const controls = (pin: SentPin) => (sent ? sentControls(pin, sent, () => popover.close(), say) : null)
  function openSent(pin: SentPin, anchor: Element): void {
    popover.close()
    popover.show(sentPopover(build, pin, controls(pin), () => popover.close()), anchor, 220)
  }

  const capturePin = async (element: Element): Promise<void> => {
    outline.style.display = "none"
    const captured = await captureHidden(host, () => deps.capture(element), say)
    if (!captured || state.destroyed) return
    if (captured.screenshotError) say(`No screenshot: ${captured.screenshotError}`, "error")
    const marker = markers.add({ key: "pending", label: String(state.drafts.length + 1), anchor: element, box: captured.pin.target.box })
    marker.button.dataset.pending = "true"
    popover.hold(marker)
    openPin(marker, {
      comment: "",
      meta: describeElement(element),
      onSave: (comment) => deps.store.add({ id: deps.newId(), createdAt: deps.now(), hasScreenshot: false, pin: { ...captured.pin, comment } }, captured.screenshot || undefined),
    })
  }

  const setPinMode = (on?: boolean): boolean => {
    const was = state.pinning
    state.pinning = on ?? !was
    if (state.pinning !== was) deps.onPinMode?.(state.pinning)
    if (!state.pinning) outline.style.display = "none"
    tray.render(state)
    return state.pinning
  }

  const tray = createTray(build, root, {
    canSend: Boolean(sent),
    controls,
    onReopen: openSent,
    onPinToggle: () => setPinMode(),
    onSend: () => {
      if (sent) void sendDrafts(state, {
        flush: async () => { state.drafts = await flushEdits(tray.unsaved(state.drafts), edits, deps.store) },
        send: (drafts) => sendBatch(deps.store, sent.send, drafts, win.location.origin),
        say,
        refresh,
      })
    },
    onClearResolved: () => {
      const ids = visibleSent(state).filter(isResolved).map((pin) => pin.id)
      ids.forEach((id) => state.cleared.add(id))
      void sent?.cleared.add(ids)
      redraw()
    },
    onComment: (id, comment) => edits.track(deps.store.update(id, comment).then(() => refresh())),
    onRemove: (id) => edits.track(deps.store.remove(id).then(() => refresh())),
  })
  layer.append(tray.element)

  const stopListening = listenToPage(win, {
    block: (event) => {
      const target = state.pinning ? pressedElement(event, host, popover.isOpen()) : null
      if (target) void capturePin(target)
    },
    hover: (event) => { if (state.pinning && !popover.isOpen()) outlineUnder(event, host, outline) },
    keydown: (event) => {
      if (event.key !== "Escape") return
      if (popover.isOpen()) popover.close()
      else if (state.pinning) setPinMode(false)
    },
    schedule: markers.schedule,
  })

  doc.documentElement.append(host)
  tray.render(state)

  return {
    host,
    root,
    setPinMode,
    pinMode: () => state.pinning,
    refresh: () => refresh(),
    relocate: () => markers.relocate(deps.locate),
    setSent: (pins) => {
      state.sentPins = pins
      void refresh(false)
    },
    setSentError: (message) => say(message, "error", true),
    destroy: () => {
      state.destroyed = true
      markers.stop()
      stopListening()
      host.remove()
    },
  }
}
