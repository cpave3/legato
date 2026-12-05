import { useEffect } from "react"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { KeyHints } from "./KeyHints"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"

interface DeleteTaskModalProps {
  open: boolean
  taskId: string
  taskTitle: string
  isRemote: boolean
  onClose: () => void
  onConfirm: () => void
  loading?: boolean
}

export function DeleteTaskModal({ open, taskId, taskTitle, isRemote, onClose, onConfirm, loading = false }: DeleteTaskModalProps) {
  useEffect(() => {
    if (!open) return
    const handler = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return
      if ((event.key === "y" || event.key === "Y") && !loading) {
        event.preventDefault()
        onConfirm()
      } else if (event.key === "n" || event.key === "N") {
        event.preventDefault()
        onClose()
      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [open, onConfirm, onClose, loading])

  return (
    <Dialog open={open} onClose={onClose} dismissible={!loading}>
      <DialogPanel className="max-w-sm">
        <DialogHeader><DialogTitle>Delete {taskId}</DialogTitle><DialogClose disabled={loading} /></DialogHeader>
        <DialogBody className="space-y-3">
          <p className="m-0 text-sm text-lw-text">{taskTitle}</p>
          {isRemote
            ? <InlineNotice variant="warning">This will remove the local reference only. The remote task will not be affected.</InlineNotice>
            : <p className="m-0 text-sm text-lw-text-2">The card is deleted from Legato. This can't be undone.</p>}
          <KeyHints hints={[["y", "confirm"], ["n", "cancel"], ["Esc", "close"]]} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" disabled={loading} onClick={onClose}>Cancel</Button>
          <Button variant="danger-outline" size="sm" disabled={loading} onClick={onConfirm}>{loading ? "Deleting…" : "Delete card"}</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
