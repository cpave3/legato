import { useId, useState, type FormEvent } from "react"
import { useServer } from "../../../hooks/useServer"
import { conditionKinds, conditionOn, declareCondition, type WorkItemView } from "../../../lib/workItem"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { Notices } from "../act/Notices"
import { useOnce } from "../act/useOnce"

// Declaring what a work item waits for: the operator's, and off while Legato
// works out no states.

const field = "min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-raised px-3 text-sm text-lw-text"

export function DeclareDialog({ item, off, onClose }: { item: WorkItemView; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const id = useId()
  const [predicate, setPredicate] = useState<string>("merged")
  const [target, setTarget] = useState("")
  const [reason, setReason] = useState("")
  const act = useOnce(() => declareCondition(baseUrl, item.task_id, conditionOn(predicate, target, item.repos), reason.trim()), off, onClose)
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
