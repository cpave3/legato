import type { Box, PinTarget, SentPin } from "../scope-types"
import { STATE_LABELS, messageOf, pathOf, sentAction } from "./scope-overlay-pins"

// Elements made in the overlay's document.
export type Build = {
  el: <K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string) => HTMLElementTagNameMap[K]
  button: (label: string, action: string, accent?: boolean) => HTMLButtonElement
}

export function domBuilders(doc: Document): Build {
  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, className = "", text = ""): HTMLElementTagNameMap[K] => {
    const node = doc.createElement(tag)
    if (className) node.className = className
    if (text) node.textContent = text
    return node
  }
  const button = (label: string, action: string, accent = false): HTMLButtonElement => {
    const node = el("button", accent ? "act accent" : "act", label)
    node.type = "button"
    node.dataset.action = action
    return node
  }
  return { el, button }
}

export type SayKind = "info" | "error" | "success"
export type Say = (message: string, kind?: SayKind, quiet?: boolean) => void

// What the person interacts with: a marker on the page, and the element it
// is on (null when it cannot be found any more).
export type Marker = { key: string; label: string; anchor: Element | null; box: Box; button: HTMLButtonElement; target?: PinTarget }

export type MarkerLayer = {
  add: (spec: Omit<Marker, "button">) => Marker
  // Removes every marker but kept.
  keepOnly: (kept: Marker | null) => void
  drop: (marker: Marker) => void
  // Finds lost markers' elements again, and moves every marker to its own.
  relocate: (locate: (target: PinTarget) => Element | null) => void
  // Moves the markers on the next frame (after a scroll or a resize).
  schedule: () => void
  stop: () => void
}

// Where a marker goes: the top left corner of its element, or its saved
// place in the page when the element is gone.
function cornerOf(marker: Marker, win: Window): { left: number; top: number; lost: boolean } {
  if (marker.anchor?.isConnected) {
    const rect = marker.anchor.getBoundingClientRect()
    return { left: rect.left, top: rect.top, lost: false }
  }
  return { left: marker.box.x - win.scrollX, top: marker.box.y - win.scrollY, lost: true }
}

function placeMarker(marker: Marker, win: Window): void {
  const { left, top, lost } = cornerOf(marker, win)
  marker.button.dataset.lost = String(lost)
  marker.button.style.left = `${Math.round(left - 10)}px`
  marker.button.style.top = `${Math.round(top - 10)}px`
}

function findLost(markers: Marker[], locate: (target: PinTarget) => Element | null): void {
  for (const marker of markers) {
    if (marker.target && !marker.anchor?.isConnected) marker.anchor = locate(marker.target)
  }
}

function nextFrame(win: Window, run: () => void): void {
  if (typeof win.requestAnimationFrame === "function") win.requestAnimationFrame(run)
  else win.setTimeout(run, 16)
}

export function createMarkerLayer(build: Build, win: Window, container: HTMLElement): MarkerLayer {
  let list: Marker[] = []
  let frame = false
  let stopped = false
  const reposition = (): void => list.forEach((marker) => placeMarker(marker, win))
  return {
    add: (spec) => {
      const button = build.el("button", "marker", spec.label)
      button.type = "button"
      const marker: Marker = { ...spec, button }
      container.append(button)
      list.push(marker)
      placeMarker(marker, win)
      return marker
    },
    keepOnly: (kept) => {
      list.filter((marker) => marker !== kept).forEach((marker) => marker.button.remove())
      list = kept ? [kept] : []
    },
    drop: (marker) => {
      marker.button.remove()
      list = list.filter((other) => other !== marker)
    },
    relocate: (locate) => {
      findLost(list, locate)
      reposition()
    },
    schedule: () => {
      if (frame || stopped) return
      frame = true
      nextFrame(win, () => { frame = false; reposition() })
    },
    stop: () => { stopped = true },
  }
}

export type PopoverSlot = {
  isOpen: () => boolean
  // The marker of a pin being placed, which has no draft yet.
  pending: () => Marker | null
  hold: (marker: Marker) => void
  // The pin being placed was saved: its marker is no longer pending.
  settle: (marker: Marker) => void
  // Closing drops a pin being placed, unless it is the one being opened.
  close: (keep?: Marker) => void
  show: (panel: HTMLElement, anchor: Element, height: number) => void
}

// The one popover open at a time, placed beside what opened it.
export function createPopoverSlot(layer: HTMLElement, win: Window, markers: MarkerLayer): PopoverSlot {
  let open: HTMLElement | null = null
  let pending: Marker | null = null
  return {
    isOpen: () => open !== null,
    pending: () => pending,
    hold: (marker) => { pending = marker },
    settle: (marker) => { if (pending === marker) pending = null },
    close: (keep) => {
      open?.remove()
      open = null
      if (!pending || pending === keep) return
      markers.drop(pending)
      pending = null
    },
    show: (panel, anchor, height) => {
      layer.append(panel)
      open = panel
      const rect = anchor.getBoundingClientRect()
      panel.style.left = `${Math.max(8, Math.min(rect.left + 28, win.innerWidth - 288))}px`
      panel.style.top = `${Math.max(8, Math.min(rect.top, win.innerHeight - height))}px`
    },
  }
}

