import { useState, type ReactNode } from "react"
import { useParams } from "react-router-dom"
import { useWorkflowRun } from "../hooks/useWorkflow"
import { RunTraceContext, useRunTrace } from "../hooks/useRunTrace"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { secretValues, useRunGraphExtras } from "../hooks/useRunGraph"
import { cancelWorkflow, type GraphNode, type WorkflowRunView } from "../lib/workflow"
import { runState } from "../lib/workflowView"
import { runStateWords } from "../lib/workflowGraph"
import { isTopStep, runStepTree } from "../lib/workflowRunTree"
import { templatePath } from "../lib/workflowRunGraph"
import { toneGlyph, toneText } from "../lib/workflowTones"
import { DetailPage } from "../components/shell/PageFrame"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { DockCard } from "../components/workflow-canvas/DockCard"
import { cardTitle, redact } from "../components/workflow-canvas/canvasStyles"
import { ValueList } from "../components/workflow-canvas/ValueList"
import { useCardFolds, useLargeScreen } from "../components/workflow-canvas/useCardFolds"
import { WorkflowCanvas } from "../components/workflow-canvas/WorkflowCanvas"
import { WorkflowItemHeader } from "../components/workflow-canvas/WorkflowItemHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { RunHeader } from "../components/workflow-run/RunHeader"
import { RunScoresCard } from "../components/workflow-run/RunScores"
import { CapturedEffects, ShadowNotice } from "../components/workflow-run/RunShadow"
import { NowFold } from "../components/workflow-run/nowState"
import { Now } from "../components/workflow-run/RunNow"
import { AuthorLeftRunning } from "../components/workflow-run/RunReviewLoop"
import { NeedsYouList } from "../components/workflow-run/RunNeedsYou"
import { RunStepPanel, RunTriggerPanel, StepOutline } from "../components/workflow-run/RunNodePanels"
import { StepRows } from "../components/workflow-run/RunStepRows"
import { allRuns, asStepLike, objectEntries, runAgentSubject, runWhere } from "../components/workflow-run/runParts"
import { GoToAgentButton } from "../components/GoToAgentButton"

const live = new Set(["running", "waiting", "suspended"])

// Notices are what the page says about the run beside what it shows: a
// refresh that failed, a definition that changed, why an ended run ended.
// A trial's banner, or a primary's shadows (LEG-923), lead them.
type Notices = { refreshFailed: ReactNode; changed: ReactNode; ended: ReactNode; shadow: ReactNode }

function runNotices(view: WorkflowRunView, secrets: string[], fetch: { error: string | null; refreshing: boolean; refresh: () => Promise<void> }): Notices {
  const run = view.run
  const endedQuietly = run.status === "cancelled" || run.status === "stopped"
  return {
    refreshFailed: fetch.error && <div role="alert" className="rounded-lg border border-lw-line bg-lw-surface p-3 text-sm shadow-[var(--shadow-lw-panel)]">
      <p className="text-lw-needs">Showing saved run. Refresh failed: {fetch.error}</p>
      <Button variant="outline" size="sm" className="mt-2" disabled={fetch.refreshing} onClick={() => { void fetch.refresh() }}>Retry</Button>
    </div>,
    changed: (view.definition_changed || view.definition_missing) && <p role="note" className="rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-body-dense text-lw-text-2">
      <span>{view.definition_missing ? "This workflow's file is gone." : "This workflow has changed since this run."}</span> <span>The graph is the run's own copy.</span>
    </p>,
    ended: endedQuietly && run.error && <p className="text-body-dense text-lw-text-2">{redact(run.error, secrets)}</p>,
    shadow: <ShadowNotice view={view} />,
  }
}

// RunPage is what both layouts of a loaded run share.
type RunPage = {
  view: WorkflowRunView
  runId: string
  refresh: () => Promise<void>
  now: number
  secrets: string[]
  where: string
  goTo: ReactNode
  cancel: ReactNode
  notices: Notices
  nowPanel: ReactNode
  inputs: [string, unknown][]
  graphKey: string
}

