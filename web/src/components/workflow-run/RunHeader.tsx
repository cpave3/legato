import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { UsageLine } from "../UsageLine"
import { WorkflowItemHeader } from "../workflow-canvas/WorkflowItemHeader"
import { StatePill, StepBar } from "../workflow-status/WorkflowRunStatus"
import type { WorkflowRunView } from "../../lib/workflow"
import { runState, runSubject, sourceLabel, stepSegments } from "../../lib/workflowView"
import { isTopStep } from "../../lib/workflowRunTree"
import { allRuns, asStepLike, definitionTitle, runLink, runWhen } from "./runParts"

// RunBar is the bar of the run's own steps; a loop's passes are under it in
// the list.
export function RunBar({ view, label, className }: { view: WorkflowRunView; label: string; className: string }) {
  const topSteps = (view.steps ?? []).filter(isTopStep)
  if (topSteps.length === 0) return null
  return <StepBar segments={stepSegments(view.run, topSteps.map(asStepLike))} label={label || runState(view.run).label} className={className} />
}

// RunFacts say what the run is of, each fact apart: its workflow, the run
// that called it, its card or subject, and when.
function RunFacts({ view, now }: { view: WorkflowRunView; now: number }) {
  const run = view.run
  const workflow = definitionTitle(view)
  const subject = run.related_task_id ? "" : runSubject(run)
  const when = runWhen(run, now)
  return <>
    {workflow && workflow !== run.workflow_title && <span>{workflow}</span>}
    {run.parent_run_id && <span>called by <Link to={runLink(run.parent_run_id)} className="text-lw-link">{run.parent_run_id}</Link>{run.parent_step_path && <> at <span className="font-lw-mono">{run.parent_step_path}</span></>}</span>}
    {run.related_task_id && <span>for <Link to={`/board?highlight_task=${encodeURIComponent(run.related_task_id)}`} className="text-lw-link">{run.related_task_id}</Link>{run.related_task_title && ` ${run.related_task_title}`}</span>}
    {subject && <span>{subject}</span>}
    {when && <span>{when}</span>}
  </>
}

// RunHeader is a run's page band: Workflows, the way back to the runs, the
// run's title, then its state, where it is, what it is of, what it used and
// its file; the page's actions at the right.
export function RunHeader({ view, now, where, actions }: { view: WorkflowRunView; now: number; where: string; actions?: ReactNode }) {
  const run = view.run
  const state = runState(run)
  return <WorkflowItemHeader back={allRuns} title={run.workflow_title} actions={actions} facts={<>
    <StatePill tone={state.tone} label={state.label} />
    {where && <span className="min-w-0 max-w-[18rem] truncate" title={where}>{where}</span>}
    <RunBar view={view} label={where} className="w-32 shrink-0 lg:w-44" />
    <RunFacts view={view} now={now} />
    <UsageLine filter="run" value={run.id} group="step" />
    <span className="break-all font-lw-mono">{run.id}</span>
    <span className="font-lw-mono" title={run.definition_source}>{sourceLabel(run.definition_source ?? "")}</span>
  </>} />
}
