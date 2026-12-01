import { useId, useState, type FormEvent } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { queryKeys } from "../../../lib/query"
import { clearCondition, conditionKinds, conditionOn, declareCondition, type WorkItemView } from "../../../lib/workItem"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { InlineNotice } from "../../ui/InlineNotice"

// Declaring what a work item waits for, and clearing it: both are the
// operator's, and off while Legato works out no states.

// useAct does a thing once, reads every item again and closes.
function useAct(act: () => Promise<unknown>, off: boolean, onClose: () => void) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function run() {
    if (off || busy) return
    setBusy(true)
    setError("")
    try {
      await act()
      await client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) })
      onClose()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      setBusy(false)
    }
  }
  return { busy, error, run: () => { void run() } }
}

function Notices({ off, error }: { off: boolean; error: string }) {
  return <>
    {off && <InlineNotice>This is off until Legato works out states again.</InlineNotice>}
    {error && <InlineNotice variant="error">{error}</InlineNotice>}
  </>
}

const field = "min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-raised px-3 text-sm text-lw-text"

export function DeclareDialog({ item, off, onClose }: { item: WorkItemView; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const id = useId()
  const [predicate, setPredicate] = useState<string>("merged")
  const [target, setTarget] = useState("")
  const [reason, setReason] = useState("")
  const act = useAct(() => declareCondition(baseUrl, item.task_id, conditionOn(predicate, target, item.repos), reason.trim()), off, onClose)
  const kind = conditionKinds.find((each) => each.predicate === predicate) ?? conditionKinds[0]
  const ready = target.trim() !== "" && reason.trim() !== ""
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (ready) act.run()
  }
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <form onSubmit={submit}>
          <DialogHeader><DialogTitle>What {item.key} waits for</DialogTitle><DialogClose /></DialogHeader>
          <DialogBody className="flex flex-col gap-3">
            <label className="flex flex-col gap-1 text-sm text-lw-text" htmlFor={`${id}-kind`}>Waits for
              <select id={`${id}-kind`} className={field} value={predicate} onChange={(event) => setPredicate(event.target.value)}>
                {conditionKinds.map((each) => <option key={each.predicate} value={each.predicate}>{each.label}</option>)}
              </select>
            </label>
            <label className="flex flex-col gap-1 text-sm text-lw-text" htmlFor={`${id}-target`}>{kind.target}
              <input id={`${id}-target`} className={field} value={target} placeholder={kind.hint} autoComplete="off" onChange={(event) => setTarget(event.target.value)} />
            </label>
            <label className="flex flex-col gap-1 text-sm text-lw-text" htmlFor={`${id}-reason`}>Why
              <input id={`${id}-reason`} className={field} value={reason} maxLength={300} autoComplete="off" onChange={(event) => setReason(event.target.value)} />
            </label>
            <Notices off={off} error={act.error} />
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={!ready || act.busy || off} aria-busy={act.busy}>Add the wait</Button>
          </DialogFooter>
        </form>
      </DialogPanel>
    </Dialog>
  )
}

export function ClearDialog({ item, condition, off, onClose }: { item: WorkItemView; condition: { id: number; label: string }; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const act = useAct(() => clearCondition(baseUrl, item.task_id, condition.id), off, onClose)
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
