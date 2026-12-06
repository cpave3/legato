// Now: what a run is doing, and what the operator can do about it.
import { useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { agentLink, graphLink } from "../../hooks/useRunGraph"
import { reasonText } from "../../lib/nativeAgentView"
import { pullBlockers } from "../../lib/pullStatus"
import { reviewLoopSteps } from "../../lib/reviewLoopActions"
import { promptWorkflowStep, resumeWorkflowAgent, resumeWorkflowStep, retryWorkflowStep, triggerWorkflowStep, type GateDetails, type MergeWaitDetails, type WorkflowAttempt, type WorkflowCallDetails, type WorkflowRunView, type WorkflowStepRun } from "../../lib/workflow"
import { isTopStep, stepPathOf } from "../../lib/workflowRunTree"
import { attentionCopy, elapsed, producedValues, runState, stepIntent, type Tone } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
import { GateSubjectLine } from "../GateSubjectLine"
import { MacroPickerButton } from "../macros/MacroPicker"
import { ManualWorkflowStepAction } from "../ManualWorkflowStepAction"
import { PullState } from "../PullState"
import { ValueList } from "../workflow-canvas/ValueList"
import { WorkflowStepResumeAction } from "../WorkflowStepResumeAction"
import { WorkflowStepRetryAction } from "../WorkflowStepRetryAction"
import { ErrorBlock, NowPanel } from "./NowPanel"
import { asked, askedTone, useStepAction } from "./nowState"
import { Artifact } from "./RunArtifact"
import { ReviewLoopNow } from "./RunReviewLoop"
import { attemptAgent, currentRunStep, objectEntries, runLink, sameStep, stepAt, stepTrigger } from "./runParts"

type NowProps = { view: WorkflowRunView; runId: string; refresh: () => Promise<void>; now: number; secrets: string[] }

// OutputWarnings are a succeeded run's outputs that did not resolve (its
// own declared outputs, LEG-489) and its agent steps that finished with no
// output (LEG-532).
function OutputWarnings({ unresolved, warned }: { unresolved: string[]; warned: WorkflowStepRun[] }) {
  return <>
    {unresolved.length > 0 && <ul aria-label="Outputs not resolved" className="mt-2 space-y-1 text-lw-needs">
      {unresolved.map(warning => <li key={warning}>{warning}</li>)}
    </ul>}
    {warned.length > 0 && <ul aria-label="Steps with no output" className="mt-2 space-y-1 text-lw-needs">
      {warned.map(step => <li key={stepPathOf(step)}><span className="font-medium">{step.title}:</span> {step.output_warning}</li>)}
    </ul>}
  </>
}

// ProducedNow is what a succeeded run produced: its outputs and artifacts.
function ProducedNow({ view, secrets }: { view: WorkflowRunView; secrets: string[] }) {
  const steps = view.steps ?? []
  const artifacts = view.artifacts ?? []
  const values = producedValues(steps.filter(isTopStep))
  const runOutputs = objectEntries(view.run.outputs_json ?? "")
  const unresolved = view.output_warnings ?? []
  const warned = steps.filter(step => step.output_warning)
  const warnings = (warned.length > 0 || unresolved.length > 0) && <OutputWarnings unresolved={unresolved} warned={warned} />
  if (artifacts.length === 0 && values.length === 0 && runOutputs.length === 0) return warnings ? <NowPanel tone="needs" heading="No output">{warnings}</NowPanel> : null
  return <NowPanel tone="done" heading="Produced">
    {warnings}
    <div className="mt-2 grid gap-2 text-lw-text">
      {runOutputs.length > 0 && <section aria-label="Run outputs"><ValueList values={runOutputs} secrets={secrets} className="mt-1" /></section>}
      {artifacts.map(artifact => <Artifact key={artifact.id} artifact={artifact} step={steps.find(step => sameStep(artifact, step))?.title} />)}
      {runOutputs.length === 0 && values.length > 0 && <ValueList values={values.map(value => [value.key, value.value])} secrets={secrets} className="mt-1" />}
    </div>
  </NowPanel>
}

// RecoverActions are a stopped step's Resume, which goes on with a step
// whose agent Legato stopped with, on the same attempt, and Retry, which
// starts it afresh.
function RecoverActions({ view, step, runId, refresh }: { view: WorkflowRunView; step: WorkflowStepRun; runId: string; refresh: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const path = stepPathOf(step)
  const resumable = (view.attempts ?? []).some(attempt => sameStep(attempt, step) && attempt.resumable)
  return <>
    {resumable && <WorkflowStepResumeAction onResume={async () => { await resumeWorkflowStep(baseUrl, runId, path); await refresh() }} />}
    <WorkflowStepRetryAction step={step} onRetry={async force => { await retryWorkflowStep(baseUrl, runId, path, force); await refresh() }} />
  </>
}

function SuspendedNow({ view, runId, refresh }: NowProps) {
  const step = stepAt(view, "suspended")
  return <NowPanel tone="idle" heading={step ? `${step.title} is suspended` : "The run is suspended"}
    actions={step && <RecoverActions view={view} step={step} runId={runId} refresh={refresh} />}>
    <p>Legato stopped while its agent was working. Resume goes on with the agent's conversation, in the same folder; Retry starts the step afresh.</p>
  </NowPanel>
}

function FailedNow({ view, runId, refresh, secrets }: NowProps) {
  const step = stepAt(view, "failed")
  const error = step?.error || view.run.error
  return <NowPanel tone="error" heading={step ? `${step.title} failed` : "The run failed"}
    actions={step && <RecoverActions view={view} step={step} runId={runId} refresh={refresh} />}>
    {error && <ErrorBlock error={error} secrets={secrets} />}
  </NowPanel>
}

// AgentNow is a step whose agent is at work, or a held one: its signal is in,
// and it goes on once its agent's managed hooks let its turn end (LEG-727).
function AgentNow({ attempt, title, tone, actions, now }: { attempt: WorkflowAttempt; title: string; tone: Tone; actions: ReactNode; now: number }) {
  if (attempt.held) {
    return <NowPanel tone={tone} heading={`${title} is done · ${attempt.held.checking || "the agent works on"}`} actions={actions}>
      <p>The step goes on once the agent's managed hooks let its turn end. A hook that sends the agent back keeps it waiting.</p>
    </NowPanel>
  }
  return <NowPanel tone={tone} heading={title} actions={actions}>
    <p>{attempt.agent_kind || "The agent"} is working · {elapsed(attempt.started_at, now)}{attempt.working_dir && <> · in <span className="break-all font-lw-mono text-xs">{attempt.working_dir}</span></>}</p>
  </NowPanel>
}

// AttemptNow is a step whose agent attempt is under way: Open agent, and,
// when the agent stopped short, why, with Prompt to continue.
function AttemptNow({ view, step, attempt, runId, refresh, now }: { view: WorkflowRunView; step: WorkflowStepRun; attempt: WorkflowAttempt; runId: string; refresh: () => Promise<void>; now: number }) {
  const { baseUrl } = useServer()
  const agent = attemptAgent(attempt)
  const open = attempt.agent_session_id ? <>
    <Button asChild variant="primary"><Link to={agentLink(agent, runId)}>Open agent</Link></Button>
    <Button asChild variant="outline"><Link to={graphLink(agent, runId)}>Show on agents graph</Link></Button>
  </> : null
  if (!attempt.attention_reason) return <AgentNow attempt={attempt} title={step.title} tone={runState(view.run).tone} actions={open} now={now} />
  const copy = attentionCopy(attempt.attention_reason, step.title)
  return <NowPanel tone={askedTone(view, step, "idle")} heading={copy.heading}
    actions={<>{open}<Button variant="outline" onClick={async () => { await promptWorkflowStep(baseUrl, runId, stepPathOf(step)); await refresh() }}>Prompt to continue</Button></>}>
    <p>{copy.sentence}</p>
  </NowPanel>
}

// PausedNow is a step that failed under on_failure: pause: its error, the
// link it carries (such as the run of the loop that holds the PR), and
// Retry, Skip or Stop.
function PausedNow({ view, step, runId, refresh, secrets }: { view: WorkflowRunView; step: WorkflowStepRun; runId: string; refresh: () => Promise<void>; secrets: string[] }) {
  const { act, busy, error } = useStepAction(runId, stepPathOf(step), refresh)
  const link = step.error_link
  const linkClass = "text-lw-accent underline"
  return <NowPanel tone={askedTone(view, step, "error")} heading={`${step.title} failed`}
    actions={<>
      <Button variant="primary" disabled={busy} onClick={() => { void act("retry") }}>Retry</Button>
      <Button variant="outline" disabled={busy} onClick={() => { void act("skip") }}>Skip</Button>
      <Button variant="ghost" disabled={busy} onClick={() => { void act("stop") }}>Stop</Button>
    </>}>
    {step.error && <ErrorBlock error={step.error} secrets={secrets} />}
    {link && <p className="mt-1">See {link.startsWith("/") ? <Link className={linkClass} to={link}>{link}</Link> : <a className={linkClass} href={link} target="_blank" rel="noreferrer">{link}</a>}{step.error_code && <> · <span className="font-lw-mono text-xs">{step.error_code}</span></>}</p>}
    <p className="mt-1">Retry runs the step again, Skip goes on without its outputs, and Stop ends the run.</p>
    {error && <p role="alert" className="mt-1 text-lw-error">{error}</p>}
  </NowPanel>
}

function gateVariant(option: string, index: number): "primary" | "ghost" | "outline" {
  if (index === 0) return "primary"
  return option.toLowerCase() === "stop" ? "ghost" : "outline"
}

// GateNow is a gate step asking the operator to choose.
function GateNow({ view, step, runId, refresh }: { view: WorkflowRunView; step: WorkflowStepRun; runId: string; refresh: () => Promise<void> }) {
  const { act, busy, error } = useStepAction(runId, stepPathOf(step), refresh)
  const gate = view.details?.[stepPathOf(step)] as GateDetails | undefined
  const options = gate?.options ?? ["Continue", "Stop"]
  return <NowPanel tone={askedTone(view, step, "idle")} heading={gate?.title || step.title}
    actions={options.map((option, i) => <Button key={option} variant={gateVariant(option, i)} disabled={busy} onClick={() => { void act(`choose:${option}`) }}>{option}</Button>)}>
    {gate?.body && <p className="whitespace-pre-wrap">{gate.body}</p>}
    {gate?.subject ? <GateSubjectLine className="mt-1" subject={gate.subject} /> : gate?.plan && <p className="mt-1"><Link className="text-lw-accent underline" to={`/plans/${encodeURIComponent(gate.plan)}`}>Open the plan</Link></p>}
    {error && <p role="alert" className="mt-1 text-lw-error">{error}</p>}
  </NowPanel>
}

const cardAgentWords: Record<string, string> = {
  running: "The card's agent is running: a macro goes to it as its next message.",
  waiting: "The card's agent waits on you.",
}
const cardAgentStopped = "The card's agent is stopped. Resume it with a macro, such as Rebase and repush, to fix the PR. The run goes on waiting for the merge."

// MergeWaitNow is a run waiting for its card's pull request to merge: the
// pull request, whether it conflicts or CI fails, the card's agent, and
// Resume agent (LEG-614).
function MergeWaitNow({ view, step, actions }: { view: WorkflowRunView; step: WorkflowStepRun; actions: ReactNode }) {
  const wait = view.details?.[stepPathOf(step)] as MergeWaitDetails | undefined
  if (!wait) return <NowPanel tone="live" heading={step.title} actions={actions} />
  const troubles = wait.status ? pullBlockers(wait.status) : []
  const url = wait.url || `https://github.com/${wait.repo}/pull/${wait.pr_number}`
  return <NowPanel tone={askedTone(view, step, "live")} heading={`Waiting for PR #${wait.pr_number} to merge`}
    actions={<><Button asChild variant="outline"><a href={url} target="_blank" rel="noopener noreferrer">Open PR</a></Button>{actions}</>}>
    <p>{wait.repo}{wait.head_branch && <> · <span className="font-lw-mono text-xs">{wait.head_branch}</span></>}</p>
    {wait.status && <p className={cn("mt-1", troubles.length > 0 && "font-medium")}><PullState status={wait.status} /></p>}
    <p className="mt-1">{cardAgentWords[wait.agent ?? ""] ?? cardAgentStopped}</p>
  </NowPanel>
}

// ResumeAgentControls are Open agent while the run's card has an agent, and
// Resume agent… (Send a macro… while it runs), which starts or messages it
// with the macro picked.
function ResumeAgentControls({ view, runId, refresh }: { view: WorkflowRunView; runId: string; refresh: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const [error, setError] = useState("")
  const [notice, setNotice] = useState("")
  const [busy, setBusy] = useState(false)
  const card = view.resume_task_id
  if (!card) return null
  async function pick(name: string) {
    setError("")
    setNotice("")
    setBusy(true)
    try {
      const result = await resumeWorkflowAgent(baseUrl, runId, name)
      setNotice(result.queued ? `${name} will be the agent's next message.` : `Started the agent with ${name}.`)
      await refresh()
    } catch (reason) {
      setError(reasonText(reason))
    } finally {
      setBusy(false)
    }
  }
  return <>
    {view.resume_agent_state && <Button asChild variant="primary"><Link to={agentLink(card, runId)}>Open agent</Link></Button>}
    {view.can_resume_agent && <MacroPickerButton label={view.resume_agent_state === "running" ? "Send a macro" : "Resume agent"} disabled={busy} targets={["task", "pr"]} onPick={macro => { void pick(macro.name) }}
      className="inline-flex min-h-9 items-center rounded-md border border-lw-line-strong/40 bg-lw-raised px-3 text-body-dense font-medium text-lw-text hover:bg-lw-selected disabled:opacity-50" />}
    {notice && <span role="status" className="text-xs text-lw-text-2">{notice}</span>}
    {error && <span role="alert" className="text-xs text-lw-error">{error}</span>}
  </>
}

// ManualNow is a step that starts by hand: one that starts when the run's
// agent ends offers End now, any other Start.
function ManualNow({ view, step, runId, refresh, resume }: { view: WorkflowRunView; step: WorkflowStepRun; runId: string; refresh: () => Promise<void>; resume: ReactNode }) {
  const { baseUrl } = useServer()
  const trigger = async (force: boolean) => { await triggerWorkflowStep(baseUrl, runId, stepPathOf(step), force); await refresh() }
  const task = view.run.task_id
  if (stepTrigger(step) === "agent_ended" && !asked(view, step)) {
    return <NowPanel tone="live" heading={`${step.title} starts when the agent ends`}
      actions={<>
        {task && <Button asChild variant="primary"><Link to={agentLink(task, runId)}>Open agent</Link></Button>}
        {task && <Button asChild variant="outline"><Link to={graphLink(task, runId)}>Show on agents graph</Link></Button>}
        <ManualWorkflowStepAction step={step} label="End now" onTrigger={trigger} />
      </>} />
  }
  return <NowPanel tone={askedTone(view, step, "idle")} heading={`${step.title} waits for you`}
    actions={<><ManualWorkflowStepAction step={step} onTrigger={trigger} />{resume}</>}>
    {stepIntent(step) && <p>{stepIntent(step)}</p>}
  </NowPanel>
}

function ChildRunNow({ view, step }: { view: WorkflowRunView; step: WorkflowStepRun }) {
  const child = view.details?.[stepPathOf(step)] as WorkflowCallDetails | undefined
  return <NowPanel tone={runState(view.run).tone} heading={`${step.title} waits on its child run`}
    actions={<Button asChild variant="primary"><Link to={runLink(step.child_run_id!)}>Open child run</Link></Button>}>
    {child && <p>{child.title || child.workflow} · {child.status.replaceAll("_", " ")}</p>}
  </NowPanel>
}

// CurrentNow is the step the run is on, by what it waits for.
function CurrentNow({ view, step, runId, refresh, now }: Omit<NowProps, "secrets"> & { step: WorkflowStepRun }) {
  const waiting = step.status === "waiting"
  if (waiting && step.executor_type === "gate") return <GateNow view={view} step={step} runId={runId} refresh={refresh} />
  if (waiting && step.executor_type === "workflow.run" && step.child_run_id) return <ChildRunNow view={view} step={step} />
  const attempt = [...(view.attempts ?? [])].reverse().find(item => sameStep(item, step) && item.status === "waiting_agent")
  if (attempt) return <AttemptNow view={view} step={step} attempt={attempt} runId={runId} refresh={refresh} now={now} />
  if (waiting && reviewLoopSteps.has(step.executor_type)) return <ReviewLoopNow view={view} step={step} runId={runId} refresh={refresh} now={now} />
  const resume = <ResumeAgentControls view={view} runId={runId} refresh={refresh} />
  if (waiting && step.executor_type === "github.pr.wait") return <MergeWaitNow view={view} step={step} actions={resume} />
  if (step.status === "waiting_manual") return <ManualNow view={view} step={step} runId={runId} refresh={refresh} resume={resume} />
  return <NowPanel tone={runState(view.run).tone} heading={`Running ${step.title}`} actions={view.can_resume_agent ? resume : undefined} />
}

// Now is the run's Now panel, by the run's status.
export function Now(props: NowProps) {
  const { view } = props
  switch (view.run.status) {
    case "succeeded": return <ProducedNow view={view} secrets={props.secrets} />
    case "suspended": return <SuspendedNow {...props} />
    case "failed": return <FailedNow {...props} />
    case "cancelled": case "stopped": return null
  }
  const paused = stepAt(view, "paused")
  if (paused) return <PausedNow view={view} step={paused} runId={props.runId} refresh={props.refresh} secrets={props.secrets} />
  const current = currentRunStep(view)
  return current ? <CurrentNow view={view} step={current} runId={props.runId} refresh={props.refresh} now={props.now} /> : null
}
