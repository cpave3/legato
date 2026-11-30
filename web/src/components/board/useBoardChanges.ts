import { useState } from "react"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { archiveDone, createTask, deleteTask, fetchCard, patchTask, type PatchTaskResult, type WorkflowTriggerRequest } from "../../lib/board"
import type { BoardCard, Workspace } from "../../lib/board-types"
import { errorMessage, noOverlay, overlayCard, type Overlay } from "./boardOverlay"
import type { AwayTasks } from "./useAwayTasks"
import type { TaskDetail } from "./useTaskDetail"

export type PendingAction = "create" | "move" | "delete" | "archive" | "title" | "description"

export interface NewTask {
  title: string
  description: string
  column: string
  priority: string
  workspace_id: number | null
}

// A workflow the move started that waits on the operator.
function waitingTrigger(result: PatchTaskResult): WorkflowTriggerRequest | undefined {
  return result.triggers?.find((trigger) => trigger.status === "waiting_input" || trigger.status === "waiting_confirmation")
}

// The changes the board's dialogs and drags make, one at a time. A dialog
// stays open on a change that was refused; its refusal is said in the
// server's words.
export function useBoardChanges({ cards, workspaces, refresh, follow, overlay, setOverlay, detail, away }: {
  cards: BoardCard[]
  workspaces: Workspace[]
  refresh: () => Promise<void>
  // The cursor goes with a moved card.
  follow: (cardId: string) => void
  overlay: Overlay
  setOverlay: (overlay: Overlay) => void
  detail: TaskDetail
  away: AwayTasks
}) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const [pending, setPending] = useState<PendingAction | null>(null)

  const run = async (action: PendingAction, failure: string, change: () => Promise<void>, onFailed?: () => void) => {
    if (pending) return
    setPending(action)
    try {
      await change()
    } catch (error) {
      addToast(errorMessage(error, failure), "error")
      onFailed?.()
    } finally {
      setPending(null)
    }
  }

  // The dialog's change was made: it closes, and the board shows it.
  const done = (message: string) => {
    setOverlay(noOverlay)
    refresh()
    addToast(message, "success")
  }

  const create = (values: NewTask) => run("create", "Could not create the task", async () => {
    await createTask(baseUrl, values)
    done("Task created")
  })

  const move = async (column: string) => {
    const card = overlayCard(overlay, "move")
    if (!card || card.status === column) return
    await run("move", "Could not move the task", async () => {
      const waiting = waitingTrigger(await patchTask(baseUrl, card.id, { column }))
      follow(card.id)
      done(`Moved task to ${column}`)
      if (waiting) setOverlay({ kind: "workflowInput", request: waiting })
    })
  }

  const moveWorkspace = async (workspaceId: number | null) => {
    const card = overlayCard(overlay, "move")
    if (!card || card.workspace_id === workspaceId) return
    await run("move", "Could not move the task to a workspace", async () => {
      await patchTask(baseUrl, card.id, { workspace_id: workspaceId })
      done(`Moved task to ${workspaces.find((workspace) => workspace.id === workspaceId)?.name ?? "Unassigned"}`)
    })
  }

  // A card dropped on a column: within its own, placed before the card
  // named (null: last); into another, moved there and placed the same way.
  // A drop on a rail names no place, and the card goes last.
  const drop = async (cardId: string, column: string, before?: string | null) => {
    const card = cards.find((candidate) => candidate.id === cardId)
    if (!card || pending) return
    const reorder = card.status === column
    if (reorder && before === undefined) return
    if (away.refuse(card)) return
    await run("move", reorder ? "Could not reorder the task" : "Could not move the task", async () => {
      const waiting = waitingTrigger(await patchTask(baseUrl, card.id, reorder ? { before } : { column, before }))
      if (waiting) setOverlay({ kind: "workflowInput", request: waiting })
      follow(card.id)
      refresh()
      if (!reorder) addToast(`Moved task to ${column}`, "success")
    }, () => {
      // A drop is refused mostly when the board changed under it: show the
      // board as it is now.
      refresh()
    })
  }

  const remove = async () => {
    const card = overlayCard(overlay, "delete")
    if (!card) return
    await run("delete", "Could not delete the task", async () => {
      await deleteTask(baseUrl, card.id)
      if (detail.card?.id === card.id) detail.close()
      done("Task deleted")
    })
  }

  const archive = () => run("archive", "Could not archive done tasks", async () => {
    await archiveDone(baseUrl)
    done("Done tasks archived")
  })

  const saveTitle = async (title: string) => {
    const card = overlayCard(overlay, "editTitle")
    if (!card) return
    await run("title", "Could not update the task title", async () => {
      await patchTask(baseUrl, card.id, { title })
      if (detail.card?.id === card.id) detail.setCard({ ...detail.card, title })
      done("Task title updated")
    })
  }

  const saveDescription = async (description: string) => {
    const card = overlayCard(overlay, "editDescription")
    if (!card) return
    await run("description", "Could not update the task description", async () => {
      await patchTask(baseUrl, card.id, { description })
      setOverlay(noOverlay)
      if (detail.card?.id === card.id) detail.setCard(await fetchCard(baseUrl, card.id))
      refresh()
      addToast("Task description updated", "success")
    })
  }

  return { pending, create, move, moveWorkspace, drop, remove, archive, saveTitle, saveDescription }
}

export type BoardChanges = ReturnType<typeof useBoardChanges>
