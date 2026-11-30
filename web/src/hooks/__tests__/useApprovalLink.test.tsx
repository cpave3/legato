import { cleanup, render, screen } from "@testing-library/react"
import { MemoryRouter, useLocation } from "react-router-dom"
import { afterEach, beforeEach, expect, it } from "vitest"
import { useApprovalLink } from "../useApprovalLink"
import { getRailStateForTests, resetRailState } from "../../lib/railState"

function Page() {
  useApprovalLink()
  const { pathname, search } = useLocation()
  return <p data-testid="where">{pathname + search}</p>
}

const at = (entry: string) => {
  render(<MemoryRouter initialEntries={[entry]}><Page /></MemoryRouter>)
  return [screen.getByTestId("where").textContent, getRailStateForTests().wanted]
}

beforeEach(resetRailState)
afterEach(cleanup)

it.each(["/mission", "/board", "/attention?view=all"])("shows the approval an address names, and drops it: %s", (path) => {
  expect(at(`${path}${path.includes("?") ? "&" : "?"}approval=ap-1`)).toEqual([path, "ap-1"])
})

// The redirect to Mission Control would close the phone's sheet again.
it("leaves the bare Attention address to lead on with it", () => {
  expect(at("/attention?approval=ap-1")).toEqual(["/attention?approval=ap-1", null])
})
