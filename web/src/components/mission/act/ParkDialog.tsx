import { useEffect, useRef, useState, type FormEvent } from "react"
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
// stops. Asking for the list never parks: the form's own button, and Enter,
// only list. A list that changed meanwhile is shown, and asked for again,
// before anything is.
export function ParkDialog({ item, off, onClose }: { item: WorkItem; off: boolean; onClose: () => void }) {
  const park = usePark(item.task_id, off, onClose)
  const { listed, reason } = park
  const held = off || park.busy || reason.trim() === ""
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!held) void park.list()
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
            {park.changed && <InlineNotice variant="warning">What it stops changed meanwhile, so nothing was stopped. List it again to park.</InlineNotice>}
            <Notices off={off} error={park.error} />
          </DialogBody>
          <DialogFooter>
            {listed && <Button variant="destructive" className="mr-auto" disabled={held || park.changed} aria-busy={park.busy} onClick={() => void park.confirm(listed)}>Park {item.key}</Button>}
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" variant={listed && !park.changed ? "outline" : "primary"} disabled={held} aria-busy={park.busy}>{listed ? "List again" : "Show what it stops"}</Button>
          </DialogFooter>
        </form>
      </DialogPanel>
    </Dialog>
  )
}

// Stops has the focus as it is listed: what is pressed next is not what
// confirms it.
function Stops({ park }: { park: WorkPark }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => ref.current?.focus(), [park])
  const none = park.stops.length === 0
  return (
    <div ref={ref} tabIndex={-1} className="flex flex-col gap-1 text-sm text-lw-text-2 outline-none">
      {none ? <p className="m-0">It stops nothing: nothing of it runs or asks. The card stays where it is.</p> : <StopList park={park} />}
    </div>
  )
}

function StopList({ park }: { park: WorkPark }) {
  return <>
    <p className="m-0">This is stopped and closed. The card stays where it is.</p>
    <ul aria-label="What parking stops" className="m-0 max-h-48 list-disc overflow-y-auto pl-5 text-lw-text">
      {park.stops.map((stop) => <li key={`${stop.act} ${stop.id}`} className="break-words">{stop.label}</li>)}
    </ul>
  </>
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
    list: () => call(async () => {
      await read()
      setChanged(false)
    }),
    confirm: (park: WorkPark) => call(async () => {
      if (await parkAsListed(baseUrl, taskId, reason.trim(), park)) {
        await client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) })
        return onClose()
      }
      setChanged(true)
      await read()
    }),
  }
}
