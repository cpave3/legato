// What a run's graph shows beside it: a step's or a trigger's panel, and
// the outline of its steps.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { agentLink } from "../../hooks/useRunGraph"
import type { GraphNode, ReviewRunDetails, WorkflowAttempt, WorkflowRunView, WorkflowStepRun } from "../../lib/workflow"
import { redactSecrets, stepTypeLabel, triggerName, yamlText } from "../../lib/workflowGraph"
import { instancesOf, templatePath } from "../../lib/workflowRunGraph"
import { runStepTree, stepPathOf, type RunStepNode } from "../../lib/workflowRunTree"
import { toneText } from "../../lib/workflowTones"
import { stepMark } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
import { StepYaml } from "../StepYaml"
import { ReviewLoopFacts } from "../ReviewLoopFacts"
import { PanelClose } from "../workflow-canvas/DockCard"
import { floatingPanel, redact } from "../workflow-canvas/canvasStyles"
import { Artifact } from "./RunArtifact"
import { ReviewsPosted } from "./RunReviewLoop"
import { ChildRunLine, ValueSection } from "./RunStepRows"
import { StepTraceSection } from "./RunTrace"
import { CapturedBadge, TrialRefusals } from "./RunShadow"
import { asStepLike, attemptAgent, attemptLabel, clock, objectEntries, stepDuration, stepOutputs } from "./runParts"

function PanelAttempts({ attempts, runId, secrets }: { attempts: WorkflowAttempt[]; runId: string; secrets: string[] }) {
  if (attempts.length === 0) return null
  return <div><h3 className="mb-1 text-xs text-lw-text-2">Attempts</h3>
    <ul aria-label="Attempts" className="space-y-2">{attempts.map(attempt => <li key={attempt.id} className="rounded-lg border border-lw-line p-2.5 text-lw-text-2">
      <p className="text-lw-text">Attempt {attempt.attempt_number} · {attempt.status.replaceAll("_", " ")}</p>
      <p className="font-lw-mono text-xs">{clock(attempt.started_at)}{attempt.ended_at && <> → {clock(attempt.ended_at)}</>}</p>
      {(attempt.agent_kind || attempt.tier) && <p>{attemptLabel(attempt)}</p>}
      {attempt.working_dir && <p className="break-all font-lw-mono text-xs text-lw-faint">{attempt.working_dir}</p>}
      {attempt.error && <p className="text-lw-error">{redact(attempt.error, secrets)}</p>}
      {attempt.agent_session_id && attemptAgent(attempt) ? <Button asChild variant="outline" size="sm" className="mt-1.5"><Link to={agentLink(attemptAgent(attempt), runId)}>Open agent</Link></Button> : null}
    </li>)}</ul>
  </div>
}

function PanelReviewLoop({ details, now }: { details?: ReviewRunDetails; now: number }) {
  if (!details) return null
  return <div><h3 className="mb-1 text-xs text-lw-text-2">Review loop</h3>
    <p>{details.summary || details.phase.replaceAll("_", " ")}</p>
    {details.loop_id ? <div className="text-lw-text-2"><ReviewLoopFacts details={details} now={now} /></div> : <p className="text-lw-text-2">Pass {details.pass} · {details.blocking_open} blocking</p>}
    <ReviewsPosted details={details} linkClass="text-lw-link underline" />
  </div>
}

function PanelHead({ kind, title, onClose }: { kind: ReactNode; title: string; onClose?: () => void }) {
  return <div className="flex items-start gap-2">
    <div className="min-w-0 flex-1">
      <p className="m-0 text-xs font-medium text-lw-text-2">{kind}</p>
      <h2 className="mt-0.5 text-base font-semibold">{title}</h2>
    </div>
    <PanelClose onClose={onClose} />
  </div>
}

// StepFacts are what stands out about the step's newest instance: its pass,
// its error, a warning about its output, the run it started.
function StepFacts({ step, instances, secrets }: { step?: WorkflowStepRun; instances: number; secrets: string[] }) {
  if (!step) return null
  return <>
    {step.pass != null && <p className="text-lw-text-2">Pass {step.pass + 1}{instances > 1 && <> of the {instances} it ran in</>}</p>}
    {step.error && <p className="mt-1 whitespace-pre-wrap break-words text-lw-error">{redact(step.error, secrets)}</p>}
    {step.output_warning && <p className="mt-1 text-lw-needs">{step.output_warning}</p>}
    <ChildRunLine id={step.child_run_id} className="mt-1" />
  </>
}

