// The cards over a workflow's graph: its triggers, inputs, outputs,
// steps, recent runs, the evals that measure it and its file.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { StatePill } from "../workflow-status/WorkflowRunStatus"
import { TriggerSwitch } from "../WorkflowTriggerSwitch"
import { DockCard } from "../workflow-canvas/DockCard"
import { cardTitle } from "../workflow-canvas/canvasStyles"
import type { useCardFolds } from "../workflow-canvas/useCardFolds"
import type { GraphNode, WorkflowDefinition, WorkflowRun, WorkflowTriggerState } from "../../lib/workflow"
import { gateLabel, stepTypeLabel, triggerName } from "../../lib/workflowGraph"
import { ago, inputText, runState } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { triggerStateOf } from "./workflowPageParts"
import type { EvalSummary } from "../../lib/evals"
import { WorkflowEvals } from "../evals/WorkflowEvals"

const rowButton = (picked: boolean) => cn("flex min-h-8 w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left text-body-dense hover:bg-lw-raised", picked && "bg-lw-selected")

// TriggerList is the workflow's triggers, each with its switch here; a
// row shows its node.
function TriggerList({ definition, triggers, states, selected, onPick, onChanged }: { definition: WorkflowDefinition; triggers: GraphNode[]; states: WorkflowTriggerState[]; selected: string | null; onPick: (node: string) => void; onChanged: () => Promise<unknown> }) {
  return <ul aria-label="Triggers" className="space-y-1 px-1.5 pb-2">
    {triggers.map(node => {
      const trigger = node.trigger!
      const state = triggerStateOf(states, node)
      return <li key={node.id} className="flex flex-wrap items-center gap-x-2">
        <button type="button" onClick={() => onPick(node.id)} className={cn(rowButton(node.id === selected), "flex-1 basis-40")}>
          <span className="min-w-0 flex-1 truncate">{trigger.summary || triggerName(trigger.kind)}</span>
          {trigger.kind !== "manual" && !state && <span className="text-xs text-lw-faint">{trigger.enabled ? "on" : "paused"}</span>}
        </button>
        {state && <span className="pb-1 pl-2"><TriggerSwitch definition={definition} state={state} onChanged={onChanged} /></span>}
      </li>
    })}
  </ul>
}

// InputList is what a run of the workflow asks for. A secret's default is
// never shown.
function InputList({ definition }: { definition: WorkflowDefinition }) {
  return <dl aria-label="Inputs" className="space-y-2.5 px-4 pb-3 text-body-dense">
    {Object.entries(definition.inputs ?? {}).map(([name, input]) => <div key={name}>
      <dt className="flex flex-wrap items-baseline gap-x-2">
        <span className="font-lw-mono text-xs text-lw-text">{name}</span>
        <span className="text-xs text-lw-text-2">{input.type}</span>
        {input.required && <span className="text-xs text-lw-text-2">required</span>}
        {input.secret && <span className="text-xs text-lw-text-2">secret</span>}
      </dt>
      {input.default !== undefined && input.default !== "" && !input.secret && <dd className="break-words text-lw-text-2">Default <span className="font-lw-mono text-xs text-lw-text">{inputText(input.default)}</span></dd>}
      {input.description && <dd className="text-lw-text-2">{input.description}</dd>}
    </div>)}
  </dl>
}

// OutputList is what a run of the workflow gives back (schema version 2).
function OutputList({ definition }: { definition: WorkflowDefinition }) {
  return <dl aria-label="Outputs" className="space-y-2.5 px-4 pb-3 text-body-dense">
    {Object.entries(definition.outputs ?? {}).map(([name, output]) => <div key={name}>
      <dt className="flex flex-wrap items-baseline gap-x-2"><span className="font-lw-mono text-xs text-lw-text">{name}</span><span className="text-xs text-lw-faint">{output.type}</span></dt>
      {output.description && <dd className="text-lw-text-2">{output.description}</dd>}
      {output.value !== undefined && <dd className="break-all font-lw-mono text-xs text-lw-faint">{inputText(output.value)}</dd>}
    </div>)}
  </dl>
}

// StepList is the workflow's steps in order, a loop's under it; a row
// selects its node and centres it.
function StepList({ steps, selected, onPick }: { steps: GraphNode[]; selected: string | null; onPick: (node: string) => void }) {
  return <ul aria-label="Steps outline" className="max-h-[50vh] overflow-y-auto px-1.5 pb-2">
    {steps.map(node => {
      const step = node.step!
      const depth = (step.path ?? step.id).split("/").length - 1
      return <li key={node.id}>
        <button type="button" onClick={() => onPick(node.id)} style={{ paddingLeft: `${0.5 + depth}rem` }} className={rowButton(node.id === selected)}>
          <span className="min-w-0 flex-1 truncate">{step.title || step.id}</span>
          {step.gate && <span className="shrink-0 text-xs text-lw-needs">{gateLabel(step.gate)}</span>}
          <span className="shrink-0 font-lw-mono text-xs text-lw-faint">{stepTypeLabel(step.type)}</span>
        </button>
      </li>
    })}
  </ul>
}

