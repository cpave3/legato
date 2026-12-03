import { act, cleanup, fireEvent, render } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"
import { DesignCanvas } from "../DesignCanvas"
import type { FrameControls } from "../DesignFrameView"
import { MAX_SCALE, MIN_SCALE } from "../canvasMath"

afterEach(cleanup)

const controls: FrameControls = {
  origin: "https://localhost:3081",
  pinsFor: () => [],
  pinMode: false,
  draft: null,
  selectedPin: null,
  onPlace: () => {},
  onSelectPin: () => {},
  renderDraft: () => null,
}

// The canvas with no frames: jsdom gives the viewport no size, so it keeps
// its first view, (48, 48) at 50%, and the viewport's box starts at (0, 0).
function showCanvas() {
  const { container } = render(<DesignCanvas frames={[]} controls={controls} focus={null} toolbar={null} />)
  const viewport = container.querySelector("[data-design-viewport]") as HTMLElement
  const layer = container.querySelector("[data-canvas-empty]") as HTMLElement
  const view = () => {
    const match = /translate\((-?[\d.e-]+)px, (-?[\d.e-]+)px\) scale\(([\d.e-]+)\)/.exec(layer.style.transform)
    if (!match) throw new Error(`no transform in ${layer.style.transform}`)
    return { x: Number(match[1]), y: Number(match[2]), scale: Number(match[3]) }
  }
  const send = (init: WheelEventInit) => act(() => { viewport.dispatchEvent(new WheelEvent("wheel", { bubbles: true, cancelable: true, ...init })) })
  // Wheel events move the view at the next animation frame, all at once.
  const frame = () => act(() => new Promise<void>(resolve => requestAnimationFrame(() => resolve())))
  const wheel = async (init: WheelEventInit) => { send(init); await frame() }
  const pointer = (type: "pointerDown" | "pointerMove" | "pointerUp", pointerId: number, clientX: number) =>
    act(() => { fireEvent[type](viewport, { pointerId, clientX, clientY: 100, button: 0, pointerType: "touch" }) })
  return { view, wheel, send, frame, pointer }
}

// The world point drawn at a point of the viewport.
const worldAt = (view: { x: number; y: number; scale: number }, at: { x: number; y: number }) => ({ x: (at.x - view.x) / view.scale, y: (at.y - view.y) / view.scale })

describe("the mouse wheel on the design canvas", () => {
  it("zooms in about the pointer, keeping the point under it where it was", async () => {
    const { view, wheel } = showCanvas()
    const at = { x: 300, y: 200 }
    const before = worldAt(view(), at)

    await wheel({ deltaY: -100, clientX: at.x, clientY: at.y })

    expect(view().scale).toBeGreaterThan(0.5)
    const after = worldAt(view(), at)
    expect(after.x).toBeCloseTo(before.x, 6)
    expect(after.y).toBeCloseTo(before.y, 6)
  })

  it("zooms out when turned towards the operator, and in by the same step back", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaY: 100, clientX: 10, clientY: 10 })
    expect(view().scale).toBeLessThan(0.5)
    await wheel({ deltaY: -100, clientX: 10, clientY: 10 })
    expect(view().scale).toBeCloseTo(0.5, 6)
  })

  it("zooms by lines as a wheel that counts lines reports them", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaY: -3, deltaMode: WheelEvent.DOM_DELTA_LINE, clientX: 10, clientY: 10 })
    expect(view().scale).toBeGreaterThan(0.52)
  })

  it("keeps zooming on a trackpad pinch, which comes as a wheel with ctrl", async () => {
    const { view, wheel } = showCanvas()
    const at = { x: 120, y: 80 }
    const before = worldAt(view(), at)
    await wheel({ deltaY: -10, ctrlKey: true, clientX: at.x, clientY: at.y })
    expect(view().scale).toBeGreaterThan(0.5)
    expect(worldAt(view(), at).x).toBeCloseTo(before.x, 6)
  })

  it("pans with Shift held, sideways", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaY: 40, shiftKey: true })
    expect(view()).toEqual({ x: 8, y: 48, scale: 0.5 })
  })

  it("pans on a two-finger trackpad scroll that moves sideways at all", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaX: 3, deltaY: 20 })
    expect(view()).toEqual({ x: 45, y: 28, scale: 0.5 })
  })

  it("pans on a small vertical trackpad scroll", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaY: 6.5 })
    expect(view()).toEqual({ x: 48, y: 41.5, scale: 0.5 })
  })

  it("zooms a ctrl+wheel notch by about 10%, not as a pinch", async () => {
    const { view, wheel } = showCanvas()
    await wheel({ deltaY: -100, ctrlKey: true, clientX: 10, clientY: 10 })
    expect(view().scale).toBeGreaterThan(0.545)
    expect(view().scale).toBeLessThan(0.56)
  })

  it("moves once a frame, by every wheel event that came in it", async () => {
    const { view, send, frame } = showCanvas()
    send({ deltaY: 30, shiftKey: true })
    send({ deltaY: 10, shiftKey: true })
    expect(view().x).toBe(48)
    await frame()
    expect(view()).toEqual({ x: 8, y: 48, scale: 0.5 })
  })

  it("stays inside the zoom limits", async () => {
    const { view, wheel } = showCanvas()
    for (let i = 0; i < 60; i++) await wheel({ deltaY: -100 })
    expect(view().scale).toBe(MAX_SCALE)
    for (let i = 0; i < 120; i++) await wheel({ deltaY: 100 })
    expect(view().scale).toBe(MIN_SCALE)
  })
})

describe("fingers on the design canvas", () => {
  it("keeps a pinch when a finger lifts before the frame that draws it, and drags on from there", async () => {
    const { view, frame, pointer } = showCanvas()
    pointer("pointerDown", 1, 100)
    pointer("pointerDown", 2, 200)
    pointer("pointerMove", 2, 220)
    pointer("pointerUp", 2, 220)
    await frame()
    expect(view().scale).toBeCloseTo(0.6, 6)
    pointer("pointerMove", 1, 110)
    await frame()
    expect(view().scale).toBeCloseTo(0.6, 6)
  })
})
