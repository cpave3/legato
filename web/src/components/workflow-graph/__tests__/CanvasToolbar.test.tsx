import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { ReactFlowProvider } from "@xyflow/react"
import { afterEach, expect, it, vi } from "vitest"
import { CanvasToolbar, type CanvasToolbarProps } from "../CanvasToolbar"

// The toolbar shared by the step graph and the workflows map.

afterEach(cleanup)

function draw(props: Partial<CanvasToolbarProps> = {}) {
  const onFit = vi.fn()
  render(<ReactFlowProvider><CanvasToolbar top={false} zoom={0.756} onFit={onFit} {...props} /></ReactFlowProvider>)
  return { onFit }
}

it("shows the zoom, fits, and holds the page's tools", () => {
  const { onFit } = draw({ tools: <button type="button">Panels</button> })
  const toolbar = screen.getByRole("toolbar", { name: "View" })
  expect(toolbar.textContent).toContain("76%")
  expect(screen.getByRole("button", { name: "Zoom in" })).toBeTruthy()
  expect(screen.getByRole("button", { name: "Zoom out" })).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: "Fit the whole flow" }))
  expect(onFit).toHaveBeenCalled()
  expect(screen.getByRole("button", { name: "Panels" })).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Where it is" })).toBeNull()
})

it("centres on where a run is when asked to, and sits at the top on a phone", () => {
  const onWhere = vi.fn()
  draw({ onWhere, top: true })
  fireEvent.click(screen.getByRole("button", { name: "Where it is" }))
  expect(onWhere).toHaveBeenCalled()
  expect(screen.getByRole("toolbar").closest(".react-flow__panel")!.className).toContain("top")
})
