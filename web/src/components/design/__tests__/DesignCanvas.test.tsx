import { act, cleanup, render } from "@testing-library/react"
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
  const wheel = (init: WheelEventInit) => act(() => { viewport.dispatchEvent(new WheelEvent("wheel", { bubbles: true, cancelable: true, ...init })) })
  return { view, wheel }
}

// The world point drawn at a point of the viewport.
const worldAt = (view: { x: number; y: number; scale: number }, at: { x: number; y: number }) => ({ x: (at.x - view.x) / view.scale, y: (at.y - view.y) / view.scale })

describe("the mouse wheel on the design canvas", () => {
  it("zooms in about the pointer, keeping the point under it where it was", () => {
    const { view, wheel } = showCanvas()
    const at = { x: 300, y: 200 }
    const before = worldAt(view(), at)

    wheel({ deltaY: -100, clientX: at.x, clientY: at.y })

    expect(view().scale).toBeGreaterThan(0.5)
    const after = worldAt(view(), at)
    expect(after.x).toBeCloseTo(before.x, 6)
    expect(after.y).toBeCloseTo(before.y, 6)
  })

  it("zooms out when turned towards the operator, and in by the same step back", () => {
    const { view, wheel } = showCanvas()
    wheel({ deltaY: 100, clientX: 10, clientY: 10 })
    expect(view().scale).toBeLessThan(0.5)
    wheel({ deltaY: -100, clientX: 10, clientY: 10 })
    expect(view().scale).toBeCloseTo(0.5, 6)
  })

  it("zooms by lines as a wheel that counts lines reports them", () => {
    const { view, wheel } = showCanvas()
    wheel({ deltaY: -3, deltaMode: WheelEvent.DOM_DELTA_LINE, clientX: 10, clientY: 10 })
    expect(view().scale).toBeGreaterThan(0.54)
  })

  it("keeps zooming on a trackpad pinch, which comes as a wheel with ctrl", () => {
    const { view, wheel } = showCanvas()
    const at = { x: 120, y: 80 }
    const before = worldAt(view(), at)
    wheel({ deltaY: -10, ctrlKey: true, clientX: at.x, clientY: at.y })
    expect(view().scale).toBeGreaterThan(0.5)
    expect(worldAt(view(), at).x).toBeCloseTo(before.x, 6)
  })

  it("pans with Shift held, sideways", () => {
    const { view, wheel } = showCanvas()
    wheel({ deltaY: 40, shiftKey: true })
    expect(view()).toEqual({ x: 8, y: 48, scale: 0.5 })
  })

  it("pans on a two-finger trackpad scroll that moves sideways at all", () => {
    const { view, wheel } = showCanvas()
    wheel({ deltaX: 3, deltaY: 20 })
    expect(view()).toEqual({ x: 45, y: 28, scale: 0.5 })
  })

  it("stays inside the zoom limits", () => {
    const { view, wheel } = showCanvas()
    for (let i = 0; i < 60; i++) wheel({ deltaY: -100 })
    expect(view().scale).toBe(MAX_SCALE)
    for (let i = 0; i < 120; i++) wheel({ deltaY: 100 })
    expect(view().scale).toBe(MIN_SCALE)
  })
})
