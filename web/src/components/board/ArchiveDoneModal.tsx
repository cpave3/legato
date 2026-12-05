import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"
import { useEffect } from "react"
import { Button } from "../ui/Button"
import { KeyHints } from "./KeyHints"

interface ArchiveDoneModalProps {
  open: boolean
  count: number
  onClose: () => void
  onConfirm: () => void
  loading?: boolean
}

export function ArchiveDoneModal({ open, count, onClose, onConfirm, loading = false }: ArchiveDoneModalProps) {
  useEffect(() => {
    if (!open) return
    const handler = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return
      if ((e.key === "y" || e.key === "Y") && !loading) {
        e.preventDefault()
        onConfirm()
      } else if (e.key === "n" || e.key === "N") {
        e.preventDefault()
        onClose()
      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [open, onConfirm, onClose, loading])

  if (!open) return null

  const cardWord = count === 1 ? "card" : "cards"

  return (
    <Dialog open={open} onClose={onClose}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Archive {count} done {cardWord}?</DialogTitle>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="space-y-3">
          <p className="m-0 text-sm text-lw-text-2">Archived cards leave the board and can be restored later.</p>
          <KeyHints hints={[["y", "confirm"], ["n", "cancel"], ["Esc", "close"]]} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose}>Cancel</Button>
          <Button size="sm" onClick={onConfirm} disabled={loading}>{loading ? "Archiving…" : "Archive"}</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
