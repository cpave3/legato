import { useState, type ReactNode } from "react"
import { Link, useParams } from "react-router-dom"
import { UsageLine } from "../components/UsageLine"
import { useWorkflowRun } from "../hooks/useWorkflow"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { secretValues, useRunGraphExtras } from "../hooks/useRunGraph"
import { cancelWorkflow, type GraphNode, type WorkflowRunView } from "../lib/workflow"
import { runState, runSubject, sourceLabel, stepSegments } from "../lib/workflowView"
import { runStateWords } from "../lib/workflowGraph"
import { isTopStep, runStepTree } from "../lib/workflowRunTree"
import { templatePath } from "../lib/workflowRunGraph"
import { toneGlyph, toneText } from "../lib/workflowTones"
import { StatePill, StepBar } from "../components/workflow-status/WorkflowRunStatus"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { DockCard } from "../components/workflow-canvas/DockCard"
import { cardTitle, redact } from "../components/workflow-canvas/canvasStyles"
import { ValueList } from "../components/workflow-canvas/ValueList"
import { useCardFolds, useLargeScreen } from "../components/workflow-canvas/useCardFolds"
import { CanvasHeader, WorkflowCanvas } from "../components/workflow-canvas/WorkflowCanvas"
import { NowFold } from "../components/workflow-run/nowState"
import { Now } from "../components/workflow-run/RunNow"
import { AuthorLeftRunning } from "../components/workflow-run/RunReviewLoop"
import { NeedsYouList } from "../components/workflow-run/RunNeedsYou"
import { RunStepPanel, RunTriggerPanel, StepOutline } from "../components/workflow-run/RunNodePanels"
import { StepRows } from "../components/workflow-run/RunStepRows"
import { asStepLike, definitionTitle, objectEntries, runLink, runWhen, runWhere } from "../components/workflow-run/runParts"

const live = new Set(["running", "waiting", "suspended"])

// RunSubtitle says what the run is of: its workflow, the run that called
// it, its card or subject, and when.
function RunSubtitle({ view, now }: { view: WorkflowRunView; now: number }) {
  const run = view.run
  const workflow = definitionTitle(view)
  const subject = run.related_task_id ? "" : runSubject(run)
  const when = runWhen(run, now)
  return <>
    {workflow && workflow !== run.workflow_title && <>{workflow} · </>}
    {run.parent_run_id && <span>called by <Link to={runLink(run.parent_run_id)} className="text-lw-link">{run.parent_run_id}</Link>{run.parent_step_path && <> at <span className="font-lw-mono text-xs">{run.parent_step_path}</span></>} · </span>}
    {run.related_task_id && <>for <Link to={`/board?highlight_task=${encodeURIComponent(run.related_task_id)}`} className="text-lw-link">{run.related_task_id}</Link>{run.related_task_title && ` ${run.related_task_title}`} · </>}
    {subject && <>{subject}{when && " · "}</>}
    {when}
  </>
}

// Notices are what the page says about the run beside what it shows: a
// refresh that failed, a definition that changed, why an ended run ended.
type Notices = { refreshFailed: ReactNode; changed: ReactNode; ended: ReactNode }

function runNotices(view: WorkflowRunView, secrets: string[], fetch: { error: string | null; refreshing: boolean; refresh: () => Promise<void> }): Notices {
  const run = view.run
  const endedQuietly = run.status === "cancelled" || run.status === "stopped"
  return {
    refreshFailed: fetch.error && <div role="alert" className="rounded-lg border border-lw-line bg-lw-surface p-3 text-sm shadow-[var(--shadow-lw-panel)]">
      <p className="text-lw-needs">Showing saved run. Refresh failed: {fetch.error}</p>
      <Button variant="outline" size="sm" className="mt-2" disabled={fetch.refreshing} onClick={() => { void fetch.refresh() }}>Retry</Button>
    </div>,
    changed: (view.definition_changed || view.definition_missing) && <p role="note" className="rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-[13px] text-lw-text-2">
      {view.definition_missing ? "This workflow's file is gone" : "This workflow has changed since this run"}<span className="text-lw-faint"> · the graph is the run's own copy</span>
    </p>,
    ended: endedQuietly && run.error && <p className="text-[13px] text-lw-text-2">{redact(run.error, secrets)}</p>,
  }
}

