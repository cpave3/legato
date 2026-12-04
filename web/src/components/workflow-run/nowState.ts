// What the Now panel's states share: the fold over a run's graph, whether a
// step asks, and calls that say why they failed.
import { createContext } from "react"
import { useServer } from "../../hooks/useServer"
import { useAction } from "../../hooks/useAction"
import { workflowStepAction, type WorkflowRunView, type WorkflowStepRun } from "../../lib/workflow"
import { stepPathOf } from "../../lib/workflowRunTree"
import type { Tone } from "../../lib/workflowView"

// NowFold is set over a run's graph, where the Now panel is a card that
// folds; the step list's page draws it as it always has.
export const NowFold = createContext<{ folded: boolean; toggle: () => void } | null>(null)

// asked says a decision of the run is of a step, as the state engine has it.
export function asked(view: WorkflowRunView, step: WorkflowStepRun): boolean {
  return Boolean(view.work?.decisions?.some(d => d.run?.step === stepPathOf(step)))
}

// askedTone is a step's tone while it asks, for sure and not as last known.
export function askedTone(view: WorkflowRunView, step: WorkflowStepRun, tone: Tone): Tone {
  return view.work?.decisions?.some(d => d.run?.step === stepPathOf(step) && !d.last_known) ? "needs" : tone
}

// useStepAction takes an action on a step (StepAction on the server), and
// says why one was refused.
export function useStepAction(runId: string, step: string, refresh: () => Promise<void>) {
  const { baseUrl } = useServer()
  const { run, busy, error } = useAction()
  const act = (action: string) => run(async () => { await workflowStepAction(baseUrl, runId, step, action); await refresh() })
  return { act, busy, error }
}