// RunStepPanel is one step of a run, beside its graph: what went in and
// came out, every attempt, its artifacts, a review loop's passes, and its
// YAML from the run's own copy, with the run's secrets hidden.
export function RunStepPanel({ view, node, runId, secrets, state, onClose, now }: { view: WorkflowRunView; node: GraphNode; runId: string; secrets: string[]; state?: string; onClose?: () => void; now: number }) {
  const graphStep = node.step!
  // A loop's body's step is shown at its newest pass (graph version 2).
  const instances = instancesOf(view, graphStep.path || graphStep.id)
  const step = instances[instances.length - 1] as WorkflowStepRun | undefined
  const path = step ? stepPathOf(step) : graphStep.path || graphStep.id
  const attempts = (view.attempts ?? []).filter(attempt => stepPathOf(attempt) === path)
  const artifacts = (view.artifacts ?? []).filter(artifact => stepPathOf(artifact) === path)
  const clamp = Boolean(onClose)
  const yaml = redact(yamlText(redactSecrets(graphStep.definition, new Set(secrets))), secrets)
  return <aside aria-label={graphStep.title} className={cn("flex min-w-0 flex-col gap-4 rounded-xl border border-lw-line bg-lw-surface p-4 text-body-dense", onClose && floatingPanel)}>
    <div>
      <PanelHead kind={<>Step · {stepTypeLabel(graphStep.type)}{state && <> · {state}</>}{step?.captured && <> <CapturedBadge className="ml-1" /></>}</>} title={graphStep.title} onClose={onClose} />
      <StepFacts step={step} instances={instances.length} secrets={secrets} />
    </div>
    <ValueSection title="Inputs" values={step ? objectEntries(step.resolved_inputs_json) : []} secrets={secrets} clamp={clamp} />
    <ValueSection title="Outputs" values={step ? stepOutputs(step, artifacts) : []} secrets={secrets} clamp={clamp} />
    <PanelAttempts attempts={attempts} runId={runId} secrets={secrets} />
    <TrialRefusals lines={step?.trial_refusals} />
    {step && <StepTraceSection path={path} />}
    {artifacts.length > 0 && <div className="grid gap-2"><h3 className="text-xs text-lw-text-2">Artifacts</h3>{artifacts.map(artifact => <Artifact key={artifact.id} artifact={artifact} />)}</div>}
    <PanelReviewLoop details={view.details?.[path] as ReviewRunDetails | undefined} now={now} />
    <StepYaml yaml={yaml} source={view.run.definition_source} />
  </aside>
}

export function RunTriggerPanel({ node, started, onClose }: { node: GraphNode; started: boolean; onClose?: () => void }) {
  const trigger = node.trigger!
  const summary = trigger.summary || triggerName(trigger.kind)
  return <aside aria-label={summary} className={cn("flex flex-col gap-2 rounded-xl border border-lw-line bg-lw-surface p-4 text-body-dense", onClose && floatingPanel)}>
    <PanelHead kind={<>Trigger · {triggerName(trigger.kind)}</>} title={summary} onClose={onClose} />
    <p className="text-lw-text-2">{started ? "This trigger started this run." : "This run was not started by this trigger."}</p>
    {trigger.definition && <pre className="overflow-x-auto rounded-lg border border-lw-line bg-lw-ground p-3 font-lw-mono text-xs">{yamlText(trigger.definition)}</pre>}
  </aside>
}

// StepOutline is the run's steps as a list over its graph: each one's
// state, title and time; choosing one selects its node and centres it.
export function StepOutline({ steps, run, now, selected, onPick }: { steps: WorkflowStepRun[]; run: WorkflowRunView["run"]; now: number; selected: string | null; onPick: (node: string) => void }) {
  const rows: ReactNode[] = []
  const walk = (nodes: RunStepNode<WorkflowStepRun>[], depth: number) => {
    for (const { step, passes } of nodes) {
      const node = `step:${templatePath(stepPathOf(step))}`
      const mark = stepMark(asStepLike(step), run)
      rows.push(<li key={stepPathOf(step)}>
        <button type="button" onClick={() => onPick(node)} style={{ paddingLeft: `${0.5 + depth}rem` }} className={cn("grid min-h-8 w-full grid-cols-[1rem_minmax(0,1fr)_auto] items-center gap-2 rounded-md py-1 pr-2 text-left text-body-dense hover:bg-lw-raised", node === selected && "bg-lw-selected", step.status === "pending" && "text-lw-text-2")}>
          <span aria-hidden="true" className={cn("text-center", mark.tone ? toneText[mark.tone] : "text-lw-faint")}>{mark.glyph}</span>
          <span className="truncate">{step.title || step.step_id}</span>
          <span className="font-lw-mono text-xs text-lw-faint">{step.status === "skipped" ? "skipped" : stepDuration(step, now)}</span>
        </button>
      </li>)
      for (const pass of passes) {
        rows.push(<li key={`${stepPathOf(step)}/${pass.pass}`} style={{ paddingLeft: `${1.5 + depth}rem` }} className="pt-1 text-xs text-lw-text-2">Pass {pass.pass + 1}</li>)
        walk(pass.steps, depth + 1)
      }
    }
  }
  walk(runStepTree(steps), 0)
  return <ul aria-label="Steps outline" className="max-h-[50vh] overflow-y-auto px-1.5 pb-2">{rows}</ul>
}
