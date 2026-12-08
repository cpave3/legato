// The run's steps as a list, each opening onto what went in and came out.
import { useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { ChevronDown, ChevronRight } from "lucide-react"
import type { WorkflowArtifact, WorkflowAttempt, WorkflowRunView, WorkflowStepRun } from "../../lib/workflow"
import { stepPathOf, type RunStepNode } from "../../lib/workflowRunTree"
import { toneText } from "../../lib/workflowTones"
import { stepMark } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { redact } from "../workflow-canvas/canvasStyles"
import { ValueList } from "../workflow-canvas/ValueList"
import { Artifact } from "./RunArtifact"
import { StepTraceSection } from "./RunTrace"
import { CapturedBadge, TrialRefusals } from "./RunShadow"
import { asStepLike, attemptLabel, objectEntries, runLink, stepDuration, stepOutputs } from "./runParts"

// ValueSection is a step's inputs or outputs under their heading.
export function ValueSection({ title, values, secrets, clamp }: { title: string; values: [string, unknown][]; secrets: string[]; clamp?: boolean }) {
  if (values.length === 0) return null
  return <div><h3 className="mb-1 text-xs text-lw-text-2">{title}</h3><ValueList values={values} secrets={secrets} clamp={clamp} /></div>
}

// ChildRunLine links a workflow.run step to the run it started.
export function ChildRunLine({ id, className }: { id?: string; className?: string }) {
  if (!id) return null
  return <p className={cn("text-lw-text-2", className)}>Child run <Link className="font-lw-mono text-xs text-lw-link" to={runLink(id)}>{id}</Link></p>
}

// AgentAttempts are the attempts of a step that ran an agent.
function AgentAttempts({ attempts, secrets }: { attempts: WorkflowAttempt[]; secrets: string[] }) {
  if (attempts.length === 0) return null
  const several = attempts.length > 1
  return <div><h3 className="mb-1 text-xs text-lw-text-2">{several ? "Attempts" : "Agent"}</h3>
    <ul className="space-y-1">{attempts.map(attempt => <li key={attempt.id} className="text-lw-text-2">
      {several && <span className="text-lw-text">Attempt {attempt.attempt_number} · </span>}
      {attemptLabel(attempt)} · {attempt.status.replaceAll("_", " ")}
      {attempt.working_dir && <span className="block break-all font-lw-mono text-xs text-lw-faint">{attempt.working_dir}</span>}
      {attempt.error && <span className="block text-lw-error">{redact(attempt.error, secrets)}</span>}
    </li>)}</ul></div>
}

type RowContext = { run: WorkflowRunView["run"]; now: number; secrets: string[] }

// StepDetails is what an open step row shows.
function StepDetails({ step, attempts, artifacts, context }: { step: WorkflowStepRun; attempts: WorkflowAttempt[]; artifacts: WorkflowArtifact[]; context: RowContext }) {
  const { run, secrets } = context
  const inputs = objectEntries(step.resolved_inputs_json)
  const outputs = stepOutputs(step, artifacts)
  const agentAttempts = attempts.filter(attempt => attempt.agent_kind || attempt.working_dir)
  const shownArtifacts = run.status === "succeeded" ? [] : artifacts
  const empty = inputs.length === 0 && outputs.length === 0 && artifacts.length === 0 && agentAttempts.length === 0 && !step.error
  return <div className="space-y-3 px-3.5 pb-3.5 pl-11 text-body-dense">
    <p className="font-lw-mono text-xs text-lw-faint sm:hidden">{step.executor_type || "loop"}</p>
    {step.error && step.status !== "failed" && <p className="text-lw-error">{redact(step.error, secrets)}</p>}
    {step.output_warning && <p className="text-lw-needs">{step.output_warning}</p>}
    <ChildRunLine id={step.child_run_id} />
    <ValueSection title="Inputs" values={inputs} secrets={secrets} />
    <ValueSection title="Outputs" values={outputs} secrets={secrets} />
    {shownArtifacts.length > 0 && <div className="grid gap-2">{shownArtifacts.map(artifact => <Artifact key={artifact.id} artifact={artifact} />)}</div>}
    <AgentAttempts attempts={agentAttempts} secrets={secrets} />
    <TrialRefusals lines={step.trial_refusals} />
    <StepTraceSection path={stepPathOf(step)} />
    {empty && <p className="text-lw-faint">No inputs or outputs</p>}
  </div>
}

function StepRow({ step, attempts, artifacts, context, children }: { step: WorkflowStepRun; attempts: WorkflowAttempt[]; artifacts: WorkflowArtifact[]; context: RowContext; children?: ReactNode }) {
  const [open, setOpen] = useState(step.status === "failed" || !!step.output_warning || (step.trial_refusals?.length ?? 0) > 0)
  const mark = stepMark(asStepLike(step), context.run)
  return <li className="border-t border-lw-line first:border-t-0">
    <button aria-expanded={open} onClick={() => setOpen(!open)} className="grid min-h-11 w-full grid-cols-[1.25rem_minmax(0,1fr)_auto_0.75rem] items-center gap-3 px-3.5 py-2.5 text-left hover:bg-lw-raised sm:grid-cols-[1.25rem_minmax(0,1fr)_auto_auto_0.75rem]">
      <span aria-hidden="true" className={cn("text-center text-body-dense", mark.tone ? toneText[mark.tone] : "text-lw-faint")}>{mark.glyph}</span>
      <span className={cn("flex min-w-0 items-center gap-2 font-medium", step.status === "pending" && "text-lw-text-2")}><span className="min-w-0 truncate">{step.title || step.step_id}</span>{step.captured && <CapturedBadge />}</span>
      <span className="hidden font-lw-mono text-xs text-lw-faint sm:inline">{step.executor_type || "loop"}</span>
      <span className="min-w-12 text-right font-lw-mono text-xs text-lw-faint">{stepDuration(step, context.now)}</span>
      <span aria-hidden="true" className="text-lw-faint">{open ? <ChevronDown size={12} /> : <ChevronRight size={12} />}</span>
    </button>
    {open && <StepDetails step={step} attempts={attempts} artifacts={artifacts} context={context} />}
    {children}
  </li>
}

// StepRows lists steps as the run has them: under a loop step, each pass
// with its steps (LEG-490).
export function StepRows({ nodes, keyPrefix, run, attempts, artifacts, now, secrets }: { nodes: RunStepNode<WorkflowStepRun>[]; keyPrefix: string; run: WorkflowRunView["run"]; attempts: WorkflowAttempt[]; artifacts: WorkflowArtifact[]; now: number; secrets: string[] }) {
  const context = { run, now, secrets }
  return <>{nodes.map(({ step, passes }) => {
    const path = stepPathOf(step)
    return <StepRow key={`${keyPrefix}:${path}`} step={step} context={context} attempts={attempts.filter(attempt => stepPathOf(attempt) === path)} artifacts={artifacts.filter(artifact => stepPathOf(artifact) === path)}>
      {passes.length > 0 && <div className="space-y-2 px-3.5 pb-3 pl-11">
        {passes.map(pass => <section key={pass.pass}>
          <h3 className="mb-1 text-xs text-lw-text-2">Pass {pass.pass + 1}</h3>
          <ul aria-label={`Pass ${pass.pass + 1}`} className="overflow-hidden rounded-lg border border-lw-line">
            <StepRows nodes={pass.steps} keyPrefix={keyPrefix} run={run} attempts={attempts} artifacts={artifacts} now={now} secrets={secrets} />
          </ul>
        </section>)}
      </div>}
    </StepRow>
  })}</>
}
