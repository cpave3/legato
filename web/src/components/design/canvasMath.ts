// The design canvas's view: where the world (the frames side by side, in CSS
// pixels at 100%) sits in the viewport, and at what scale. Pure functions,
// so the gestures that use them stay simple.

export interface CanvasView { x: number; y: number; scale: number }
export interface Size { width: number; height: number }
export interface Point { x: number; y: number }

export const MIN_SCALE = 0.05
export const MAX_SCALE = 4

export const clampScale = (scale: number) => Math.min(MAX_SCALE, Math.max(MIN_SCALE, scale))

/** Scales by factor about a point of the viewport, which stays put on screen. */
export function zoomAbout(view: CanvasView, factor: number, at: Point): CanvasView {
  const scale = clampScale(view.scale * factor)
  const k = scale / view.scale
  return { scale, x: at.x - (at.x - view.x) * k, y: at.y - (at.y - view.y) * k }
}

/** The view that shows the whole world with padding, at 100% at most; null without sizes. */
export function fitView(viewport: Size, world: Size, padding: number): CanvasView | null {
  if (!viewport.width || !viewport.height || !world.width || !world.height) return null
  const scale = clampScale(Math.min((viewport.width - padding * 2) / world.width, (viewport.height - padding * 2) / world.height, 1))
  return { scale, x: (viewport.width - world.width * scale) / 2, y: (viewport.height - world.height * scale) / 2 }
}

/** The view that puts a world point in the middle of the viewport. */
export function centreView(view: CanvasView, viewport: Size, point: Point): CanvasView {
  return { ...view, x: viewport.width / 2 - point.x * view.scale, y: viewport.height / 2 - point.y * view.scale }
}

export function panView(view: CanvasView, dx: number, dy: number): CanvasView {
  return { ...view, x: view.x + dx, y: view.y + dy }
}

/** The middle of two points and the distance between them, for a pinch. */
export function pinchOf(a: Point, b: Point): { mid: Point; distance: number } {
  return { mid: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }, distance: Math.hypot(a.x - b.x, a.y - b.y) }
}

/** What a wheel event says, as the canvas reads it. */
export interface Wheel {
  deltaX: number
  deltaY: number
  // 0 pixels, 1 lines, 2 pages, as WheelEvent.deltaMode.
  deltaMode: number
  ctrlKey: boolean
  metaKey: boolean
  shiftKey: boolean
}

const PIXELS_PER_LINE = 16
// How far a pixel of wheel zooms. A mouse wheel's notch (100 px) zooms by
// about 10%. A trackpad pinch comes as a wheel with ctrl whose deltaY Chrome
// makes -100·ln(scale), so 0.01 follows the fingers exactly.
const WHEEL_ZOOM = 0.001
const PINCH_ZOOM = 0.01
// No one event zooms by more than this, however coarse the wheel.
const MAX_STEP_IN = 1.18
const MAX_STEP_OUT = 0.85
// A pixel delta smaller than a notch is a trackpad's (or a free-spinning wheel's).
const NOTCH = 50

/** How far a wheel's deltaY (in pixels) zooms: in proportion to it, within one step's bounds. */
export function wheelZoomFactor(deltaY: number, pinch: boolean): number {
  const factor = Math.exp(-deltaY * (pinch ? PINCH_ZOOM : WHEEL_ZOOM))
  return Math.min(MAX_STEP_IN, Math.max(MAX_STEP_OUT, factor))
}

export type WheelGesture = { kind: "zoom"; factor: number } | { kind: "pan"; dx: number; dy: number }

const pan = (dx: number, dy: number): WheelGesture => ({ kind: "pan", dx: dx ? -dx : 0, dy: dy ? -dy : 0 })

/**
 * What a wheel event does on the canvas, its deltas read in pixels (lines
 * are 16 px, pages the viewport's height). A mouse wheel zooms, with or
 * without ctrl or cmd; a trackpad pinch (a wheel with ctrl and small deltas)
 * zooms with the fingers. Shift pans sideways, and a trackpad scroll (small
 * deltas, or any sideways) pans by its deltas.
 */
export function readWheel(wheel: Wheel, pageHeight: number): WheelGesture {
  const unit = [1, PIXELS_PER_LINE, pageHeight][wheel.deltaMode] ?? 1
  const dx = wheel.deltaX * unit
  const dy = wheel.deltaY * unit
  const trackpad = wheel.deltaMode === 0 && (dx !== 0 || Math.abs(dy) < NOTCH)
  if (wheel.ctrlKey || wheel.metaKey) return { kind: "zoom", factor: wheelZoomFactor(dy, trackpad) }
  if (wheel.shiftKey) return dx !== 0 ? pan(dx, dy) : pan(dy, 0)
  if (trackpad) return pan(dx, dy)
  return { kind: "zoom", factor: wheelZoomFactor(dy, false) }
}

/** The view after a wheel event at a point of the viewport (readWheel). */
export function wheelMove(view: CanvasView, wheel: Wheel, at: Point, pageHeight: number): CanvasView {
  const gesture = readWheel(wheel, pageHeight)
  return gesture.kind === "zoom" ? zoomAbout(view, gesture.factor, at) : panView(view, gesture.dx, gesture.dy)
}
