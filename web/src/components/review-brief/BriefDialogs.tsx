import { MessageSquare } from "lucide-react"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { BriefText, SeverityDot } from "./parts"
import type { BriefEntry } from "../../lib/briefItems"

// The brief page's confirmations: Complete with open items lists them
// before they are acknowledged; Remove says what stays.

function OpenItemIcon({ entry }: { entry: BriefEntry }) {
  if (entry.state === "answered") return <MessageSquare aria-hidden size={13} className="mt-0.5 shrink-0 text-lw-needs" />
  if (entry.state === "waiting") return <span aria-hidden className="mt-1.5 size-2 shrink-0 rounded-full bg-lw-live" />
  return <SeverityDot severity={entry.item.severity} className="mt-1.5" />
}

type CompleteProps = { open: BriefEntry[]; busy: boolean; onCancel: () => void; onConfirm: () => void }

export function CompleteDialog({ open, busy, onCancel, onConfirm }: CompleteProps) {
  return (
    <Dialog open onClose={onCancel} dismissible={!busy}>
      <DialogPanel className="max-w-md">
        <DialogHeader><DialogTitle>Complete with {open.length} open?</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
        <DialogBody className="space-y-3 text-sm text-lw-text">
          <p>{open.length === 1 ? "This is marked acknowledged:" : "These are marked acknowledged:"}</p>
          <ul aria-label="Open items" className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
            {open.map((entry) => (
              <li key={entry.item.id} className="flex gap-2.5 px-3 py-2.5">
                <OpenItemIcon entry={entry} />
                <div className="min-w-0">
                  <p><BriefText text={entry.item.title} /></p>
                  {entry.state === "waiting" && <p className="mt-0.5 text-xs text-lw-text-2">Your question stays with it. A late answer still shows on the brief.</p>}
                </div>
              </li>
            ))}
          </ul>
          <p>The brief leaves your review queue, and the review loop goes on.</p>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" disabled={busy} onClick={onCancel}>Keep reviewing</Button>
          <Button size="sm" disabled={busy} onClick={onConfirm}>Acknowledge {open.length} and complete</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}

type RemoveProps = { open: boolean; busy: boolean; onCancel: () => void; onConfirm: () => void }

export function RemoveBriefDialog({ open, busy, onCancel, onConfirm }: RemoveProps) {
  return (
    <Dialog open={open} onClose={onCancel} dismissible={!busy}>
      <DialogPanel className="max-w-sm">
        <DialogHeader><DialogTitle>Remove the brief from the queue?</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
        <DialogBody className="text-sm text-lw-text-2">The brief and its review loop stay, and a later brief comes back to the queue. A brief the loop waits on stays until you work through it.</DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" disabled={busy} onClick={onCancel}>Cancel</Button>
          <Button variant="danger-outline" size="sm" disabled={busy} onClick={onConfirm}>Remove</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
