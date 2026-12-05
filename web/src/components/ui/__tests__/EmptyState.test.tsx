import { cleanup, render, screen } from "@testing-library/react"
import { Inbox } from "lucide-react"
import { afterEach, describe, expect, it } from "vitest"

import { Button } from "../Button"
import { EmptyState } from "../EmptyState"

// An empty list names its state, gives at most one fact and offers at most
// one action (DESIGN.md § Voice & Content Strategy).

describe("EmptyState", () => {
  afterEach(cleanup)

  it("names the state in a heading, with its fact under it", () => {
    const { container } = render(<EmptyState icon={Inbox} title="No runs yet" fact="Runs start from a workflow's page." />)

    expect(screen.getByRole("heading", { name: "No runs yet" })).toBeTruthy()
    expect(screen.getByText("Runs start from a workflow's page.")).toBeTruthy()
    expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true")
    expect(screen.queryByRole("button")).toBeNull()
  })

  it("offers its one action when given one", () => {
    render(<EmptyState title="No cards" action={<Button>New card</Button>} />)

    expect(screen.getByRole("heading", { name: "No cards" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "New card" })).toBeTruthy()
  })

  it("centres itself in the space it is given", () => {
    render(<EmptyState title="Nothing to review" />)

    const classes = screen.getByRole("heading", { name: "Nothing to review" }).parentElement!.className.split(" ")
    for (const name of ["flex-1", "items-center", "justify-center", "text-center"]) expect(classes).toContain(name)
  })
})
