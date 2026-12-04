import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { PageErrorBoundary } from "../PageErrorBoundary"

// A page that fails to draw shows its error in the main area, with Try
// again and Reload, instead of taking the window down (LEG-797).

const page = { fails: true }

function Page() {
  if (page.fails) throw new Error("brief.items is undefined")
  return <p>The page</p>
}

function app(resetKey: string) {
  return <>
    <nav>The rail</nav>
    <PageErrorBoundary resetKey={resetKey}><Page /></PageErrorBoundary>
  </>
}

describe("PageErrorBoundary", () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks() })
  beforeEach(() => {
    page.fails = true
    vi.spyOn(console, "error").mockImplementation(() => {})
  })

  it("shows the page's error beside the navigation, which stays", () => {
    render(app("/review"))
    const alert = screen.getByRole("alert")
    expect(alert.textContent).toContain("This page hit an error and couldn't be shown.")
    expect(alert.textContent).toContain("brief.items is undefined")
    expect(within(alert).getByRole("button", { name: "Reload" })).toBeTruthy()
    expect(screen.getByText("The rail")).toBeTruthy()
  })

  it("draws the page again on Try again once it no longer fails", () => {
    render(app("/review"))
    page.fails = false
    fireEvent.click(screen.getByRole("button", { name: "Try again" }))
    expect(screen.getByText("The page")).toBeTruthy()
    expect(screen.queryByRole("alert")).toBeNull()
  })

  it("clears the error when the operator goes to another page", () => {
    const { rerender } = render(app("/review"))
    expect(screen.getByRole("alert")).toBeTruthy()
    page.fails = false
    rerender(app("/board"))
    expect(screen.getByText("The page")).toBeTruthy()
  })
})
