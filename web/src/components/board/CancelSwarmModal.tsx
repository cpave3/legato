import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"
import { useCallback, useEffect, useState } from "react"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { KeyHints } from "./KeyHints"
import { useServer } from "../../hooks/useServer"
import { cancelSwarm } from "../../lib/swarm"
import { couldNot } from "../../lib/couldNot"

interface CancelSwarmModalProps {
  taskId: string
  taskTitle: string
  isOpen: boolean
  onClose: () => void
  onConfirm: () => void
}

export function CancelSwarmModal({ taskId, taskTitle, isOpen, onClose, onConfirm }: CancelSwarmModalProps) {
  const { baseUrl } = useServer()
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")

  useEffect(() => {
    if (!isOpen) {
      setLoading(false)
      setError("")
    }
  }, [isOpen])

  const handleConfirm = useCallback(async () => {
    if (loading) return
    setLoading(true)
    setError("")
    try {
      await cancelSwarm(baseUrl, taskId)
      onConfirm()
    } catch (e) {
      setError(couldNot("cancel the swarm", e))
    } finally {
      setLoading(false)
    }
  }, [loading, baseUrl, taskId, onConfirm])

  useEffect(() => {
    if (!isOpen) return
    const handler = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return
      if (e.key === "y" || e.key === "Y") {
        e.preventDefault()
        handleConfirm()
      } else if (e.key === "n" || e.key === "N") {
        e.preventDefault()
        onClose()
      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [isOpen, onClose, handleConfirm])

  if (!isOpen) return null

  return (
    <Dialog open={isOpen} onClose={onClose}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Cancel swarm for {taskTitle}?</DialogTitle>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="space-y-3">
          {error && <InlineNotice variant="error">{error}</InlineNotice>}
          <p className="text-sm text-lw-text-2">
            Stops the conductor and every live worker, deletes the sub-tasks and clears the swarm from this card.
          </p>
          <KeyHints hints={[["y", "cancel swarm"], ["n", "keep it"], ["Esc", "close"]]} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" onClick={onClose} disabled={loading}>Keep swarm</Button>
          <Button variant="danger-outline" size="sm" onClick={handleConfirm} disabled={loading}>{loading ? "Cancelling…" : "Cancel swarm"}</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
