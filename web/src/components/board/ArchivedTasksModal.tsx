import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogClose } from "../ui/Dialog"
import { useEffect, useState } from "react"
import { Archive, ArchiveRestore } from "lucide-react"
import { Button } from "../ui/Button"
import { EmptyState } from "../ui/EmptyState"
import { InlineNotice } from "../ui/InlineNotice"
import { LoadingState } from "../ui/LoadingState"
import { useServer } from "../../hooks/useServer"
import { fetchArchivedTasks, restoreTask } from "../../lib/board"
import type { BoardCard } from "../../lib/board-types"

export function ArchivedTasksModal({ open, onClose, onRestored }: { open: boolean; onClose: () => void; onRestored: () => void }) {
  const { baseUrl } = useServer()
  const [cards, setCards] = useState<BoardCard[]>([])
  const [busy, setBusy] = useState("")
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  useEffect(() => {
    if (!open) return
    let current = true
    setLoading(true)
    setError("")
    fetchArchivedTasks(baseUrl)
      .then(cards => { if (current) setCards(cards) })
      .catch(reason => { if (current) setError(reason instanceof Error ? reason.message : "Could not load the archived cards") })
      .finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [open, baseUrl])
  if (!open) return null
  const restore = async (id: string) => {
    setBusy(id)
    setError("")
    try {
      await restoreTask(baseUrl, id)
      setCards((current) => current.filter((card) => card.id !== id))
      onRestored()
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Could not restore the card")
    } finally {
      setBusy("")
    }
  }
  return <Dialog open={open} onClose={onClose}>
    <DialogPanel className="max-w-xl">
      <DialogHeader>
        <DialogTitle>Archived cards</DialogTitle>
        <DialogClose aria-label="Close" />
      </DialogHeader>
      <DialogBody className="max-h-96 space-y-0 p-2">
        {error && <InlineNotice variant="error" className="m-2">{error}</InlineNotice>}
        {loading && <LoadingState label="Loading archived cards…" />}
        {!loading && !error && cards.length === 0 && <EmptyState icon={Archive} title="No archived cards" level={3} className="min-h-32" />}
        {cards.map((card) => <div key={card.id} className="flex items-center gap-3 rounded-md px-3 py-2 hover:bg-lw-raised">
          <div className="min-w-0 flex-1"><div className="truncate text-sm text-lw-text">{card.title}</div><div className="flex gap-2 text-xs text-lw-text-2"><span className="font-lw-mono">{card.id}</span><span>{card.status}</span></div></div>
          <Button variant="outline" size="sm" disabled={busy === card.id} onClick={() => restore(card.id)}><ArchiveRestore size={14} aria-hidden="true" />Restore</Button>
        </div>)}
      </DialogBody>
    </DialogPanel>
  </Dialog>
}
