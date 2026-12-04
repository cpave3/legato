import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react"
import { Maximize, Minus, Plus } from "lucide-react"
import type { DesignComment, DesignFrame, DesignSection } from "../../lib/design"
import { Button } from "../ui/Button"
import { DesignNote } from "./DesignNote"
import { DesignFrameView, type FrameControls } from "./DesignFrameView"
import { useCanvasView } from "./useCanvasView"
import { NOTE_WIDTH, SECTION_HEADER, layoutDesign, type FramePlace, type SectionPlace } from "./layout"
import type { CanvasView, Point } from "./canvasMath"

export interface CanvasProps {
  frames: DesignFrame[]
  // Rows of frames (LEG-779); none puts every frame in one row.
  sections?: DesignSection[]
  controls: FrameControls
  // A comment to bring into view: its pin is centred when it changes.
  focus: { comment: DesignComment; seq: number } | null
  toolbar: ReactNode
}

// Fits once the viewport has a size, and again when the frames change shape.
function useFitWhenSized(viewport: RefObject<HTMLDivElement | null>, frames: DesignFrame[], sections: DesignSection[], fit: () => void) {
  const shape = frames.map(frame => `${frame.id}:${frame.width}x${frame.height}${frame.note ? "+note" : ""}`).join(",") +
    "|" + sections.map(section => `${section.id}:${section.frames.join("+")}`).join(",")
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
    // eslint-disable-next-line react-hooks/exhaustive-deps -- fit is made anew each render; shape names the layout it fits
  }, [shape])
}

function pinPoint(places: FramePlace[], comment: DesignComment): Point | null {
  const place = places.find(item => item.frame.id === comment.frame_id)
  if (!place) return null
  return { x: place.left + (comment.x ?? 0.5) * place.frame.width, y: place.top + (comment.y ?? 0.5) * place.frame.height }
}

// Fits when the canvas first has a size or the frames change shape, and
// again whenever the world grows or shrinks (a note or header measured as
// drawn) while the view is still the one that fit made. Once the operator
// moves the view, a measurement no longer refits it.
function useAutoFit(viewport: RefObject<HTMLDivElement | null>, frames: DesignFrame[], sections: DesignSection[], world: { width: number; height: number }, view: CanvasView, fit: () => CanvasView | null) {
  const fitted = useRef<CanvasView | null>(null)
  useFitWhenSized(viewport, frames, sections, () => { fitted.current = fit() })
  useEffect(() => {
    const last = fitted.current
    if (last && last.x === view.x && last.y === view.y && last.scale === view.scale) fitted.current = fit()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only a change of the world's size refits, not a move of the view
  }, [world.width, world.height])
}

// Centres the canvas on a comment's pin when the comment is chosen.
function useCentreOnFocus(focus: CanvasProps["focus"], places: FramePlace[], centreOn: (point: Point) => void) {
  useEffect(() => {
    const point = focus && pinPoint(places, focus.comment)
    if (point) centreOn(point)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only a new focus (seq) moves the view, not a new layout
  }, [focus?.seq])
}

