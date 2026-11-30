import type { WorkflowTriggerRequest } from "../../lib/board"
import type { BoardCard, CardDetail } from "../../lib/board-types"

// The task a dialog acts on: a context menu or the detail panel opens one for
// a task that need not be the one under the cursor.
export type TaskRef = Pick<BoardCard, "id" | "title"> & { provider?: string }
export type MoveCard = Pick<BoardCard, "id" | "title" | "status" | "workspace_id">

// The dialogs that act on a task, and what they need of it.
interface CardOverlays {
  move: MoveCard
  delete: TaskRef
  linkPR: TaskRef
  editTitle: TaskRef
  editDescription: TaskRef
  cancelSwarm: TaskRef
  handoff: BoardCard
}

// The one dialog the board shows.
export type Overlay =
  | { kind: "none" | "create" | "archive" | "archived" | "search" | "import" | "help" | "worktree" }
  | { [K in keyof CardOverlays]: { kind: K; card: CardOverlays[K] } }[keyof CardOverlays]
  | { kind: "openURL"; providerURL: string; provider: string; prURL: string }
  | { kind: "workflowInput"; request: WorkflowTriggerRequest }

export const noOverlay: Overlay = { kind: "none" }

// The task of the open dialog, when it is of that kind.
export function overlayCard<K extends keyof CardOverlays>(overlay: Overlay, kind: K): CardOverlays[K] | null {
  return overlay.kind === kind ? (overlay as { card: CardOverlays[K] }).card : null
}

export function moveDetail(card: CardDetail): Overlay {
  return { kind: "move", card: { id: card.id, title: card.title, status: card.status, workspace_id: card.workspace_id } }
}

// Opens the address a task has in its provider or its pull request, or the
// dialog that asks which when it has both.
export function openTaskURL(card: CardDetail, setOverlay: (overlay: Overlay) => void) {
  const providerURL = card.remote_meta?.url || ""
  const prURL = card.pr_meta?.pr_url || ""
  if (providerURL && prURL) {
    setOverlay({ kind: "openURL", providerURL, provider: card.provider, prURL })
  } else if (providerURL || prURL) {
    window.open(providerURL || prURL, "_blank")
  }
}

export function errorMessage(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) return error.message
  return fallback
}
