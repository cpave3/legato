import { useLayoutEffect, type RefObject } from "react"
import type { BoardCard, CardDetail } from "../../lib/board-types"
import { moveDetail, noOverlay, openTaskURL, type Overlay } from "./boardOverlay"
import type { BoardCursor } from "./useBoardCursor"
import type { TaskDetail } from "./useTaskDetail"

export interface BoardKeyActions {
  cursor: BoardCursor
  overlay: Overlay
  setOverlay: (overlay: Overlay) => void
  detail: TaskDetail
  // Says so and answers true when the task is away on a worker.
  refuseAway: (card: { id: string; title?: string } | null) => boolean
  doneCount: number
  nextWorkspace: () => void
  toggleEmpty: () => void
  // Where the selected card's agent button is.
  panelRef: RefObject<HTMLElement | null>
}

const PRIMARY_ACTION = "[data-task-primary-action]"

const moves: Record<string, (cursor: BoardCursor) => void> = {
  h: (cursor) => cursor.stepColumn(-1),
  ArrowLeft: (cursor) => cursor.stepColumn(-1),
  l: (cursor) => cursor.stepColumn(1),
  ArrowRight: (cursor) => cursor.stepColumn(1),
  j: (cursor) => cursor.down(),
  ArrowDown: (cursor) => cursor.down(),
  k: (cursor) => cursor.up(),
  ArrowUp: (cursor) => cursor.up(),
  g: (cursor) => cursor.toTop(),
  G: (cursor) => cursor.toBottom(),
}

const dialogs: Record<string, Overlay> = {
  "?": { kind: "help" },
  "/": { kind: "search" },
  n: { kind: "create" },
  i: { kind: "import" },
  A: { kind: "archived" },
}

// The dialogs that change the card under the cursor. A provider's task takes
// its title from there.
const cardDialogs: Record<string, (card: BoardCard) => Overlay | null> = {
  m: (card) => ({ kind: "move", card }),
  M: (card) => ({ kind: "move", card }),
  d: (card) => ({ kind: "delete", card }),
  p: (card) => ({ kind: "linkPR", card }),
  t: (card) => card.provider ? null : { kind: "editTitle", card },
}

// The same for the task whose details are open.
const detailDialogs: Record<string, (card: CardDetail) => Overlay | null> = {
  t: ({ id, title, provider }) => provider ? null : { kind: "editTitle", card: { id, title, provider } },
  e: ({ id, title, provider }) => ({ kind: "editDescription", card: { id, title, provider } }),
  m: moveDetail,
  D: ({ id, title, provider }) => ({ kind: "delete", card: { id, title, provider } }),
}

// Native controls keep their activation keys; typing never moves the cursor.
function belongsToControl(e: KeyboardEvent): boolean {
  const target = e.target
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable || target.closest("input, textarea, select, [contenteditable=true]")) return true
  return (e.key === "Enter" || e.key === " ") && target.closest("button, a, summary") !== null
}

// Each of these answers whether the key was theirs, and so is not to do what
// the browser would.

// Opens what a key opens for a task, unless it is away.
function openFor<Card extends { id: string; title: string }>(key: string, card: Card, opens: Record<string, (card: Card) => Overlay | null>, actions: BoardKeyActions): boolean {
  if (!(key in opens)) return false
  if (actions.refuseAway(card)) return true
  const overlay = opens[key](card)
  if (!overlay) return false
  actions.setOverlay(overlay)
  return true
}

function detailKey(key: string, card: CardDetail, actions: BoardKeyActions): boolean {
  const { detail, refuseAway, setOverlay } = actions
  switch (key) {
    case "s":
      if (!refuseAway(card)) {
        const placement = window.matchMedia("(min-width: 1024px)").matches ? "desktop" : "mobile"
        document.querySelector<HTMLButtonElement>(`[data-task-agent-action="${placement}"] ${PRIMARY_ACTION}`)?.click()
      }
      return true
    case "Escape":
      detail.close()
      return true
    case "o":
      openTaskURL(card, setOverlay)
      return true
    case "y":
      void detail.copyDescription(false)
      return true
    case "Y":
      void detail.copyFull(false)
      return true
    default:
      return openFor(key, card, detailDialogs, actions)
  }
}

// s is the panel's own agent button: open, resume or go to the agent.
function startAgent({ cursor, refuseAway, panelRef }: BoardKeyActions): boolean {
  if (refuseAway(cursor.card)) return true
  const start = panelRef.current?.querySelector<HTMLButtonElement>(PRIMARY_ACTION)
  if (!start || start.disabled) return false
  start.click()
  return true
}

function boardKey(key: string, actions: BoardKeyActions): boolean {
  const { cursor, setOverlay } = actions
  if (key in moves) {
    moves[key](cursor)
    return true
  }
  if (key in dialogs) {
    setOverlay(dialogs[key])
    return true
  }
  if (/^[1-5]$/.test(key)) {
    cursor.toColumn(Number(key) - 1)
    return true
  }
  switch (key) {
    case "s":
      return startAgent(actions)
    case "w":
      actions.nextWorkspace()
      return true
    case "z":
      actions.toggleEmpty()
      return true
    case "X":
      if (actions.doneCount === 0) return false
      setOverlay({ kind: "archive" })
      return true
    case "Enter":
      if (!cursor.card) return false
      void actions.detail.open(cursor.card.id)
      return true
    default:
      return cursor.card ? openFor(key, cursor.card, cardDialogs, actions) : false
  }
}

// An open dialog keeps the board's keys, but for Escape, which closes it, and
// ?, which turns it into the help or closes that.
function overlayKey(e: KeyboardEvent, { overlay, setOverlay }: BoardKeyActions) {
  if (e.key === "Escape") {
    e.preventDefault()
    setOverlay(noOverlay)
  } else if (e.key === "?") {
    setOverlay(overlay.kind === "help" ? noOverlay : { kind: "help" })
  }
}

// The board's keys. A layout effect, so the handler that knows of the detail
// dialog is in place in the same commit that shows it: an Escape pressed the
// moment it shows would otherwise reach the old handler. actions is memoized,
// as the handler is put back, after any other, whenever it changes.
export function useBoardKeys(actions: BoardKeyActions) {
  useLayoutEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || belongsToControl(e)) return
      if (actions.overlay.kind !== "none") {
        overlayKey(e, actions)
        return
      }
      const { card } = actions.detail
      // A dialog the board does not own (one the side panel opened, such as
      // the spawn dialog) keeps the keys for itself.
      const own = card ? ':not([aria-labelledby="task-detail-title"])' : ""
      if (document.querySelector(`[role="dialog"]${own}`)) return
      const taken = card ? detailKey(e.key, card, actions) : boardKey(e.key, actions)
      if (taken) e.preventDefault()
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [actions])
}