function ZoomControls({ scale, zoomAt, fit, actualSize, children }: { scale: number; zoomAt: (factor: number) => void; fit: () => void; actualSize: () => void; children?: ReactNode }) {
  return (
    <div className="ml-auto flex items-center gap-1">
      {children}
      <div className="flex items-center gap-1" role="group" aria-label="Zoom">
      <Button variant="ghost" size="icon-sm" aria-label="Zoom out" title="Zoom out (−)" onClick={() => zoomAt(0.8)}><Minus size={15} /></Button>
      <span className="w-12 text-center font-lw-mono text-xs text-lw-text-2" aria-live="polite">{Math.round(scale * 100)}%</span>
      <Button variant="ghost" size="icon-sm" aria-label="Zoom in" title="Zoom in (+)" onClick={() => zoomAt(1.25)}><Plus size={15} /></Button>
      <Button variant="outline" size="sm" title="Fit every frame (1)" onClick={fit}><Maximize size={13} /> Fit</Button>
      <Button variant="outline" size="sm" title="Actual size (0)" onClick={actualSize}>100%</Button>
      </div>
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

// The heights of the canvas's notes and section headers, as drawn, by key
// ("note:<frame id>", "section:<section id>"), so the rows leave room for
// them. measure(key) is a ref that follows an element's height while it is
// drawn; a height stays known after its element goes.
function useMeasuredHeights() {
  const [heights, setHeights] = useState<Record<string, number>>({})
  const refs = useRef(new Map<string, (el: HTMLElement | null) => void>())
  const observer = useRef<ResizeObserver | null>(null)
  const keys = useRef(new WeakMap<Element, string>())
  const record = useCallback((el: Element) => {
    const key = keys.current.get(el)
    const height = Math.ceil((el as HTMLElement).offsetHeight)
    if (!key || !(height > 0)) return
    setHeights(current => (current[key] === height ? current : { ...current, [key]: height }))
  }, [])
  useEffect(() => () => observer.current?.disconnect(), [])
  const measure = useCallback((key: string) => {
    let ref = refs.current.get(key)
    if (ref) return ref
    let drawn: HTMLElement | null = null
    ref = (el: HTMLElement | null) => {
      if (drawn) observer.current?.unobserve(drawn)
      drawn = el
      if (!el) return
      keys.current.set(el, key)
      if (!observer.current && typeof ResizeObserver !== "undefined") observer.current = new ResizeObserver(entries => entries.forEach(entry => record(entry.target)))
      observer.current?.observe(el)
      record(el)
    }
    refs.current.set(key, ref)
    return ref
  }, [record])
  return { heights, measure }
}

// A section's title and note, above its row. The title stays one size on
// screen, as frame labels do, so it reads at any zoom; the note zooms with
// the canvas. With notes hidden the header keeps the height it had, so no
// frame moves.
function SectionHeader({ place, scale, notesShown, height, measure }: { place: SectionPlace; scale: number; notesShown: boolean; height?: number; measure: (el: HTMLElement | null) => void }) {
  const { section } = place
  return (
    <div
      ref={notesShown ? measure : undefined}
      data-canvas-pan="true"
      className="absolute left-0 pb-4"
      style={{ top: place.top, width: place.width, minHeight: SECTION_HEADER, height: notesShown ? undefined : height }}
    >
      <h2 className="absolute bottom-full left-0 mb-3 origin-bottom-left whitespace-nowrap text-xl font-semibold text-lw-text" style={{ transform: `scale(${1 / scale})` }}>
        {section.title}
      </h2>
      {notesShown && section.note && <div className="max-w-[720px] text-lw-text-2"><DesignNote body={section.note} /></div>}
    </div>
  )
}

// A frame's note: a card on the frame's right, at its top edge. Not a pin
// target; it moves and zooms with the frame.
function FrameNote({ place, measure }: { place: FramePlace; measure: (el: HTMLElement | null) => void }) {
  if (!place.note || !place.frame.note) return null
  return (
    <aside
      ref={measure}
      role="note"
      aria-label={`Note on ${place.frame.name}`}
      data-canvas-pan="true"
      className="absolute rounded-lg border border-lw-line-strong bg-lw-raised p-4 text-lw-text shadow-md"
      style={{ left: place.note.left, top: place.note.top, width: NOTE_WIDTH }}
    >
      <DesignNote body={place.frame.note} />
    </aside>
  )
}

function NotesToggle({ shown, onChange }: { shown: boolean; onChange: (shown: boolean) => void }) {
  return (
    <label className="mr-2 flex items-center gap-1.5 text-xs text-lw-text-2" title="Show the notes the agent wrote beside frames and sections">
      <input type="checkbox" checked={shown} onChange={event => onChange(event.target.checked)} className="accent-lw-accent" />
      Notes
    </label>
  )
}

// Empty space, or a note or section header, which pan too; never a link.
function onEmptySpace(target: EventTarget, currentTarget: EventTarget) {
  if (target === currentTarget) return true
  const el = target as HTMLElement
  if (el.dataset?.canvasEmpty === "true") return true
  return Boolean(el.closest?.("[data-canvas-pan]") && !el.closest("a"))
}

const NO_SECTIONS: DesignSection[] = []

// The desktop canvas: every section a row of frames, top to bottom, with
// each frame's note on its right, on one layer that pans and zooms (drag
// empty space or hold space, Shift + wheel or a trackpad scroll pans; the
// wheel or a pinch zooms about the pointer; + and −, Fit and 100%).
export function DesignCanvas({ frames, sections = NO_SECTIONS, controls, focus, toolbar }: CanvasProps) {
  const { heights, measure } = useMeasuredHeights()
  const [notesShown, setNotesShown] = useState(true)
  const layout = useMemo(() => layoutDesign(frames, sections, key => heights[key]), [frames, sections, heights])
  const hasNotes = frames.some(frame => frame.note) || sections.some(section => section.note)
  const { viewport, view, zoomAt, fit, actualSize, centreOn, panning, wheeling, spaceHeld, pointerHandlers } = useCanvasView(layout)
  useAutoFit(viewport, frames, sections, layout, view, fit)
  useCentreOnFocus(focus, layout.places, centreOn)
  const still = !panning && !wheeling && !spaceHeld
  const frameControls = { ...controls, pinMode: controls.pinMode && !spaceHeld }

  return (
    <section role="region" aria-label="Design canvas" className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-lw-line px-3 py-2">
        {toolbar}
        <ZoomControls scale={view.scale} zoomAt={zoomAt} fit={fit} actualSize={actualSize}>
          {hasNotes && <NotesToggle shown={notesShown} onChange={setNotesShown} />}
        </ZoomControls>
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
          {layout.sections.map(place => (
            <SectionHeader key={place.section.id} place={place} scale={view.scale} notesShown={notesShown} height={heights[`section:${place.section.id}`]} measure={measure(`section:${place.section.id}`)} />
          ))}
          {layout.places.map(place => (
            <div key={place.frame.id} className="absolute" style={{ left: place.left, top: place.top }}>
              <FrameLabel frame={place.frame} scale={view.scale} />
              <DesignFrameView frame={place.frame} scale={view.scale} interactive={still} controls={frameControls} />
            </div>
          ))}
          {notesShown && layout.places.map(place => <FrameNote key={`note:${place.frame.id}`} place={place} measure={measure(`note:${place.frame.id}`)} />)}
        </div>
      </div>
    </section>
  )
}
