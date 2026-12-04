import type { ScopeDraft, SentPin } from "../scope-types"
import { withdrawButton, type Build, type SayKind, type SentControls } from "./scope-overlay-parts"
import { STATE_LABELS, isResolved, pathOf, plural, sendLabel, visibleSent, type OverlayState } from "./scope-overlay-pins"

export type TrayOptions = {
  canSend: boolean
  // What can be done with a sent pin here, if anything.
  controls: (pin: SentPin) => SentControls | null
  // Opens a resolved pin's popover to reopen it, beside its row.
  onReopen: (pin: SentPin, anchor: Element) => void
  onPinToggle: () => void
  onSend: () => void
  onClearResolved: () => void
  onComment: (id: string, comment: string) => void
  onRemove: (id: string) => void
}

export type Tray = {
  element: HTMLElement
  render: (state: OverlayState) => void
  // A quiet message is shown when the tray is, but does not open it.
  say: (message: string, kind?: SayKind, quiet?: boolean) => void
  // Comments typed in the panel that their drafts do not have yet.
  unsaved: (drafts: ScopeDraft[]) => { id: string; comment: string }[]
}

type TrayParts = ReturnType<typeof buildTray>

// The tray: every draft of the site, with pin mode's switch.
function buildTray(build: Build) {
  const tray = build.el("section", "tray panel")
  tray.setAttribute("aria-label", "Legato Scope")
  tray.dataset.collapsed = "false"
  const header = build.el("header")
  const mark = build.el("span", "mark", "♩")
  mark.setAttribute("aria-hidden", "true")
  const title = build.el("span", "title")
  const pinToggle = build.button("Pin", "pin-mode")
  pinToggle.title = "Pin mode: click an element to pin it (Esc to stop)"
  const collapse = build.button("▾", "collapse")
  collapse.setAttribute("aria-label", "Collapse")
  header.append(mark, title, pinToggle, collapse)
  const body = build.el("div", "body")
  const list = build.el("div", "drafts")
  const status = build.el("div", "status")
  status.setAttribute("role", "status")
  const sendRow = build.el("div", "send")
  const sendButton = build.button("Send", "send", true)
  sendRow.append(sendButton)
  const sentHeader = build.el("div", "section")
  const clearResolved = build.button("Clear resolved", "clear-resolved")
  sentHeader.append(build.el("span", "", "Sent"), clearResolved)
  const sentList = build.el("div", "sent-list")
  body.append(list, sendRow, sentHeader, sentList, status)
  tray.append(header, body)
  return { tray, title, pinToggle, collapse, list, status, sendRow, sendButton, sentHeader, clearResolved, sentList }
}

export function createTray(build: Build, root: ShadowRoot, options: TrayOptions): Tray {
  const parts = buildTray(build)
  parts.pinToggle.addEventListener("click", () => options.onPinToggle())
  parts.collapse.addEventListener("click", () => toggleCollapsed(parts.tray, parts.collapse))
  parts.sendButton.addEventListener("click", () => options.onSend())
  parts.clearResolved.addEventListener("click", () => options.onClearResolved())
  const { status } = parts
  return {
    element: parts.tray,
    render: (state) => renderTray(parts, build, options, { state, focused: root.activeElement }),
    say: (message, kind = "info", quiet = false) => {
      status.dataset.quiet = String(quiet)
      status.textContent = message
      status.dataset.kind = kind
    },
    unsaved: (drafts) => unsavedComments(parts.list, drafts),
  }
}

function toggleCollapsed(tray: HTMLElement, collapse: HTMLButtonElement): void {
  const collapsed = tray.dataset.collapsed !== "true"
  tray.dataset.collapsed = String(collapsed)
  collapse.textContent = collapsed ? "▴" : "▾"
  collapse.setAttribute("aria-label", collapsed ? "Expand" : "Collapse")
}

const display = (shown: boolean, how: string): string => (shown ? how : "none")

// The tray opens for pin mode, for drafts or sent pins, and for a message
// that is not quiet: Legato being unreachable is news on a page only when
// there is something to send.
function trayWanted(state: OverlayState, sentShown: number, status: HTMLElement): boolean {
  if (state.pinning || state.drafts.length > 0 || sentShown > 0) return true
  return Boolean(status.textContent) && status.dataset.quiet !== "true"
}

