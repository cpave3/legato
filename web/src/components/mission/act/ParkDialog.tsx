import { useState, type FormEvent } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { queryKeys } from "../../../lib/query"
import { parkWorkItem, type WorkPark } from "../../../lib/workActs"
import { WorkItemsError, type WorkItem } from "../../../lib/workItems"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { InlineNotice } from "../../ui/InlineNotice"
import { Notices } from "./Notices"

// ParkDialog parks an item with a reason, once the operator has seen what that
// stops. A list that changed meanwhile is shown again before anything is.
export function ParkDialog({ item, off, onClose }: { item: WorkItem; off: boolean; onClose: () => void }) {
  const park = usePark(item.task_id, off, onClose)
  const { listed, reason } = park
  const submit = (event: FormEvent) => {
    event.preventDefault()
    void (listed ? park.confirm(listed) : park.list())
  }
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <form onSubmit={submit} className="flex min-h-0 flex-col">
          <DialogHeader><DialogTitle>Park {item.key}</DialogTitle><DialogClose /></DialogHeader>
          <DialogBody className="flex flex-col gap-3">
            <label className="flex flex-col gap-1 text-sm text-lw-text">Why
              <input className="min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-raised px-3 text-base text-lw-text md:text-sm" value={reason} maxLength={300} autoFocus autoComplete="off" onChange={(event) => park.setReason(event.target.value)} />
            </label>
            {listed && <Stops park={listed} />}
            {park.changed && <InlineNotice variant="warning">What it stops changed meanwhile. This is the list now.</InlineNotice>}
            <Notices off={off} error={park.error} />
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" variant={listed ? "destructive" : "primary"} disabled={off || park.busy || reason.trim() === ""} aria-busy={park.busy}>{listed ? `Park ${item.key}` : "Show what it stops"}</Button>
          </DialogFooter>
        </form>
      </DialogPanel>
    </Dialog>
  )
}

function Stops({ park }: { park: WorkPark }) {
  if (!park.stops.length) return <p className="m-0 text-sm text-lw-text-2">It stops nothing: nothing of it runs or asks. The card stays where it is.</p>
  return (
    <div className="flex flex-col gap-1 text-sm text-lw-text-2">
      <p className="m-0">This is stopped and closed. The card stays where it is.</p>
      <ul aria-label="What parking stops" className="m-0 max-h-48 list-disc overflow-y-auto pl-5 text-lw-text">
        {park.stops.map((stop) => <li key={`${stop.act} ${stop.id}`} className="break-words">{stop.label}</li>)}
      </ul>
    </div>
  )
}

// parkAsListed parks an item, false when what that stops has changed.
async function parkAsListed(baseUrl: string, taskId: string, reason: string, park: WorkPark): Promise<boolean> {
  try {
    await parkWorkItem(baseUrl, taskId, reason, park.confirm)
    return true
  } catch (cause) {
    if (cause instanceof WorkItemsError && cause.status === 409) return false
    throw cause
  }
}

function usePark(taskId: string, off: boolean, onClose: () => void) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [reason, setReason] = useState("")
  const [listed, setListed] = useState<WorkPark | null>(null)
  const [changed, setChanged] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const call = async (act: () => Promise<void>) => {
    if (off || busy) return
    setBusy(true)
    setError("")
    try {
      await act()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    }
    setBusy(false)
  }
  const read = async () => setListed(await parkWorkItem(baseUrl, taskId, reason.trim()))
  return {
    reason, listed, changed, busy, error,
    setReason,
    list: () => call(read),
    confirm: (park: WorkPark) => call(async () => {
      if (await parkAsListed(baseUrl, taskId, reason.trim(), park)) {
        await client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) })
        return onClose()
      }
      await read()
      setChanged(true)
    }),
  }
}
