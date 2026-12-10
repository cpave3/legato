import { act, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { DesignFrameView, type FrameControls } from "../DesignFrameView"
import { FRAME_LOAD_TIMEOUT_MS } from "../useFrameLoad"
import type { DesignFrame } from "../../../lib/design"

const frame: DesignFrame = { id: "f1", name: "Phone", entry: "phone.html", width: 390, height: 844, url: "/r/dr-0123/phone.html" }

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

function renderFrame() {
  render(<DesignFrameView frame={frame} scale={1} interactive controls={controls} />)
  return screen.getByTitle("Design frame: Phone")
}

describe("a design frame that does not load", () => {
  beforeEach(() => { vi.useFakeTimers() })
  afterEach(() => { vi.useRealTimers() })

  it("says so after the timeout, with a link to open the frame on its own", async () => {
    renderFrame()
    await act(async () => { await vi.advanceTimersByTimeAsync(FRAME_LOAD_TIMEOUT_MS - 1) })
    expect(screen.queryByText(/hasn't loaded/)).toBeNull()

    await act(async () => { await vi.advanceTimersByTimeAsync(1) })
    expect(screen.getByText(/This frame hasn't loaded/)).toBeTruthy()
    const link = screen.getByRole("link", { name: "Open the frame in a new tab" })
    expect(link.getAttribute("href")).toBe("https://localhost:3081/r/dr-0123/phone.html")
    expect(link.getAttribute("target")).toBe("_blank")
    expect(link.getAttribute("rel")).toContain("noreferrer")
  })

  it("says nothing once the frame has loaded", async () => {
    const iframe = renderFrame()
    fireEvent.load(iframe)
    await act(async () => { await vi.advanceTimersByTimeAsync(FRAME_LOAD_TIMEOUT_MS * 2) })
    expect(screen.queryByText(/hasn't loaded/)).toBeNull()
    expect(screen.queryByText("Loading…")).toBeNull()
  })

  it("drops the message when a slow frame loads after all", async () => {
    const iframe = renderFrame()
    await act(async () => { await vi.advanceTimersByTimeAsync(FRAME_LOAD_TIMEOUT_MS) })
    expect(screen.getByText(/This frame hasn't loaded/)).toBeTruthy()
    fireEvent.load(iframe)
    expect(screen.queryByText(/hasn't loaded/)).toBeNull()
  })

  it("times each revision's address afresh when the same frame changes revision", async () => {
    const { rerender } = render(<DesignFrameView frame={frame} scale={1} interactive controls={controls} />)
    fireEvent.load(screen.getByTitle("Design frame: Phone"))

    const next = { ...frame, url: "/r/dr-4567/phone.html" }
    rerender(<DesignFrameView frame={next} scale={1} interactive controls={controls} />)
    expect(screen.getByText("Loading…")).toBeTruthy()
    await act(async () => { await vi.advanceTimersByTimeAsync(FRAME_LOAD_TIMEOUT_MS) })
    expect(screen.getByRole("link", { name: "Open the frame in a new tab" }).getAttribute("href")).toBe("https://localhost:3081/r/dr-4567/phone.html")

    // Back to the first address, which loaded before: a new request, timed afresh.
    rerender(<DesignFrameView frame={frame} scale={1} interactive controls={controls} />)
    expect(screen.queryByText(/hasn't loaded/)).toBeNull()
    expect(screen.getByText("Loading…")).toBeTruthy()
    await act(async () => { await vi.advanceTimersByTimeAsync(FRAME_LOAD_TIMEOUT_MS) })
    expect(screen.getByRole("link", { name: "Open the frame in a new tab" }).getAttribute("href")).toBe("https://localhost:3081/r/dr-0123/phone.html")
  })
})