// RunList is the run as a page of its steps: the layout at phone width,
// and wherever there is no graph.
function RunList({ page, onGraph, needsYou }: { page: RunPage; onGraph?: () => void; needsYou: ReactNode }) {
  const { view, now, secrets, notices } = page
  const run = view.run
  return <DetailPage header={<RunHeader view={view} now={now} where={page.where} actions={<>{page.goTo}{page.cancel}</>} />}
    notices={<>{notices.shadow}{notices.ended}{notices.refreshFailed}{notices.changed}</>}>
        {page.nowPanel}
        <AuthorLeftRunning key={`author:${page.graphKey}`} view={view} />
        {needsYou}
        <RunScoresCard runId={page.runId} now={now} />
        <CapturedEffects view={view} secrets={secrets} />
        {onGraph && <div className="mt-7 flex justify-end">
          <Button variant="outline" size="sm" aria-pressed={false} onClick={onGraph}>Graph</Button>
        </div>}
        <h2 className="mb-2 mt-7 text-base font-semibold">Steps</h2>
        <ul aria-label="Steps" className="overflow-hidden rounded-xl border border-lw-line bg-lw-surface">
          <StepRows nodes={runStepTree(view.steps ?? [])} keyPrefix={page.graphKey} run={run} attempts={view.attempts ?? []} artifacts={view.artifacts ?? []} now={now} secrets={secrets} />
        </ul>
        {page.inputs.length > 0 && <>
          <h2 className="mb-2 mt-7 text-base font-semibold">Inputs</h2>
          <ValueList secrets={secrets} values={page.inputs} />
        </>}
  </DetailPage>
}

type Selection = { selected: string | null; setSelected: (node: string | null) => void; centerOn: { id: string; n: number } | null; focusNode: (node: string | null) => void }

// nodePanel is the panel of the node selected on the graph, if any.
function nodePanel(page: RunPage, node: GraphNode | undefined, extras: ReturnType<typeof useRunGraphExtras>["extras"], onClose?: () => void): ReactNode {
  const extra = node ? extras?.[node.id] : undefined
  if (node?.kind === "step") return <RunStepPanel view={page.view} node={node} runId={page.runId} secrets={page.secrets} now={page.now} state={extra?.state && runStateWords[extra.state]} onClose={onClose} />
  if (node?.kind === "trigger") return <RunTriggerPanel node={node} started={extra?.trigger === "started"} onClose={onClose} />
  return null
}

// RunCanvas is the run as its graph, with its details as cards over it
// (LEG-651).
function RunCanvas({ page, graph, selection, narrow, onList }: { page: RunPage; graph: ReturnType<typeof useRunGraphExtras>; selection: Selection; narrow: boolean; onList: () => void }) {
  const { view, secrets, notices } = page
  const run = view.run
  const steps = view.steps ?? []
  const state = runState(run)
  const large = useLargeScreen()
  // Inputs is open by default on a large screen only (LEG-651); Steps
  // starts folded, as the graph already shows them.
  const folds = useCardFolds("legato:run-page:folds", { inputs: !large, steps: true })
  const { selected, setSelected, centerOn, focusNode } = selection
  const nodes = graph.graph!.nodes
  const current = run.current_step_id ? `step:${templatePath(run.current_step_id)}` : null
  const focusId = current && nodes.some(node => node.id === current) ? current : null
  const selectedNode = nodes.find(node => node.id === selected)
  const closePanel = () => setSelected(null)
  const cards = <>
    <NowFold.Provider value={{ folded: folds.folded("now"), toggle: () => folds.toggle("now") }}>{page.nowPanel}</NowFold.Provider>
    <AuthorLeftRunning key={`author:${page.graphKey}`} view={view} />
    <NeedsYouList rows={graph.needsYou} steps={steps} runId={page.runId} refresh={page.refresh} onFocus={focusNode} card={{ folded: folds.folded("needs"), onFold: () => folds.toggle("needs") }} />
    <RunScoresCard runId={page.runId} now={page.now} card={{ folded: folds.folded("scores"), onFold: () => folds.toggle("scores") }} />
    <CapturedEffects view={view} secrets={secrets} card={{ folded: folds.folded("captured"), onFold: () => folds.toggle("captured") }} />
    {page.inputs.length > 0 && <DockCard label="Inputs" folded={folds.folded("inputs")} onFold={() => folds.toggle("inputs")} heading={<h2 className={cardTitle}>Inputs<span className="font-normal tabular-nums text-lw-text-2">{page.inputs.length}</span></h2>}>
      <ValueList secrets={secrets} values={page.inputs} clamp className="px-4 pb-3" />
    </DockCard>}
    {!narrow && <DockCard label="Steps" folded={folds.folded("steps")} onFold={() => folds.toggle("steps")} heading={<h2 className={cardTitle}>Steps<span className="font-normal tabular-nums text-lw-text-2">{steps.length}</span></h2>}>
      <StepOutline steps={steps} run={run} now={page.now} selected={selected} onPick={focusNode} />
    </DockCard>}
  </>
  const trial = Boolean(view.shadow_of || view.run.trial_mode || (view.shadows ?? []).length > 0)
  const anyNotice = notices.refreshFailed || notices.changed || notices.ended || trial
  const shownNotices = anyNotice && <>{trial && notices.shadow}{notices.refreshFailed}{notices.changed}{notices.ended && <div className="rounded-lg border border-lw-line bg-lw-surface px-3 py-2">{notices.ended}</div>}</>
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <RunHeader view={view} now={page.now} where={page.where} actions={<>
      {page.goTo}
      {narrow && <div role="group" aria-label="View" className="flex rounded-lg border border-lw-line bg-lw-ground p-0.5">
        <button type="button" aria-pressed={false} onClick={onList} className="h-8 rounded-md px-3 text-xs text-lw-text-2">List</button>
        <button type="button" aria-pressed={true} className="h-8 rounded-md bg-lw-selected px-3 text-xs font-medium text-lw-text">Graph</button>
      </div>}
      {page.cancel}
    </>} />
    <WorkflowCanvas label="Run graph" narrow={narrow} focusId={focusId} cards={cards} notices={shownNotices}
      graph={{ graph: graph.graph!, extras: graph.extras, run: true, selectedId: selected, onSelect: setSelected, centerOn, direction: narrow ? "TB" : "LR" }}
      panel={nodePanel(page, selectedNode, graph.extras, narrow ? undefined : closePanel)} panelTitle={selectedNode?.step?.title ?? selectedNode?.trigger?.summary ?? ""} selected={selected !== null} onClosePanel={closePanel}
      hiddenPill={<><span aria-hidden="true" className={toneText[state.tone]}>{toneGlyph[state.tone]}</span>{state.label}</>} />
  </main>
}

