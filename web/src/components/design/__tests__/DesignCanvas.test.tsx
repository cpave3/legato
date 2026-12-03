import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { DesignCanvas } from "../DesignCanvas"
import type { FrameControls } from "../DesignFrameView"
import { MAX_SCALE, MIN_SCALE } from "../canvasMath"
import { LABEL_SPACE, NOTE_GAP, ROW_GAP, SECTION_HEADER } from "../layout"
import type { DesignComment, DesignFrame, DesignSection } from "../../../lib/design"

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

const frame = (id: string, name: string, note?: string): DesignFrame =>
  ({ id, name, entry: `${id}.html`, width: 390, height: 844, url: `/r/dr-1/${id}.html`, ...(note ? { note } : {}) })

const pin: DesignComment = { id: "c1", revision_id: "dr-1", revision: 1, frame_id: "cart", x: 0.5, y: 0.5, body: "Bigger", created_at: "2026-12-03T09:00:00Z" }

function showSections() {
  const frames = [frame("cart", "Cart", "The **total** sticks to the bottom."), frame("pay", "Pay"), frame("done", "Done")]
  const sections: DesignSection[] = [{ id: "checkout", title: "Checkout", note: "Two steps, on a phone.", frames: ["cart", "pay"] }]
  const pinned = { ...controls, pinsFor: (id: string) => (id === "cart" ? [{ comment: pin, number: 1, earlier: false }] : []) }
  const { container } = render(<DesignCanvas frames={frames} sections={sections} controls={pinned} focus={null} toolbar={null} />)
  const frameBox = (id: string) => (container.querySelector(`[data-frame-id="${id}"]`) as HTMLElement).parentElement as HTMLElement
  return { frameBox }
}

describe("sections and notes on the design canvas", () => {
  it("draws a section's title and note above its row, and the frames in none in a row below", () => {
    const { frameBox } = showSections()
    expect(screen.getByRole("heading", { name: "Checkout" })).toBeTruthy()
    expect(screen.getByText("Two steps, on a phone.")).toBeTruthy()
    expect(frameBox("cart").style.top).toBe(`${SECTION_HEADER + LABEL_SPACE}px`)
    expect(frameBox("pay").style.top).toBe(`${SECTION_HEADER + LABEL_SPACE}px`)
    expect(frameBox("done").style.top).toBe(`${SECTION_HEADER + LABEL_SPACE + 844 + ROW_GAP + LABEL_SPACE}px`)
  })

  it("shows a frame's note beside it, on its right, as Markdown", () => {
    showSections()
    const note = screen.getByRole("note", { name: "Note on Cart" })
    expect(note.style.left).toBe(`${390 + NOTE_GAP}px`)
    expect(note.style.top).toBe(`${SECTION_HEADER + LABEL_SPACE}px`)
    expect(within(note).getByText("total").tagName).toBe("STRONG")
  })

  it("hides every note with the toolbar's toggle, and keeps the frames and pins where they were", () => {
    const { frameBox } = showSections()
    const before = frameBox("pay").style.left
    fireEvent.click(screen.getByRole("checkbox", { name: "Notes" }))
    expect(screen.queryByRole("note", { name: "Note on Cart" })).toBeNull()
    expect(screen.queryByText("Two steps, on a phone.")).toBeNull()
    expect(screen.getByRole("heading", { name: "Checkout" })).toBeTruthy()
    expect(frameBox("pay").style.left).toBe(before)
    expect(screen.getByRole("button", { name: /^Pin 1: Bigger/ })).toBeTruthy()
    fireEvent.click(screen.getByRole("checkbox", { name: "Notes" }))
    expect(screen.getByRole("note", { name: "Note on Cart" })).toBeTruthy()
  })

  it("offers no notes toggle for a design without notes", () => {
    render(<DesignCanvas frames={[frame("a", "A")]} controls={controls} focus={null} toolbar={null} />)
    expect(screen.queryByRole("checkbox", { name: "Notes" })).toBeNull()
    expect(screen.queryByRole("heading")).toBeNull()
  })
})

describe("the first fit of the design canvas", () => {
  afterEach(() => { vi.restoreAllMocks() })

  it("fits again once a note is measured taller than its frame, so the opening view shows it", () => {
    // jsdom lays nothing out: give the viewport a size and the note a height.
    const sized = (el: HTMLElement, viewport: number, note: number, other = 0) =>
      el.dataset?.designViewport !== undefined ? viewport : el.getAttribute?.("role") === "note" ? note : other
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(function (this: HTMLElement) { return sized(this, 1000, 0) })
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return sized(this, 600, 0) })
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) { return sized(this, 600, 1000) })
    const frames = [{ ...frame("chip", "Chip", "A long note."), height: 100 }]
    const { container } = render(<DesignCanvas frames={frames} controls={controls} focus={null} toolbar={null} />)
    const layer = container.querySelector("[data-canvas-empty]") as HTMLElement
    const scale = Number(/scale\(([\d.e-]+)\)/.exec(layer.style.transform)?.[1])
    // The world is the note's 1000 px and the label's 40 px tall: (600 − 2 × 48) / 1040.
    expect(scale).toBeCloseTo(504 / 1040, 3)
  })
})