// RunPage is what both layouts of a loaded run share.
type RunPage = {
  view: WorkflowRunView
  runId: string
  refresh: () => Promise<void>
  now: number
  secrets: string[]
  subtitle: ReactNode
  where: string
  cancel: ReactNode
  notices: Notices
  nowPanel: ReactNode
  inputs: [string, unknown][]
  graphKey: string
}

// RunBar is the bar of the run's own steps; a loop's passes are under it in
// the list.
function RunBar({ page, className }: { page: RunPage; className: string }) {
  const run = page.view.run
  const topSteps = (page.view.steps ?? []).filter(isTopStep)
  if (topSteps.length === 0) return null
  return <StepBar segments={stepSegments(run, topSteps.map(asStepLike))} label={page.where || runState(run).label} className={className} />
}

// RunList is the run as a page of its steps: the layout at phone width,
// and wherever there is no graph.
function RunList({ page, onGraph, needsYou }: { page: RunPage; onGraph?: () => void; needsYou: ReactNode }) {
  const { view, now, secrets, notices } = page
  const run = view.run
  const state = runState(run)
  return <main className="min-h-0 flex-1 overflow-y-auto px-4 py-4 font-lw text-lw-text sm:px-6 md:py-6">
    <div className="mx-auto max-w-3xl">
      <Link to="/workflows?tab=runs" className="text-sm text-lw-link">← Runs</Link>
      <div className="mt-2 flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h1 className="break-words text-xl font-semibold">{run.workflow_title}</h1>
          <p className="mt-1 text-[13px] text-lw-text-2">{page.subtitle}</p>
        </div>
        {page.cancel}
      </div>
      <div className="mt-4 flex flex-wrap items-center gap-3 text-[13px] text-lw-text-2">
        <StatePill tone={state.tone} label={state.label} />{page.where && <span>{page.where}</span>}<UsageLine filter="run" value={run.id} group="step" />
      </div>
      <RunBar page={page} className="mt-2" />
      {notices.ended && <div className="mt-3">{notices.ended}</div>}
      {notices.refreshFailed && <div className="mt-4">{notices.refreshFailed}</div>}
      {notices.changed && <div className="mt-4">{notices.changed}</div>}
      {page.nowPanel}
      <AuthorLeftRunning key={`author:${page.graphKey}`} view={view} />
      {needsYou}
      {onGraph && <div className="mt-7 flex justify-end">
        <Button variant="outline" size="sm" aria-pressed={false} onClick={onGraph}>Graph</Button>
      </div>}
      <h2 className="mb-2 mt-7 text-xs font-semibold uppercase tracking-wide text-lw-text-2">Steps</h2>
      <ul aria-label="Steps" className="overflow-hidden rounded-xl border border-lw-line bg-lw-surface">
        <StepRows nodes={runStepTree(view.steps ?? [])} keyPrefix={page.graphKey} run={run} attempts={view.attempts ?? []} artifacts={view.artifacts ?? []} now={now} secrets={secrets} />
      </ul>
      {page.inputs.length > 0 && <>
        <h2 className="mb-2 mt-7 text-xs font-semibold uppercase tracking-wide text-lw-text-2">Inputs</h2>
        <ValueList secrets={secrets} values={page.inputs} />
      </>}
      <p className="mt-7 break-all font-lw-mono text-xs text-lw-faint">{run.id} · <span title={run.definition_source}>{sourceLabel(run.definition_source ?? "")}</span></p>
    </div>
  </main>
}

type Selection = { selected: string | null; setSelected: (node: string | null) => void; centerOn: { id: string; n: number } | null; focusNode: (node: string | null) => void }

// nodePanel is the panel of the node selected on the graph, if any.
function nodePanel(page: RunPage, node: GraphNode | undefined, extras: ReturnType<typeof useRunGraphExtras>["extras"], onClose?: () => void): ReactNode {
  const extra = node ? extras?.[node.id] : undefined
  if (node?.kind === "step") return <RunStepPanel view={page.view} node={node} runId={page.runId} secrets={page.secrets} now={page.now} state={extra?.state && runStateWords[extra.state]} onClose={onClose} />
  if (node?.kind === "trigger") return <RunTriggerPanel node={node} started={extra?.trigger === "started"} onClose={onClose} />
  return null
}

