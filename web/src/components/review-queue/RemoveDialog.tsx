import { ClipboardList, Loader2, Map as MapIcon, Trash2, Undo2 } from "lucide-react"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { entryLabel, isBriefEntry, type RemovalPlan } from "../../lib/reviewQueueGroups"
import { reviewQueueKey } from "../../lib/review"

// RemoveDialog says what removing does to each selected entry, and which
// stay because their loop waits on them, before anything is removed.

type Props = { open: boolean; plan: RemovalPlan; busy: boolean; onCancel: () => void; onConfirm: () => void }

export function RemoveDialog({ open, plan, busy, onCancel, onConfirm }: Props) {
  return (
    <Dialog open={open} onClose={onCancel} dismissible={!busy}>
      <DialogPanel className="max-w-md">
        <DialogHeader>
          <DialogTitle>{plan.going > 0 ? `Remove ${plan.going} from the queue?` : "Nothing can be removed"}</DialogTitle>
          <DialogClose disabled={busy} />
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {plan.going > 0 && <ul aria-label="Removed" className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
            {[...plan.tours, ...plan.briefs].map((item) => (
              <li key={reviewQueueKey(item)} className="flex gap-2.5 px-3 py-2.5">
                {isBriefEntry(item) ? <ClipboardList aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-text-2" /> : <MapIcon aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-text-2" />}
                <div className="min-w-0">
                  <p className="truncate text-lw-text">{entryLabel(item)}</p>
                  <p className="text-xs text-lw-text-2">{isBriefEntry(item) ? "Leaves the queue. The brief and its review loop stay." : "The tour and its comments are deleted."}</p>
                </div>
              </li>
            ))}
          </ul>}
          {plan.held.length > 0 && <div>
            <p className="flex items-center gap-1.5 text-lw-text-2"><Undo2 aria-hidden size={13} /> {plan.held.length === 1 ? "This one stays" : "These stay"}</p>
            <ul aria-label="Stays" className="mt-1.5 space-y-1.5">
              {plan.held.map((item) => (
                <li key={reviewQueueKey(item)} className="pl-5 text-lw-text-2">
                  <p className="truncate">{entryLabel(item)}</p>
                  <p className="text-xs">Its review loop waits on its items: acknowledge or flag them, or complete the brief.</p>
                </li>
              ))}
            </ul>
          </div>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" size="sm" disabled={busy} onClick={onCancel}>Cancel</Button>
          {plan.going > 0 && <Button variant="danger-outline" size="sm" disabled={busy} onClick={onConfirm}>
            {busy ? <Loader2 size={13} className="animate-spin" /> : <Trash2 size={13} />} Remove {plan.going} from the queue
          </Button>}
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
