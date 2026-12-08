import { useCallback, useMemo, useState } from "react"
import { useParams } from "react-router-dom"
import { useEvals, useWorkflows, useWorkflowRunsOf } from "../hooks/useWorkflow"
import { useNow } from "../hooks/useNow"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { knownTags } from "../lib/workflowList"
import type { WorkflowDefinition } from "../lib/workflow"
import type { EvalSummary } from "../lib/evals"
import { RunWorkflowDialog } from "../components/RunWorkflowDialog"
import { useCardFolds, useLargeScreen } from "../components/workflow-canvas/useCardFolds"
import { WorkflowCanvas } from "../components/workflow-canvas/WorkflowCanvas"
import { WorkflowCards } from "../components/workflow-page/WorkflowCards"
import { NodePanel } from "../components/workflow-page/WorkflowNodePanels"
import { WorkflowHeader } from "../components/workflow-page/WorkflowHeader"
import { WorkflowNotices, WorkflowUnavailable } from "../components/workflow-page/WorkflowPageFrame"
import { useCopyWorkflow } from "../components/workflow-page/useCopyWorkflow"
import { findWorkflow, graphParts, hasDetails, nodeTitle, triggerExtras, triggersSummary } from "../components/workflow-page/workflowPageParts"

const RECENT_RUNS = 10

// WorkflowPage is one workflow by name (LEG-655): its graph is the page,
// under a header with Edit, Copy and Run, and its triggers, inputs,
// outputs, steps, recent runs, evals and file are cards over it.
export function WorkflowPage() {
  const { name = "" } = useParams()
  const definitions = useWorkflows()
  // The runs load beside the definitions, not after them.
  const runs = useWorkflowRunsOf(name, RECENT_RUNS)
  const evals = useEvals()
  const found = findWorkflow(definitions, name)
  if ("unavailable" in found) return <WorkflowUnavailable name={name} state={found.unavailable} />
  return <LoadedWorkflow definition={found.definition} definitions={definitions} runs={runs} evals={(evals.data ?? []).filter(item => item.subject.workflow === name)} />
}

// LoadedWorkflow is the page once it has the workflow.
function LoadedWorkflow({ definition, definitions, runs, evals }: { definition: WorkflowDefinition; definitions: ReturnType<typeof useWorkflows>; runs: ReturnType<typeof useWorkflowRunsOf>; evals: EvalSummary[] }) {
  const name = definition.name
  const now = useNow(30_000)
  const [running, setRunning] = useState(false)
  const [selected, setSelected] = useState<string | null>(null)
  const [centerOn, setCenterOn] = useState<{ id: string; n: number } | null>(null)
  const copy = useCopyWorkflow(name, definitions.refresh)
  // At phone width the graph runs top to bottom, the cards are a sheet at
  // its foot and a node's details open in another.
  const narrow = useMediaQuery("(max-width: 767px)")
  const large = useLargeScreen()
  // Inputs is open by default on a large screen only, as on a run's page;
  // the rest that the graph or the header already say start folded.
  const folds = useCardFolds("legato:workflow-page:folds", { inputs: !large, outputs: true, steps: true, evals: true, about: true })
  const triggerStates = definitions.data?.trigger_states?.[name]
  const states = useMemo(() => triggerStates ?? [], [triggerStates])
  const extras = useMemo(() => triggerExtras(states), [states])
  const closePanel = useCallback(() => setSelected(null), [])

  const graph = definition.graph
  const { nodes, triggers, steps } = graphParts(definition)
  const state = triggersSummary(triggers, states)
  const focusNode = (node: string) => {
    setSelected(node)
    setCenterOn(current => ({ id: node, n: (current?.n ?? 0) + 1 }))
  }
  const selectedNode = nodes.find(node => node.id === selected)
  const warnings = definition.warnings ?? []
  const cards = <WorkflowCards definition={definition} triggers={triggers} steps={steps} states={states} selected={selected} onPick={focusNode}
    onChanged={definitions.refresh} runs={{ data: runs.data ?? [], loading: runs.loading, now }} evals={evals} folds={folds} />
  const notices = (copy.error || warnings.length > 0) && <WorkflowNotices copyError={copy.error} warnings={warnings} />
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <WorkflowHeader definition={definition} knownTags={knownTags(definitions.data?.definitions ?? [])} triggers={state}
      onChanged={definitions.refresh} copy={copy} onRun={() => setRunning(true)} />
    {graph
      ? <WorkflowCanvas label="Workflow graph" narrow={narrow} cards={cards} notices={notices}
        graph={{ graph, extras, selectedId: selected, onSelect: setSelected, centerOn, direction: narrow ? "TB" : "LR" }}
        panel={hasDetails(selectedNode) && <NodePanel definition={definition} node={selectedNode} states={states} onChanged={definitions.refresh} onClose={narrow ? undefined : closePanel} />}
        panelTitle={nodeTitle(selectedNode)} selected={selected !== null} onClosePanel={closePanel}
        hiddenPill={state} />
      : <section aria-label="Workflow graph" className="min-h-0 flex-1 overflow-y-auto bg-lw-ground p-4">
        <p className="text-sm text-lw-text-2">This Legato sent no graph for this workflow.</p>
        <div className="mt-4 flex max-w-md flex-col gap-2">{notices}{cards}</div>
      </section>}
    {running && <RunWorkflowDialog definition={definition} repositories={definitions.data?.repositories ?? []} onClose={() => setRunning(false)} />}
  </main>
}
