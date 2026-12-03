import { useServer } from "../../../hooks/useServer"
import { canPark } from "../../../lib/workActs"
import { triggerWorkflowStep, workflowStepAction, type GateDetails } from "../../../lib/workflow"
import { GateSubjectLine } from "../../GateSubjectLine"
import { ManualWorkflowStepAction } from "../../ManualWorkflowStepAction"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { DecisionChoices } from "./DecisionAction"
import { DialogNotices, ReadFailed, type DecisionDialogProps } from "./parts"
import { useActs } from "./useActs"
import { useDecisionRun } from "./useDecisionRun"

// DecideDialog is a decision's own choices, in place.
export function DecideDialog(props: DecisionDialogProps) {
  const { item, decision, off, gone, onClose } = props
  const acts = useActs()
  const ofRun = decision.kind === "gate" || decision.kind === "manual_step"
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <DialogHeader><DialogTitle>{item.key}: {decision.verb}</DialogTitle><DialogClose /></DialogHeader>
        <DialogBody className="flex flex-col gap-3">
          <p className="m-0 break-words text-sm text-lw-text">{decision.reason}</p>
          {decision.waiting && <p role="status" className="m-0 text-sm text-lw-text-2">{decision.waiting.text}</p>}
          <fieldset disabled={off || gone} className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
            {ofRun ? <StepChoices {...props} /> : <DecisionChoices item={item} decision={decision} off={off || gone} />}
          </fieldset>
          <DialogNotices {...props} />
        </DialogBody>
        <DialogFooter>
          {canPark(item) && <Button variant="ghost" className="mr-auto" disabled={off} onClick={() => acts.park(item)}>Park…</Button>}
          <Button variant="outline" onClick={onClose}>Close</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}

type StepProps = DecisionDialogProps & ReturnType<typeof useDecisionRun> & { take: (choice: string, call: (baseUrl: string, run: string, step: string) => Promise<unknown>) => Promise<void> }

// StepChoices are a gate's, or a manual step's own button, as its run's page
// has them.
function StepChoices(props: DecisionDialogProps) {
  const { item, decision, onClose } = props
  const { baseUrl } = useServer()
  const acts = useActs()
  const run = useDecisionRun(decision)
  if (run.error) return <ReadFailed error={run.error} />
  if (!run.step) return <p className="m-0 text-sm text-lw-text-2">{run.data ? "The run has no such step now." : "Reading the run…"}</p>
  const take: StepProps["take"] = async (choice, call) => {
    if (await acts.take(item, decision, choice, () => call(baseUrl, decision.on?.run_id ?? "", decision.on?.step ?? ""))) onClose()
  }
  return decision.kind === "gate" ? <Gate {...props} {...run} take={take} /> : <Start {...props} {...run} take={take} />
}

// Start is not drawn while it is off: its own question is a dialog of its own.
function Start({ step, off, gone, take }: StepProps) {
  if (!step || off || gone) return null
  return <ManualWorkflowStepAction step={step} label="Start" onTrigger={(force) => take("start", (baseUrl, run, path) => triggerWorkflowStep(baseUrl, run, path, force))} />
}

function Gate({ item, decision, data, take }: StepProps) {
  const { busy } = useActs().said(item, decision)
  const { title, body, subject, options = ["Continue", "Stop"] } = (data?.details?.[decision.on?.step ?? ""] ?? {}) as Partial<GateDetails>
  return <>
    {title && <p className="m-0 text-sm font-medium text-lw-text">{title}</p>}
    {subject && <GateSubjectLine className="m-0 text-sm text-lw-text-2" subject={subject} />}
    {body && <p className="m-0 whitespace-pre-wrap break-words text-sm text-lw-text-2">{body}</p>}
    {options.map((option, i) => (
      <Button key={option} variant={i === 0 ? "primary" : "outline"} className="min-h-11 w-full" disabled={busy} onClick={() => { void take(`choose:${option}`, (baseUrl, run, path) => workflowStepAction(baseUrl, run, path, `choose:${option}`)) }}>{option}</Button>
    ))}
  </>
}
