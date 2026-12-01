import { useServer } from "../../../hooks/useServer"
import { clearCondition, type WorkItemView } from "../../../lib/workItem"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { InlineNotice } from "../../ui/InlineNotice"
import { Notices } from "./Notices"
import { useOnce } from "./useOnce"

// ClearDialog clears what a work item was declared to wait for. gone says the
// decision it is a choice of ended since.
export function ClearDialog({ item, condition, gone = false, off, onClose }: { item: Pick<WorkItemView, "task_id" | "key">; condition: { id: number; label: string }; gone?: boolean; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const act = useOnce(() => clearCondition(baseUrl, item.task_id, condition.id), off || gone, onClose)
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <DialogHeader><DialogTitle>Clear the wait for {condition.label}?</DialogTitle><DialogClose /></DialogHeader>
        <DialogBody className="flex flex-col gap-3">
          <p className="m-0 text-sm text-lw-text-2">{item.key} no longer waits for it. What else it waits for stands.</p>
          {gone && <InlineNotice>This no longer waits for you.</InlineNotice>}
          <Notices off={off} error={act.error} />
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button disabled={act.busy || off || gone} aria-busy={act.busy} onClick={act.run}>Clear it</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