function useSelection(): Selection {
  const [selected, setSelected] = useState<string | null>(null)
  const [centerOn, setCenterOn] = useState<{ id: string; n: number } | null>(null)
  const focusNode = (node: string | null) => {
    if (!node) return
    setSelected(node)
    setCenterOn(current => ({ id: node, n: (current?.n ?? 0) + 1 }))
  }
  return { selected, setSelected, centerOn, focusNode }
}

export function WorkflowRunPage() {
  const { runId = "" } = useParams()
  const { data, loading, refreshing, error, refresh } = useWorkflowRun(runId)
  const { baseUrl } = useServer()
  const now = useNow(15_000)
  // On a wide screen the run's graph is the page, with the run's details as
  // cards over it (LEG-651). At phone width the step list stays, with a
  // Graph toggle to the graph, which then runs top to bottom with the run's
  // cards in a sheet and a node's details in another.
  const narrow = useMediaQuery("(max-width: 767px)")
  const [graphOn, setGraphOn] = useState(false)
  const selection = useSelection()
  const graph = useRunGraphExtras(data, now)
  const trace = useRunTrace(runId, data)
  if (loading || !data) return <DetailPage header={<WorkflowItemHeader back={allRuns} />}>
    {loading ? <LoadingState label="Loading the workflow run…" /> : <InlineNotice variant="error">
      <p className="m-0">Could not load the run: {error || "no run has this ID"}</p>
      <Button variant="outline" size="sm" className="mt-2" disabled={refreshing} onClick={() => { void refresh() }}>Retry</Button>
    </InlineNotice>}
  </DetailPage>
  const run = data.run
  const secrets = secretValues(data)
  const graphKey = `${baseUrl}:${runId}`
  // A failed run keeps what it holds for Retry; Cancel gives it up.
  const cancellable = live.has(run.status) || run.status === "failed"
  const page: RunPage = {
    view: data, runId, refresh, now, secrets, graphKey,
    // The bar and the position count the run's own steps; a loop's passes
    // are under it in the list.
    where: runWhere(run, (data.steps ?? []).filter(isTopStep).map(asStepLike)),
    goTo: <GoToAgentButton {...runAgentSubject(data)} />,
    cancel: cancellable && <Button variant="outline" size="sm" className="shrink-0" onClick={async () => { await cancelWorkflow(baseUrl, runId); await refresh() }}>Cancel run</Button>,
    notices: runNotices(data, secrets, { error, refreshing, refresh }),
    nowPanel: <Now key={graphKey} view={data} runId={runId} refresh={refresh} now={now} secrets={secrets} />,
    inputs: objectEntries(run.inputs_json).filter(([, value]) => value !== "" && value !== null),
  }
  // Each step's trace (LEG-910) is read once for the page and shown in its
  // row in the list and its panel beside the graph.
  if (graph.graph && (!narrow || graphOn)) return <RunTraceContext.Provider value={trace}><RunCanvas page={page} graph={graph} selection={selection} narrow={narrow} onList={() => setGraphOn(false)} /></RunTraceContext.Provider>
  const needsYou = graph.graph && <NeedsYouList rows={graph.needsYou} steps={data.steps ?? []} runId={runId} refresh={refresh} onFocus={selection.focusNode} />
  return <RunTraceContext.Provider value={trace}><RunList page={page} needsYou={needsYou} onGraph={graph.graph ? () => setGraphOn(true) : undefined} /></RunTraceContext.Provider>
}
