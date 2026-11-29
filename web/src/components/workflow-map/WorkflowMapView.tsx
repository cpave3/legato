import { useCallback, useMemo, useState, type ReactNode } from "react"
import { useNavigate } from "react-router-dom"
import { mapTags, tagView, type WorkflowMap, type WorkflowMapNode } from "../../lib/workflowMap"
import { sourceLabel } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { DockCard, PanelClose } from "../workflow-canvas/DockCard"
import { cardTitle, floatingPanel } from "../workflow-canvas/canvasStyles"
import { useCardFolds } from "../workflow-canvas/useCardFolds"
import { WorkflowCanvas } from "../workflow-canvas/WorkflowCanvas"
import { LazyWorkflowMapCanvas } from "./LazyWorkflowMapCanvas"

export type WorkflowMapViewProps = {
  /** map is null while it loads; empty says why there is none. */
  map: WorkflowMap | null
  empty?: ReactNode
  /** notices float over the map (a strip above it on a phone). */
  notices?: ReactNode
  /** problems are the workflow files that could not be read: a card of
   * their own, so they never cover the map. */
  problems?: { path: string; error: string }[]
  narrow: boolean
}

// WorkflowMapView is the Workflows tab's map (LEG-710) on the canvas every
// workflow graph is drawn on (LEG-651): every workflow as a box and a line
// from each workflow to each it calls, with the tag filter and the legend
// docked left and a broken file's problem in the side panel.
export function WorkflowMapView({ map, empty, notices, problems = [], narrow }: WorkflowMapViewProps) {
  const navigate = useNavigate()
  const [tag, setTag] = useState("")
  // A broken file or a missing workflow has no page of its own: choosing
  // one says what is wrong with it in the side panel.
  const [problem, setProblem] = useState<WorkflowMapNode | null>(null)
  const open = useCallback((node: WorkflowMapNode) => {
    if (node.broken || node.missing) setProblem(node)
    else navigate(`/workflows/${encodeURIComponent(node.name)}`)
  }, [navigate])
  const close = useCallback(() => setProblem(null), [])
  // The legend starts folded on a phone, where the cards are a sheet.
  const folds = useCardFolds("legato:workflow-map:folds", { legend: narrow })
  const tags = useMemo(() => map ? mapTags(map) : [], [map])
  const view = useMemo(() => map ? tagView(map, tags.includes(tag) ? tag : "") : null, [map, tag, tags])
  const chip = (value: string, label: string) => <button key={value || "all"} type="button" aria-pressed={tag === value} onClick={() => setTag(value)}
    className={cn("inline-flex min-h-9 items-center rounded-full border px-3 text-[13px]", tag === value ? "border-lw-accent bg-lw-selected text-lw-text" : "border-lw-line-strong bg-lw-surface text-lw-text-2 hover:text-lw-text")}>{label}</button>
  const cardOf = (key: string, label: string, heading: ReactNode, body: ReactNode, tone?: "error") => <DockCard key={key} label={label} folded={folds.folded(key)} onFold={() => folds.toggle(key)} tone={tone}
    heading={<h2 className={cardTitle}>{heading}</h2>}>{body}</DockCard>
  const cards = map && <>
    {problems.length > 0 && cardOf("problems", "Problems", <>Problems<span className="font-medium text-lw-faint">{problems.length}</span></>, <ul className="space-y-2 px-4 pb-3 text-[13px] text-lw-danger">
      {problems.map(problem => <li key={problem.path} className="break-words"><span className="font-lw-mono" title={problem.path}>{sourceLabel(problem.path)}</span>: {problem.error}</li>)}
    </ul>, "error")}
    {tags.length > 0 && cardOf("tags", "Tags", "Tags", <div role="group" aria-label="Tag" className="flex flex-wrap gap-2 px-4 pb-3">
      {chip("", "All")}
      {tags.map(item => chip(item, item))}
    </div>)}
    {cardOf("legend", "How to read the map", "How to read it", <Legend />)}
  </>
  const shown = view && view.map.nodes.length > 0 ? view : null
  return <WorkflowCanvas label="Workflow map" narrow={narrow} notices={notices} cards={cards}
    draw={shown ? canvas => <LazyWorkflowMapCanvas map={shown.map} context={shown.context} onOpen={open} canvas={canvas} /> : undefined}
    empty={map ? "No workflows to map" : empty}
    panel={problem && <MapProblem node={problem} onClose={narrow ? undefined : close} />} panelTitle={problem?.name ?? ""}
    selected={problem !== null} onClosePanel={close} hiddenPill={tag || "Tags and legend"} dockYields />
}

// Legend says how to read the map's boxes and lines.
function Legend() {
  return <ul className="space-y-1.5 px-4 pb-3 text-[13px] text-lw-text-2">
    <li>Lines run from a workflow to each one it calls; <span className="text-lw-text">dashed</span> when it calls it as one of an input's choices, <span className="text-lw-text">in a loop</span> when a loop calls it.</li>
    <li>The dot is its triggers: green on, amber some paused, grey paused.</li>
    <li>Hover or tap a workflow to light its calls; click to open it.</li>
  </ul>
}

// MapProblem is what is wrong with a broken file or a missing workflow
// chosen on the map: the side panel, or a sheet on a phone.
function MapProblem({ node, onClose }: { node: WorkflowMapNode; onClose?: () => void }) {
  return <aside aria-label={node.name} className={cn("flex flex-col gap-3 rounded-xl border border-lw-danger-line bg-lw-surface p-4 text-sm", onClose && floatingPanel)}>
    <div className="flex items-start gap-2">
      <div className="min-w-0 flex-1">
        <p className="text-[11px] font-medium uppercase tracking-wide text-lw-text-2">{node.broken ? "Broken file" : "Missing workflow"}</p>
        <h2 className="mt-0.5 break-words font-lw-mono text-[15px] font-semibold">{node.name}</h2>
      </div>
      <PanelClose onClose={onClose} />
    </div>
    <p role="alert" className="break-words rounded-lg border border-lw-danger-line bg-lw-error-soft p-3 text-lw-danger">
      {node.broken
        ? <><span className="font-lw-mono" title={node.source}>{sourceLabel(node.source ?? "")}</span> can't be parsed: {node.error}</>
        : <>No workflow is named <span className="font-lw-mono">{node.name}</span>, though another workflow calls it.</>}
    </p>
  </aside>
}
