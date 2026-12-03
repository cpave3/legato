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

const PIXELS_PER = [1, 16, 800]
// How far a pixel of wheel zooms: a mouse wheel's notch (100 px) by about
// 22%, and a trackpad pinch (small deltas) as fast as the fingers move.
const WHEEL_ZOOM = 0.002
const PINCH_ZOOM = 0.01

/**
 * The view after a wheel event at a point of the viewport. The wheel zooms
 * about the pointer, as a design tool's does; a trackpad pinch (a wheel with
 * ctrl) and ctrl or cmd with the wheel zoom too. Shift with the wheel pans
 * sideways, and a scroll that moves sideways at all, which only a trackpad
 * sends, pans both ways.
 */
export function wheelMove(view: CanvasView, wheel: Wheel, at: Point): CanvasView {
  const unit = PIXELS_PER[wheel.deltaMode] ?? 1
  const dx = wheel.deltaX * unit
  const dy = wheel.deltaY * unit
  if (wheel.ctrlKey || wheel.metaKey) return zoomAbout(view, Math.exp(-dy * PINCH_ZOOM), at)
  if (wheel.shiftKey) return dx !== 0 ? panView(view, -dx, -dy) : panView(view, -dy, 0)
  if (dx !== 0) return panView(view, -dx, -dy)
  return zoomAbout(view, Math.exp(-dy * WHEEL_ZOOM), at)
}
