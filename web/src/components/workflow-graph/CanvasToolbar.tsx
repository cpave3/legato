// The view toolbar of a graph drawn as a page (LEG-651): zoom, Fit, Where
// it is, then the page's tools. Shared by a workflow's step graph and the
// workflows map, and so loaded only in their chunks, with React Flow.
import type { ReactNode } from "react"
import { Panel, useReactFlow } from "@xyflow/react"

export const toolButton = "inline-flex h-8 min-w-8 items-center justify-center rounded-md px-2 text-xs text-lw-text hover:bg-lw-selected aria-pressed:bg-lw-selected"

export type CanvasToolbarProps = {
  /** top puts it at the top right, as on a phone, where the cards are a
   * sheet along the bottom; else it is at the bottom left. */
  top: boolean
  zoom: number
  /** onFit shows the whole drawing within the room the docks leave. */
  onFit: () => void
  /** onWhere centres on where a run is; without it there is no button. */
  onWhere?: (() => void) | null
  tools?: ReactNode
}

export function CanvasToolbar({ top, zoom, onFit, onWhere, tools }: CanvasToolbarProps) {
  const flow = useReactFlow()
  return <Panel position={top ? "top-right" : "bottom-left"} className="!m-4">
    <div role="toolbar" aria-label="View" className="flex items-center gap-0.5 rounded-lg border border-lw-line bg-lw-surface p-0.5 font-lw text-lw-text shadow-[var(--shadow-lw-panel)]">
      <button type="button" aria-label="Zoom out" className={toolButton} onClick={() => { void flow.zoomOut() }}>−</button>
      <span className="w-11 text-center font-lw-mono text-xs text-lw-text-2">{Math.round(zoom * 100)}%</span>
      <button type="button" aria-label="Zoom in" className={toolButton} onClick={() => { void flow.zoomIn() }}>+</button>
      <span aria-hidden="true" className="mx-1 h-5 w-px bg-lw-line" />
      <button type="button" aria-label="Fit the whole flow" title="Fit the whole flow" className={toolButton} onClick={onFit}>Fit</button>
      {onWhere && <button type="button" title="Centre on the step the run is at" className={toolButton} onClick={onWhere}>Where it is</button>}
      {tools && <><span aria-hidden="true" className="mx-1 h-5 w-px bg-lw-line" />{tools}</>}
    </div>
  </Panel>
}
