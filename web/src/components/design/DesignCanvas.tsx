import { useEffect, useLayoutEffect, useMemo, type ReactNode, type RefObject } from "react"
import { Maximize, Minus, Plus } from "lucide-react"
import type { DesignComment, DesignFrame } from "../../lib/design"
import { Button } from "../ui/Button"
import { DesignFrameView, type FrameControls } from "./DesignFrameView"
import { useCanvasView } from "./useCanvasView"
import { LABEL_SPACE, layoutFrames, type FramePlace } from "./layout"
import type { Point } from "./canvasMath"

export interface CanvasProps {
  frames: DesignFrame[]
  controls: FrameControls
  // A comment to bring into view: its pin is centred when it changes.
  focus: { comment: DesignComment; seq: number } | null
  toolbar: ReactNode
}

// Fits once the viewport has a size, and again when the frames change shape.
function useFitWhenSized(viewport: RefObject<HTMLDivElement | null>, frames: DesignFrame[], fit: () => void) {
  const shape = frames.map(frame => `${frame.id}:${frame.width}x${frame.height}`).join(",")
  useLayoutEffect(() => {
    const el = viewport.current
    if (!el) return
    const tryFit = () => {
      const sized = el.clientWidth > 0 && el.clientHeight > 0
      if (sized) fit()
      return sized
    }
    if (tryFit() || typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(() => { if (tryFit()) observer.disconnect() })
    observer.observe(el)
    return () => observer.disconnect()
    // fit changes with the layout, which shape names.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shape])
}

function pinPoint(places: FramePlace[], comment: DesignComment): Point | null {
  const place = places.find(item => item.frame.id === comment.frame_id)
  if (!place) return null
  return { x: place.left + (comment.x ?? 0.5) * place.frame.width, y: LABEL_SPACE + (comment.y ?? 0.5) * place.frame.height }
}

// Centres the canvas on a comment's pin when the comment is chosen.
function useCentreOnFocus(focus: CanvasProps["focus"], places: FramePlace[], centreOn: (point: Point) => void) {
  useEffect(() => {
    const point = focus && pinPoint(places, focus.comment)
    if (point) centreOn(point)
    // Only a new focus moves the view.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focus?.seq])
}

function ZoomControls({ scale, zoomAt, fit, actualSize }: { scale: number; zoomAt: (factor: number) => void; fit: () => void; actualSize: () => void }) {
  return (
    <div className="ml-auto flex items-center gap-1" role="group" aria-label="Zoom">
      <Button variant="ghost" size="icon-sm" aria-label="Zoom out" title="Zoom out (−)" onClick={() => zoomAt(0.8)}><Minus size={15} /></Button>
      <span className="w-12 text-center font-lw-mono text-xs text-lw-text-2" aria-live="polite">{Math.round(scale * 100)}%</span>
      <Button variant="ghost" size="icon-sm" aria-label="Zoom in" title="Zoom in (+)" onClick={() => zoomAt(1.25)}><Plus size={15} /></Button>
      <Button variant="outline" size="sm" title="Fit every frame (1)" onClick={fit}><Maximize size={13} /> Fit</Button>
      <Button variant="outline" size="sm" title="Actual size (0)" onClick={actualSize}>100%</Button>
    </div>
  )
}

function FrameLabel({ frame, scale }: { frame: DesignFrame; scale: number }) {
  return (
    <div className="absolute bottom-full left-0 mb-2 flex origin-bottom-left items-baseline gap-2 whitespace-nowrap text-sm text-lw-text-2" style={{ transform: `scale(${1 / scale})` }}>
      <span className="font-medium text-lw-text">{frame.name}</span>
      <span className="font-lw-mono text-xs text-lw-faint">{frame.width}×{frame.height}</span>
    </div>
  )
}

function onEmptySpace(target: EventTarget, currentTarget: EventTarget) {
  return target === currentTarget || (target as HTMLElement).dataset?.canvasEmpty === "true"
}

// The desktop canvas: every frame side by side on one layer that pans and
// zooms (drag empty space or hold space, Shift + wheel or a trackpad scroll
// pans; the wheel or a pinch zooms about the pointer; + and −, Fit and 100%).
export function DesignCanvas({ frames, controls, focus, toolbar }: CanvasProps) {
  const layout = useMemo(() => layoutFrames(frames), [frames])
  const { viewport, view, zoomAt, fit, actualSize, centreOn, panning, wheeling, spaceHeld, pointerHandlers } = useCanvasView(layout)
  useFitWhenSized(viewport, frames, fit)
  useCentreOnFocus(focus, layout.places, centreOn)
  const still = !panning && !wheeling && !spaceHeld
  const frameControls = { ...controls, pinMode: controls.pinMode && !spaceHeld }

  return (
    <section role="region" aria-label="Design canvas" className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-lw-line px-3 py-2">
        {toolbar}
        <ZoomControls scale={view.scale} zoomAt={zoomAt} fit={fit} actualSize={actualSize} />
      </div>
      <div
        ref={viewport}
        data-design-viewport
        className={`relative min-h-0 flex-1 touch-none select-none overflow-hidden bg-lw-ground ${panning ? "cursor-grabbing" : spaceHeld ? "cursor-grab" : ""}`}
        onPointerDown={event => pointerHandlers.onPointerDown(event, onEmptySpace(event.target, event.currentTarget))}
        onPointerMove={pointerHandlers.onPointerMove}
        onPointerUp={pointerHandlers.onPointerUp}
        onPointerCancel={pointerHandlers.onPointerCancel}
        style={{ backgroundImage: "radial-gradient(var(--color-lw-line) 1px, transparent 1px)", backgroundSize: `${24 * view.scale}px ${24 * view.scale}px`, backgroundPosition: `${view.x}px ${view.y}px` }}
      >
        <div
          data-canvas-empty="true"
          className="absolute left-0 top-0 origin-top-left"
          style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})`, width: layout.width, height: layout.height, willChange: panning || wheeling ? "transform" : undefined }}
        >
          {layout.places.map(({ frame, left }) => (
            <div key={frame.id} className="absolute" style={{ left, top: LABEL_SPACE }}>
              <FrameLabel frame={frame} scale={view.scale} />
              <DesignFrameView frame={frame} scale={view.scale} interactive={still} controls={frameControls} />
            </div>
          ))}
        </div>
      </div>
    </section>
  )
}
