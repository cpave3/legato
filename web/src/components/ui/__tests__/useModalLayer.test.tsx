import { useRef } from "react"
import { afterEach, describe, expect, it } from "vitest"
import { cleanup, render, screen } from "@testing-library/react"
import { TAB_BAR_ATTRIBUTE, useModalLayer } from "../useModalLayer"

// A phone's shell: the page, the tab bar along its foot, and a layer over the
// page (LEG-789).
function Sheet({ keepTabBar }: { keepTabBar?: boolean }) {
  const containerRef = useRef<HTMLDivElement>(null)
  useModalLayer({ open: true, onClose: () => {}, containerRef, keepTabBar })
  return <div ref={containerRef}>
    <div data-testid="backdrop" />
    <div role="dialog" aria-modal="true" aria-label="Sheet"><button type="button">Close</button></div>
  </div>
}

function Shell({ keepTabBar }: { keepTabBar?: boolean }) {
  return <div>
    <main><button type="button">On the page</button></main>
    <nav aria-label="Primary navigation" {...{ [TAB_BAR_ATTRIBUTE]: "" }}><a href="/board">Board</a></nav>
    <Sheet keepTabBar={keepTabBar} />
  </div>
}

describe("useModalLayer", () => {
  afterEach(cleanup)

  it("leaves the tab bar live under a sheet that stops above it, and the page inert", () => {
    render(<Shell keepTabBar />)
    const tab = screen.getByRole("link", { name: "Board" })
    expect(tab.closest("[inert]")).toBeNull()
    expect(screen.getByText("On the page").closest("[inert]")).not.toBeNull()
    expect(screen.getByTestId("backdrop").closest("[inert]")).toBeNull()
    // Focus may rest on a tab without the layer pulling it back.
    tab.focus()
    expect(document.activeElement).toBe(tab)
  })

  it("makes the tab bar inert under a layer that covers it", () => {
    render(<Shell />)
    expect(screen.getByRole("link", { name: "Board" }).closest("[inert]")).not.toBeNull()
  })

  it("gives the tab bar back when the sheet closes", () => {
    const { rerender } = render(<Shell keepTabBar />)
    rerender(<div><nav aria-label="Primary navigation" {...{ [TAB_BAR_ATTRIBUTE]: "" }}><a href="/board">Board</a></nav></div>)
    expect(screen.getByRole("link", { name: "Board" }).closest("[inert]")).toBeNull()
  })
})
