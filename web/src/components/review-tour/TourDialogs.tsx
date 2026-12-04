import { useState } from "react"
import { deleteReview, regenerateReview } from "../../lib/review"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import type { TourActions } from "./useTourActions"

type DialogProps = { open: boolean; onClose: () => void; actions: TourActions }

// RegenerateDialog replaces the current pass with one the agent writes again
// from the reviewer's guidance. Its draft outlives the dialog being closed.
export function RegenerateDialog({ open, onClose, actions, onRegenerated }: DialogProps & { onRegenerated: () => void }) {
  const [feedback, setFeedback] = useState("")
  const { busy } = actions
  function regenerate() {
    if (!feedback.trim()) return
    void actions.run(async () => {
      await regenerateReview(actions.baseUrl, actions.tourId, feedback.trim())
      setFeedback("")
      onClose()
      onRegenerated()
      return { message: "Review regeneration requested", variant: "success" }
    })
  }
  return <Dialog open={open} onClose={onClose} dismissible={!busy}>
    <DialogPanel className="max-w-lg">
      <DialogHeader><DialogTitle>Regenerate review</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
      <DialogBody className="space-y-3">
        <p className="text-xs text-zinc-400">Replace the current pass and tell the agent how to regenerate it.</p>
        <textarea aria-label="Regeneration feedback" rows={5} value={feedback} onChange={(event) => setFeedback(event.target.value)} className="w-full rounded border border-zinc-700 bg-zinc-950 p-3 text-sm outline-none focus:border-amber-600" placeholder="Focus on API compatibility, reduce chapter size…" />
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" size="sm" disabled={busy} onClick={onClose}>Cancel</Button>
        <Button variant="warning" size="sm" disabled={busy || !feedback.trim()} onClick={regenerate}>Regenerate</Button>
      </DialogFooter>
    </DialogPanel>
  </Dialog>
}

// DeleteDialog asks before the tour and everything said about it go.
export function DeleteDialog({ open, onClose, actions }: DialogProps) {
  const { busy } = actions
  return <Dialog open={open} onClose={onClose} dismissible={!busy}>
    <DialogPanel className="max-w-sm">
      <DialogHeader><DialogTitle>Delete review</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
      <DialogBody className="text-sm text-zinc-400">Delete the review and all of its steps, questions, and notes?</DialogBody>
      <DialogFooter>
        <Button variant="outline" size="sm" disabled={busy} onClick={onClose}>Cancel</Button>
        <Button variant="destructive" size="sm" disabled={busy} onClick={() => void actions.leave(() => deleteReview(actions.baseUrl, actions.tourId), onClose)}>Delete review</Button>
      </DialogFooter>
    </DialogPanel>
  </Dialog>
}
