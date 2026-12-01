import { useServer } from "../../../hooks/useServer"
import { clearCondition, type WorkItemView } from "../../../lib/workItem"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { Notices } from "./Notices"
import { useOnce } from "./useOnce"

// ClearDialog clears what a work item was declared to wait for.
export function ClearDialog({ item, condition, off, onClose }: { item: Pick<WorkItemView, "task_id" | "key">; condition: { id: number; label: string }; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const act = useOnce(() => clearCondition(baseUrl, item.task_id, condition.id), off, onClose)
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <DialogHeader><DialogTitle>Clear the wait for {condition.label}?</DialogTitle><DialogClose /></DialogHeader>
        <DialogBody className="flex flex-col gap-3">
          <p className="m-0 text-sm text-lw-text-2">{item.key} no longer waits for it. What else it waits for stands.</p>
          <Notices off={off} error={act.error} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button disabled={act.busy || off} aria-busy={act.busy} onClick={act.run}>Clear it</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
