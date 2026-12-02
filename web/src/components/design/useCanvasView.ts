import { useCallback, useEffect, useRef, useState, type Dispatch, type PointerEvent as ReactPointerEvent, type RefObject, type SetStateAction } from "react"
import { centreView, fitView, panView, pinchOf, zoomAbout, type CanvasView, type Point, type Size } from "./canvasMath"

// The design canvas's view and the gestures that move it. One transform on
// one layer draws the view, so the frames keep their exact size.

const FIT_PADDING = 48

type SetView = Dispatch<SetStateAction<CanvasView>>

function sizeOf(el: HTMLElement | null): Size {
  return { width: el?.clientWidth ?? 0, height: el?.clientHeight ?? 0 }
}

function editable(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null
  if (!el?.tagName) return false
  return el.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName)
}

function localPoint(event: { clientX: number; clientY: number }, el: Element): Point {
  const box = el.getBoundingClientRect()
  return { x: event.clientX - box.left, y: event.clientY - box.top }
}

// Wheel and trackpad: scroll pans; ctrl or cmd (and a trackpad's pinch,
// which the browser sends as a wheel with ctrl) zooms about the pointer.
function useWheel(viewport: RefObject<HTMLDivElement | null>, setView: SetView) {
  useEffect(() => {
    const el = viewport.current
    if (!el) return
    const onWheel = (event: WheelEvent) => {
      event.preventDefault()
      if (event.ctrlKey || event.metaKey) {
        const at = localPoint(event, el)
        setView(view => zoomAbout(view, Math.exp(-event.deltaY * 0.01), at))
        return
      }
      const unit = event.deltaMode === 1 ? 16 : 1
      setView(view => panView(view, -event.deltaX * unit, -event.deltaY * unit))
    }
    el.addEventListener("wheel", onWheel, { passive: false })
    return () => el.removeEventListener("wheel", onWheel)
  }, [viewport, setView])
}

type KeyActions = { zoomAt: (factor: number) => void; actualSize: () => void; fit: () => void }

function keyAction(key: string, actions: KeyActions): (() => void) | null {
  switch (key) {
    case "+": case "=": return () => actions.zoomAt(1.25)
    case "-": case "_": return () => actions.zoomAt(0.8)
    case "0": return actions.actualSize
    case "1": return actions.fit
    default: return null
  }
}

// Keys: + and − zoom, 0 is 100%, 1 fits; space held lets any drag pan.
function useCanvasKeys({ zoomAt, actualSize, fit }: KeyActions): boolean {
  const [spaceHeld, setSpaceHeld] = useState(false)
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (editable(event.target) || event.altKey) return
      if (event.key === " ") {
        event.preventDefault()
        setSpaceHeld(true)
        return
      }
      const action = event.ctrlKey || event.metaKey ? null : keyAction(event.key, { zoomAt, actualSize, fit })
      if (!action) return
      event.preventDefault()
      action()
    }
    const onKeyUp = (event: KeyboardEvent) => { if (event.key === " ") setSpaceHeld(false) }
    const onBlur = () => setSpaceHeld(false)
    window.addEventListener("keydown", onKeyDown)
    window.addEventListener("keyup", onKeyUp)
    window.addEventListener("blur", onBlur)
    return () => {
      window.removeEventListener("keydown", onKeyDown)
      window.removeEventListener("keyup", onKeyUp)
      window.removeEventListener("blur", onBlur)
    }
  }, [zoomAt, actualSize, fit])
  return spaceHeld
}

type Gesture = { start: Point; view: CanvasView; distance?: number }

function gestureFrom(points: Point[], view: CanvasView): Gesture | null {
  if (points.length === 0) return null
  if (points.length === 1) return { start: points[0], view }
  const { mid, distance } = pinchOf(points[0], points[1])
  return { start: mid, view, distance }
}

function viewFor(gesture: Gesture, points: Point[]): CanvasView {
  if (points.length >= 2 && gesture.distance) {
    const { mid, distance } = pinchOf(points[0], points[1])
    const zoomed = zoomAbout(gesture.view, distance / gesture.distance, gesture.start)
    return panView(zoomed, mid.x - gesture.start.x, mid.y - gesture.start.y)
  }
  return panView(gesture.view, points[0].x - gesture.start.x, points[0].y - gesture.start.y)
}

// Pointers: a drag pans from empty space, or from anywhere while space is
// held; two fingers pinch. While it lasts, the frames let the pointer by.
function usePointerGestures(viewRef: RefObject<CanvasView>, setView: SetView, spaceHeld: boolean) {
  const [panning, setPanning] = useState(false)
  const pointers = useRef(new Map<number, Point>())
  const gesture = useRef<Gesture | null>(null)
  const restart = useCallback(() => { gesture.current = gestureFrom([...pointers.current.values()], viewRef.current) }, [viewRef])

  const onPointerDown = useCallback((event: ReactPointerEvent<HTMLDivElement>, onEmptySpace: boolean) => {
    const primary = event.button === 0 || event.pointerType !== "mouse"
    const starts = onEmptySpace || spaceHeld || pointers.current.size > 0
    if (!primary || !starts) return
    event.currentTarget.setPointerCapture?.(event.pointerId)
    pointers.current.set(event.pointerId, localPoint(event, event.currentTarget))
    restart()
    setPanning(true)
  }, [spaceHeld, restart])

  const onPointerMove = useCallback((event: ReactPointerEvent<HTMLDivElement>) => {
    if (!pointers.current.has(event.pointerId) || !gesture.current) return
    pointers.current.set(event.pointerId, localPoint(event, event.currentTarget))
    setView(viewFor(gesture.current, [...pointers.current.values()]))
  }, [setView])

  const onPointerUp = useCallback((event: ReactPointerEvent<HTMLDivElement>) => {
    if (!pointers.current.delete(event.pointerId)) return
    restart()
    if (pointers.current.size === 0) setPanning(false)
  }, [restart])

  return { panning, pointerHandlers: { onPointerDown, onPointerMove, onPointerUp, onPointerCancel: onPointerUp } }
}

export function useCanvasView(world: Size) {
  const viewport = useRef<HTMLDivElement>(null)
  const [view, setView] = useState<CanvasView>({ x: FIT_PADDING, y: FIT_PADDING, scale: 0.5 })
  const viewRef = useRef(view)
  useEffect(() => { viewRef.current = view }, [view])

  /** Scales by factor about a point of the viewport (the centre by default). */
  const zoomAt = useCallback((factor: number, at?: Point) => {
    const { width, height } = sizeOf(viewport.current)
    setView(current => zoomAbout(current, factor, at ?? { x: width / 2, y: height / 2 }))
  }, [])

  const fit = useCallback(() => {
    const next = fitView(sizeOf(viewport.current), world, FIT_PADDING)
    if (next) setView(next)
  }, [world])

  const actualSize = useCallback(() => zoomAt(1 / viewRef.current.scale), [zoomAt])

  /** Puts a point of the world in the middle of the viewport. */
  const centreOn = useCallback((point: Point) => {
    const size = sizeOf(viewport.current)
    setView(current => centreView(current, size, point))
  }, [])

  useWheel(viewport, setView)
  const spaceHeld = useCanvasKeys({ zoomAt, actualSize, fit })
  const { panning, pointerHandlers } = usePointerGestures(viewRef, setView, spaceHeld)

  return { viewport, view, zoomAt, fit, actualSize, centreOn, panning, spaceHeld, pointerHandlers }
}
