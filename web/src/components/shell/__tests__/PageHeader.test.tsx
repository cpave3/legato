import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { createRef } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { PageHeader } from "../PageHeader"

// Every routed page starts with the one PageHeader (DESIGN.md § Layout).

describe("PageHeader", () => {
  afterEach(cleanup)

  it("names the page in its one h1, with the count beside it", () => {
    render(<PageHeader title="Plans" count={4} />)

    const headings = screen.getAllByRole("heading", { level: 1 })
    expect(headings).toHaveLength(1)
    expect(headings[0].textContent).toBe("Plans")
    expect(screen.getByText("4")).toBeTruthy()
  })

  it("says when it last read, beside a labelled Refresh", () => {
    const onRefresh = vi.fn()
    const at = Date.parse("2026-12-05T10:00:00Z")
    render(<PageHeader title="Shipping" updatedAt={at} now={at + 2 * 60_000} onRefresh={onRefresh} />)

    const updated = screen.getByText("Updated 2 min ago")
    // The absolute time is on hover (DESIGN.md § Voice); the tick is not announced.
    expect(updated.getAttribute("title")).toBe(new Date(at).toLocaleString())
    expect(updated.getAttribute("aria-live")).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    expect(onRefresh).toHaveBeenCalledOnce()
  })

  it("holds Refresh while a refresh runs", () => {
    const onRefresh = vi.fn()
    render(<PageHeader title="Shipping" onRefresh={onRefresh} refreshing />)

    const button = screen.getByRole("button", { name: "Refreshing" })
    expect(button.getAttribute("aria-busy")).toBe("true")
    fireEvent.click(button)
    expect(onRefresh).not.toHaveBeenCalled()
  })

  it("hands its Refresh to a page that returns focus there", () => {
    const ref = createRef<HTMLButtonElement>()
    render(<PageHeader title="Remote" onRefresh={() => {}} refreshRef={ref} />)

    expect(ref.current).toBe(screen.getByRole("button", { name: "Refresh" }))
  })

  it("offers no Refresh to a page that does not refresh, and shows its tabs and actions", () => {
    render(<PageHeader title="Reports" tabs={<nav aria-label="Views">Time</nav>} actions={<button type="button">Export</button>} />)

    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull()
    expect(screen.getByRole("navigation", { name: "Views" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "Export" })).toBeTruthy()
  })
})
