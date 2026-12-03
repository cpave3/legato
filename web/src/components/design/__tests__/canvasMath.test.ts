import { describe, expect, it } from "vitest"
import { MAX_SCALE, MIN_SCALE, centreView, clampScale, fitView, panView, readWheel, wheelZoomFactor, zoomAbout, type Wheel } from "../canvasMath"

describe("the design canvas's maths", () => {
  it("keeps the scale between its bounds", () => {
    expect(clampScale(0.001)).toBe(MIN_SCALE)
    expect(clampScale(100)).toBe(MAX_SCALE)
    expect(clampScale(0.5)).toBe(0.5)
  })

  it("zooms about a point, which stays where it was on screen", () => {
    // The world point under (200, 100) is (100, 50) at scale 1 from (100, 50).
    const next = zoomAbout({ x: 100, y: 50, scale: 1 }, 2, { x: 200, y: 100 })
    expect(next).toEqual({ x: 0, y: 0, scale: 2 })
    // (100, 50) in the world is still drawn at (200, 100).
    expect(next.x + 100 * next.scale).toBe(200)
    expect(next.y + 50 * next.scale).toBe(100)
  })

  it("fits the world inside the viewport with padding, never past 100%", () => {
    expect(fitView({ width: 1096, height: 600 }, { width: 2000, height: 1000 }, 48)).toEqual({ scale: 0.5, x: 48, y: 50 })
    expect(fitView({ width: 2000, height: 2000 }, { width: 400, height: 300 }, 48)).toEqual({ scale: 1, x: 800, y: 850 })
    expect(fitView({ width: 0, height: 0 }, { width: 400, height: 300 }, 48)).toBeNull()
  })

  it("centres a world point in the viewport at the current scale", () => {
    expect(centreView({ x: 0, y: 0, scale: 0.5 }, { width: 800, height: 600 }, { x: 400, y: 200 })).toEqual({ x: 200, y: 200, scale: 0.5 })
  })

  it("pans by a distance on screen", () => {
    expect(panView({ x: 10, y: 20, scale: 2 }, -5, 7)).toEqual({ x: 5, y: 27, scale: 2 })
  })
})

// A wheel event as the canvas reads it, in pixels unless it says otherwise.
const wheel = (init: Partial<Wheel>): Wheel => ({ deltaX: 0, deltaY: 0, deltaMode: 0, ctrlKey: false, metaKey: false, shiftKey: false, ...init })
const PAGE = 600

describe("how far the wheel zooms", () => {
  it("zooms by about 10% for one notch of a mouse wheel (100 px), in or out", () => {
    expect(wheelZoomFactor(-100, false)).toBeGreaterThan(1.09)
    expect(wheelZoomFactor(-100, false)).toBeLessThan(1.12)
    expect(wheelZoomFactor(100, false)).toBeGreaterThan(0.89)
    expect(wheelZoomFactor(100, false)).toBeLessThan(0.92)
  })

  it("zooms in proportion to the delta, so half a notch is a smaller step", () => {
    expect(wheelZoomFactor(-50, false)).toBeGreaterThan(1)
    expect(wheelZoomFactor(-50, false)).toBeLessThan(wheelZoomFactor(-100, false))
  })

  it("never zooms one event by more than 18% in or 15% out", () => {
    expect(wheelZoomFactor(-1000, false)).toBeCloseTo(1.18, 6)
    expect(wheelZoomFactor(1000, false)).toBeCloseTo(0.85, 6)
    expect(wheelZoomFactor(-200, true)).toBeCloseTo(1.18, 6)
    expect(wheelZoomFactor(200, true)).toBeCloseTo(0.85, 6)
  })
})

describe("what a wheel event does on the canvas", () => {
  it("zooms on a mouse wheel's notch", () => {
    const gesture = readWheel(wheel({ deltaY: -100 }), PAGE)
    expect(gesture.kind).toBe("zoom")
    if (gesture.kind === "zoom") expect(gesture.factor).toBeCloseTo(wheelZoomFactor(-100, false), 9)
  })

  it("zooms a notch with ctrl held by the same small step, not as a pinch", () => {
    const gesture = readWheel(wheel({ deltaY: -100, ctrlKey: true }), PAGE)
    expect(gesture).toEqual({ kind: "zoom", factor: wheelZoomFactor(-100, false) })
  })

  it("zooms on a trackpad pinch, small deltas with ctrl, as fast as the fingers", () => {
    const gesture = readWheel(wheel({ deltaY: -3.5, ctrlKey: true }), PAGE)
    expect(gesture.kind).toBe("zoom")
    // Chrome reports a pinch to scale s as a deltaY of -100·ln(s).
    if (gesture.kind === "zoom") expect(gesture.factor).toBeCloseTo(Math.exp(0.035), 9)
  })

  it("pans on a two-finger trackpad scroll, small or sideways, by its deltas", () => {
    expect(readWheel(wheel({ deltaY: 4.5 }), PAGE)).toEqual({ kind: "pan", dx: 0, dy: -4.5 })
    expect(readWheel(wheel({ deltaX: 2, deltaY: 30 }), PAGE)).toEqual({ kind: "pan", dx: -2, dy: -30 })
  })

  it("pans sideways with Shift held", () => {
    expect(readWheel(wheel({ deltaY: 100, shiftKey: true }), PAGE)).toEqual({ kind: "pan", dx: -100, dy: 0 })
  })

  it("reads lines as 16 px and pages as the viewport's height", () => {
    expect(readWheel(wheel({ deltaY: 3, deltaMode: 1, shiftKey: true }), PAGE)).toEqual({ kind: "pan", dx: -48, dy: 0 })
    expect(readWheel(wheel({ deltaY: 1, deltaMode: 2, shiftKey: true }), PAGE)).toEqual({ kind: "pan", dx: -600, dy: 0 })
  })

  it("zooms on a wheel that counts lines, however few", () => {
    expect(readWheel(wheel({ deltaY: -1, deltaMode: 1 }), PAGE).kind).toBe("zoom")
  })
})