function popover(build: Build, label: string): HTMLElement {
  const panel = build.el("div", "popover panel")
  panel.setAttribute("role", "dialog")
  panel.setAttribute("aria-label", label)
  return panel
}

// The button is on only while the text holds more than spaces.
function needsText(text: HTMLTextAreaElement, button: HTMLButtonElement): void {
  button.disabled = !text.value.trim()
  text.addEventListener("input", () => { button.disabled = !text.value.trim() })
}

// Mod-Enter saves, Escape cancels (and stays in the popover, not the page).
function pinKeys(event: KeyboardEvent, save: HTMLButtonElement, cancel: HTMLButtonElement): void {
  if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !save.disabled) save.click()
  if (event.key === "Escape") { event.stopPropagation(); cancel.click() }
}

// A click on the button sends the text, once it holds more than spaces.
function onText(button: HTMLButtonElement, text: HTMLTextAreaElement, use: (comment: string) => void): void {
  button.addEventListener("click", () => {
    const comment = text.value.trim()
    if (!comment) return
    button.disabled = true
    use(comment)
  })
}

export type PinEditor = { comment: string; meta: string; onSave: (comment: string) => Promise<void>; onDelete?: () => Promise<void> }

// A pin's popover: its comment, with Save and Cancel, and Delete for a
// stored draft. done runs once a save or a delete is stored.
export function pinPopover(build: Build, label: string, editor: PinEditor, ends: { done: () => Promise<void>; cancel: () => void }): { panel: HTMLElement; text: HTMLTextAreaElement } {
  const panel = popover(build, `Pin ${label}`)
  const text = build.el("textarea")
  text.placeholder = "What should change here?"
  text.value = editor.comment
  const row = build.el("div", "row")
  const save = build.button("Save", "save", true)
  const cancel = build.button("Cancel", "cancel")
  needsText(text, save)
  text.addEventListener("keydown", (event) => pinKeys(event, save, cancel))
  onText(save, text, (comment) => { void editor.onSave(comment).then(() => ends.done()) })
  cancel.addEventListener("click", () => ends.cancel())
  const { onDelete } = editor
  if (onDelete) {
    const remove = build.button("Delete", "delete")
    remove.addEventListener("click", () => { void onDelete().then(() => ends.done()) })
    row.append(remove)
  }
  row.append(cancel, save)
  panel.append(build.el("div", "meta mono", editor.meta), text, row)
  return { panel, text }
}

export type SentActions = { reopen: (id: string, comment: string) => Promise<void>; withdraw: (id: string) => Promise<void> }

// What can be done with a sent pin, and doing it: Legato is asked, then the
// popover closes and the tray says so, or says why not.
export type SentControls = { action: "reopen" | "withdraw" | null; reopen: (comment: string) => void; withdraw: () => void }

export function sentControls(pin: SentPin, sent: SentActions, close: () => void, say: Say): SentControls {
  const act = async (work: () => Promise<void>, done: string): Promise<void> => {
    try {
      await work()
      close()
      say(done, "success")
    } catch (error) {
      say(messageOf(error), "error")
    }
  }
  return {
    action: sentAction(pin),
    reopen: (comment) => { void act(() => sent.reopen(pin.id, comment), "Reopened. The pin is back with Legato.") },
    withdraw: () => { void act(() => sent.withdraw(pin.id), "Withdrawn.") },
  }
}

export function withdrawButton(build: Build, controls: SentControls): HTMLButtonElement {
  const withdraw = build.button("Withdraw", "withdraw")
  withdraw.addEventListener("click", () => controls.withdraw())
  return withdraw
}

// A sent pin's popover: its comment and the agent's note, and what can be
// done with it in its state.
export function sentPopover(build: Build, pin: SentPin, controls: SentControls | null, close: () => void): HTMLElement {
  const panel = popover(build, `Sent pin: ${STATE_LABELS[pin.state]}`)
  panel.append(build.el("div", "meta mono", `${STATE_LABELS[pin.state]} · ${pathOf(pin.url)}`), build.el("div", "comment", pin.comment))
  if (pin.note) panel.append(build.el("div", "note", pin.note))
  const row = build.el("div", "row")
  const closeButton = build.button("Close", "cancel")
  closeButton.addEventListener("click", () => close())
  row.append(closeButton)
  if (controls?.action === "reopen") {
    const text = build.el("textarea")
    text.placeholder = "What is still wrong?"
    const reopen = build.button("Reopen", "reopen", true)
    needsText(text, reopen)
    onText(reopen, text, controls.reopen)
    panel.append(text)
    row.append(reopen)
  }
  if (controls?.action === "withdraw") row.prepend(withdrawButton(build, controls))
  panel.append(row)
  return panel
}