function RecentRuns({ runs, loading, now }: { runs: WorkflowRun[]; loading: boolean; now: number }) {
  if (runs.length === 0) return <p className="px-4 pb-3 text-body-dense text-lw-text-2">{loading ? "Loading runs…" : "No runs yet"}</p>
  return <ul aria-label="Recent runs" className="px-1.5 pb-2">
    {runs.map(run => {
      const state = runState(run)
      return <li key={run.id}>
        <Link to={`/workflows/runs/${encodeURIComponent(run.id)}`} className="flex min-h-9 items-center gap-2 rounded-md px-2 py-1 hover:bg-lw-raised">
          <StatePill tone={state.tone} label={state.label} />
          <span className="min-w-0 flex-1 truncate text-body-dense">{run.workflow_title}</span>
          <span className="font-lw-mono text-xs text-lw-faint" title={run.created_at}>{ago(run.created_at, now)}</span>
        </Link>
      </li>
    })}
  </ul>
}

// About is the workflow's description and file: what it replaces, and why
// a file Legato does not write is read-only. A built-in's copy is how it
// changes, so it does not say why.
function About({ definition }: { definition: WorkflowDefinition }) {
  const shadows = definition.shadows ?? []
  const readOnly = !definition.editable && definition.read_only_reason && !definition.source.startsWith("builtin:")
  return <div className="space-y-2 px-4 pb-3 text-body-dense text-lw-text-2">
    {definition.description && <p className="whitespace-pre-wrap text-lw-text">{definition.description}</p>}
    <p className="break-all font-lw-mono text-xs text-lw-faint">{definition.source}</p>
    {shadows.length > 0 && <p>This file replaces {shadows.map(path => <code key={path} className="mx-0.5 break-all font-lw-mono text-xs">{path}</code>)}, a workflow of the same name.</p>}
    {readOnly && <p>Read-only here: {definition.read_only_reason}</p>}
  </div>
}

type Folds = ReturnType<typeof useCardFolds>

// Card is one card that folds, with how many things it lists.
function Card({ id, label, size, folds, children }: { id: string; label: string; size?: number; folds: Folds; children: ReactNode }) {
  return <DockCard label={label} folded={folds.folded(id)} onFold={() => folds.toggle(id)}
    heading={<h2 className={cardTitle}>{label}{size !== undefined && <span className="font-normal tabular-nums text-lw-text-2">{size}</span>}</h2>}>{children}</DockCard>
}

export function WorkflowCards({ definition, triggers, steps, states, selected, onPick, onChanged, runs, evals = [], folds }: {
  definition: WorkflowDefinition
  triggers: GraphNode[]
  steps: GraphNode[]
  states: WorkflowTriggerState[]
  selected: string | null
  onPick: (node: string) => void
  onChanged: () => Promise<unknown>
  runs: { data: WorkflowRun[]; loading: boolean; now: number }
  // The evals whose subject is this workflow (LEG-914).
  evals?: EvalSummary[]
  folds: Folds
}) {
  const inputs = Object.keys(definition.inputs ?? {}).length
  const outputs = Object.keys(definition.outputs ?? {}).length
  return <>
    {triggers.length > 0 && <Card id="triggers" label="Triggers" folds={folds}><TriggerList definition={definition} triggers={triggers} states={states} selected={selected} onPick={onPick} onChanged={onChanged} /></Card>}
    {inputs > 0 && <Card id="inputs" label="Inputs" size={inputs} folds={folds}><InputList definition={definition} /></Card>}
    {outputs > 0 && <Card id="outputs" label="Outputs" size={outputs} folds={folds}><OutputList definition={definition} /></Card>}
    {steps.length > 0 && <Card id="steps" label="Steps" size={steps.length} folds={folds}><StepList steps={steps} selected={selected} onPick={onPick} /></Card>}
    <Card id="runs" label="Recent runs" size={runs.data.length} folds={folds}><RecentRuns runs={runs.data} loading={runs.loading} now={runs.now} /></Card>
    {evals.length > 0 && <Card id="evals" label="Evals" size={evals.length} folds={folds}><WorkflowEvals evals={evals} /></Card>}
    <Card id="about" label="About" folds={folds}><About definition={definition} /></Card>
  </>
}
