// The details of the node selected on a workflow's graph: a trigger's or
// a step's. With onClose they float over the graph; without, they are a
// phone's sheet.
import { StepYaml } from "../StepYaml"
import { TriggerSwitch } from "../WorkflowTriggerSwitch"
import { PanelClose } from "../workflow-canvas/DockCard"
import { floatingPanel } from "../workflow-canvas/canvasStyles"
import type { GraphNode, WorkflowDefinition, WorkflowTriggerState } from "../../lib/workflow"
import { gateLabel, redactSecrets, secretValues, stepTypeLabel, triggerName, yamlText } from "../../lib/workflowGraph"
import { cn } from "../../lib/utils"
import { triggerStateOf } from "./workflowPageParts"

const panelHead = "text-[11px] font-medium uppercase tracking-wide text-lw-text-2"

function TriggerPanel({ definition, node, state, onChanged, onClose }: { definition: WorkflowDefinition; node: GraphNode; state?: WorkflowTriggerState; onChanged: () => Promise<unknown>; onClose?: () => void }) {
  const trigger = node.trigger!
  const summary = trigger.summary || triggerName(trigger.kind)
  return <aside aria-label={summary} className={cn("flex flex-col gap-3 rounded-xl border border-lw-line bg-lw-surface p-4 text-sm", onClose && floatingPanel)}>
    <div className="flex items-start gap-2">
      <div className="min-w-0 flex-1">
        <p className={panelHead}>Trigger · {triggerName(trigger.kind)}</p>
        <h2 className="mt-0.5 text-[15px] font-semibold">{summary}</h2>
      </div>
      <PanelClose onClose={onClose} />
    </div>
    {trigger.kind === "manual"
      ? <p className="text-lw-text-2">Run this workflow yourself with <span className="text-lw-text">Run</span>, from a card or through the API.</p>
      : <>
        <ul className="flex flex-col gap-1 text-[13px] text-lw-text-2">
          <li>{trigger.confirm ? "Asks you before each run" : "Starts without asking"}</li>
          {trigger.max_runs_per_day ? <li>Loop stop: {trigger.max_runs_per_day} runs per item per day</li> : null}
          <li>The file says {trigger.enabled ? "on" : "paused"}</li>
        </ul>
        {state && <TriggerSwitch definition={definition} state={state} onChanged={onChanged} />}
        {trigger.definition && <pre className="overflow-x-auto rounded-lg border border-lw-line bg-lw-ground p-3 font-lw-mono text-xs text-lw-text">{yamlText(trigger.definition)}</pre>}
      </>}
  </aside>
}

function StepPanel({ definition, node, onClose }: { definition: WorkflowDefinition; node: GraphNode; onClose?: () => void }) {
  const step = node.step!
  const yaml = yamlText(redactSecrets(step.definition, secretValues(definition.inputs)))
  return <aside aria-label={step.title} className={cn("flex min-w-0 flex-col gap-3 rounded-xl border border-lw-line bg-lw-surface p-4 text-sm", onClose && floatingPanel)}>
    <div className="flex items-start gap-2">
      <div className="min-w-0 flex-1">
        <p className={panelHead}>Step · {stepTypeLabel(step.type)}</p>
        <h2 className="mt-0.5 text-[15px] font-semibold">{step.title}</h2>
        {step.gate && <p className="mt-1 text-[13px] text-lw-needs">{gateLabel(step.gate)}</p>}
      </div>
      <PanelClose onClose={onClose} />
    </div>
    <StepYaml yaml={yaml} source={definition.source} />
  </aside>
}

// NodePanel is a trigger's or a step's details (hasDetails).
export function NodePanel({ definition, node, states, onChanged, onClose }: { definition: WorkflowDefinition; node: GraphNode; states: WorkflowTriggerState[]; onChanged: () => Promise<unknown>; onClose?: () => void }) {
  switch (node.kind) {
    case "step": return <StepPanel definition={definition} node={node} onClose={onClose} />
    case "trigger": return <TriggerPanel definition={definition} node={node} state={triggerStateOf(states, node)} onChanged={onChanged} onClose={onClose} />
    default: return null
  }
}