type DrawnState = { state: OverlayState; focused: Element | null }

function renderTray(parts: TrayParts, build: Build, options: TrayOptions, drawn: DrawnState): void {
  const { state } = drawn
  const count = state.drafts.length
  const shown = visibleSent(state)
  parts.sendRow.style.display = display(options.canSend && count > 0, "flex")
  parts.sendButton.textContent = sendLabel(state.sending, count)
  parts.sendButton.disabled = state.sending || count === 0
  parts.sentHeader.style.display = display(shown.length > 0, "flex")
  parts.clearResolved.style.display = display(shown.some(isResolved), "inline-block")
  parts.sentList.replaceChildren(...shown.map((pin) => sentRow(build, pin, options)))
  parts.title.replaceChildren("Scope ", build.el("small", "", `· ${plural(count, "draft")}`))
  parts.pinToggle.setAttribute("aria-pressed", String(state.pinning))
  parts.pinToggle.textContent = state.pinning ? "Pinning" : "Pin"
  parts.tray.dataset.visible = String(trayWanted(state, shown.length, parts.status))
  renderDrafts(parts.list, build, options, drawn)
}

// Each draft's row, kept across redraws so a comment being typed stays.
function renderDrafts(list: HTMLElement, build: Build, options: TrayOptions, drawn: DrawnState): void {
  const rows = new Map([...list.querySelectorAll<HTMLElement>(".draft")].map((row) => [row.dataset.id!, row]))
  const next = drawn.state.drafts.map((draft, index) => {
    const row = rows.get(draft.id) ?? draftRow(build, draft.id, options)
    fillDraftRow(row, draft, index, drawn.focused)
    return row
  })
  if (next.length === 0) next.push(build.el("p", "empty", drawn.state.pinning ? "Click an element on the page to pin it." : "No drafts."))
  list.replaceChildren(...next)
}

function draftRow(build: Build, id: string, options: TrayOptions): HTMLElement {
  const row = build.el("div", "draft")
  row.dataset.id = id
  const text = build.el("textarea")
  text.setAttribute("aria-label", "Comment")
  text.addEventListener("change", () => {
    const comment = text.value.trim()
    if (comment) options.onComment(id, comment)
  })
  const actions = build.el("div", "row")
  const remove = build.button("Delete", "delete")
  remove.addEventListener("click", () => options.onRemove(id))
  actions.append(remove)
  row.append(build.el("span", "num"), build.el("span", "page mono"), text, actions)
  return row
}

function fillDraftRow(row: HTMLElement, draft: ScopeDraft, index: number, focused: Element | null): void {
  row.querySelector(".num")!.textContent = String(index + 1)
  row.querySelector(".page")!.textContent = pathOf(draft.pin.page.url)
  const text = row.querySelector("textarea")!
  if (focused !== text) text.value = draft.pin.comment
}

function sentRow(build: Build, pin: SentPin, options: TrayOptions): HTMLElement {
  const row = build.el("div", "sent")
  row.dataset.id = pin.id
  const head = build.el("div", "head")
  const chip = build.el("span", "chip", STATE_LABELS[pin.state])
  chip.dataset.state = pin.state
  head.append(chip, build.el("span", "page mono", pathOf(pin.url)))
  const controls = options.controls(pin)
  if (controls?.action === "reopen") {
    const reopen = build.button("Reopen…", "reopen")
    reopen.addEventListener("click", () => options.onReopen(pin, row))
    head.append(reopen)
  }
  if (controls?.action === "withdraw") head.append(withdrawButton(build, controls))
  row.append(head, build.el("div", "comment", pin.comment))
  if (pin.note) row.append(build.el("div", "note", pin.note))
  return row
}

// A comment typed in the panel and not saved yet (its textarea still has
// focus), for each draft that has one.
function unsavedComments(list: HTMLElement, drafts: ScopeDraft[]): { id: string; comment: string }[] {
  const unsaved: { id: string; comment: string }[] = []
  for (const row of list.querySelectorAll<HTMLElement>(".draft")) {
    const draft = drafts.find((candidate) => candidate.id === row.dataset.id)
    const comment = row.querySelector("textarea")?.value.trim()
    if (draft && comment && comment !== draft.pin.comment) unsaved.push({ id: draft.id, comment })
  }
  return unsaved
}