// CanvasStatus is the run's state in the graph's header. It keeps its
// words: on a narrow window it wraps under the title rather than being cut.
function CanvasStatus({ page }: { page: RunPage }) {
  const state = runState(page.view.run)
  return <div className="flex min-w-0 max-w-full shrink-0 items-center gap-3 text-[13px] text-lw-text-2">
    <StatePill tone={state.tone} label={state.label} />
    {page.where && <span className="min-w-0 max-w-[18rem] truncate" title={page.where}>{page.where}</span>}
    <RunBar page={page} className="w-32 shrink-0 lg:w-44" />
  </div>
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
    {page.inputs.length > 0 && <DockCard label="Inputs" folded={folds.folded("inputs")} onFold={() => folds.toggle("inputs")} heading={<h2 className={cardTitle}>Inputs<span className="font-medium text-lw-faint">{page.inputs.length}</span></h2>}>
      <ValueList secrets={secrets} values={page.inputs} clamp className="px-4 pb-3" />
    </DockCard>}
    {!narrow && <DockCard label="Steps" folded={folds.folded("steps")} onFold={() => folds.toggle("steps")} heading={<h2 className={cardTitle}>Steps<span className="font-medium text-lw-faint">{steps.length}</span></h2>}>
      <StepOutline steps={steps} run={run} now={page.now} selected={selected} onPick={focusNode} />
    </DockCard>}
  </>
  const anyNotice = notices.refreshFailed || notices.changed || notices.ended
  const shownNotices = anyNotice && <>{notices.refreshFailed}{notices.changed}{notices.ended && <div className="rounded-lg border border-lw-line bg-lw-surface px-3 py-2">{notices.ended}</div>}</>
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <CanvasHeader back={{ to: "/workflows?tab=runs", label: "Runs" }} title={run.workflow_title}
      subtitle={<>{page.subtitle} <UsageLine filter="run" value={run.id} group="step" prefix="· " /> · <span className="font-lw-mono text-[11px] text-lw-faint">{run.id} · <span title={run.definition_source}>{sourceLabel(run.definition_source ?? "")}</span></span></>}>
      <CanvasStatus page={page} />
      {narrow && <div role="group" aria-label="View" className="flex rounded-lg border border-lw-line bg-lw-ground p-0.5">
        <button type="button" aria-pressed={false} onClick={onList} className="h-8 rounded-md px-3 text-xs text-lw-text-2">List</button>
        <button type="button" aria-pressed={true} className="h-8 rounded-md bg-lw-selected px-3 text-xs font-medium text-lw-text">Graph</button>
      </div>}
      {page.cancel}
    </CanvasHeader>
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
  if (loading) return <main className="flex min-h-0 flex-1 flex-col"><LoadingState label="Loading the workflow run…" /></main>
  if (!data) return <main className="p-6 font-lw text-lw-text">
    <Link to="/workflows?tab=runs" className="text-sm text-lw-link">← Runs</Link>
    <div role="alert" className="mt-4 space-y-2 text-sm text-lw-error"><p>{error || "Run not found"}</p><Button variant="outline" disabled={refreshing} onClick={() => { void refresh() }}>Retry</Button></div>
  </main>
  const run = data.run
  const secrets = secretValues(data)
  const graphKey = `${baseUrl}:${runId}`
  // A failed run keeps what it holds for Retry; Cancel gives it up.
  const cancellable = live.has(run.status) || run.status === "failed"
  const page: RunPage = {
    view: data, runId, refresh, now, secrets, graphKey,
    subtitle: <RunSubtitle view={data} now={now} />,
    // The bar and the position count the run's own steps; a loop's passes
    // are under it in the list.
    where: runWhere(run, (data.steps ?? []).filter(isTopStep).map(asStepLike)),
    cancel: cancellable && <Button variant="ghost" size="sm" className="shrink-0 self-start sm:self-center" onClick={async () => { await cancelWorkflow(baseUrl, runId); await refresh() }}>Cancel run</Button>,
    notices: runNotices(data, secrets, { error, refreshing, refresh }),
    nowPanel: <Now key={graphKey} view={data} runId={runId} refresh={refresh} now={now} secrets={secrets} />,
    inputs: objectEntries(run.inputs_json).filter(([, value]) => value !== "" && value !== null),
  }
  if (graph.graph && (!narrow || graphOn)) return <RunCanvas page={page} graph={graph} selection={selection} narrow={narrow} onList={() => setGraphOn(false)} />
  const needsYou = graph.graph && <NeedsYouList rows={graph.needsYou} steps={data.steps ?? []} runId={runId} refresh={refresh} onFocus={selection.focusNode} />
  return <RunList page={page} needsYou={needsYou} onGraph={graph.graph ? () => setGraphOn(true) : undefined} />
}
