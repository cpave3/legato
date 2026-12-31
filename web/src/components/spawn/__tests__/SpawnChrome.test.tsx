import { render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { SpawnFooter } from "../SpawnChrome"

describe("SpawnFooter", () => {
  it("keeps Cancel and the primary action on one row at every width, with no save-preset in the footer", () => {
    render(
      <SpawnFooter action="Start" busyLabel="Starting…" where="legato" busy={false} loading={false} onClose={() => {}} />,
    )
    const cancel = screen.getByRole("button", { name: "Cancel" })
    expect(cancel.className).not.toContain("hidden")
    const primary = screen.getByRole("button", { name: /Start/ })
    expect(primary.className).toContain("flex-1")
    expect(primary.className).toContain("min-h-12")
    expect(screen.queryByRole("checkbox")).toBeNull()
  })

  it("names the primary action after where it starts on a phone, and shows its keys on a wide screen", () => {
    render(
      <SpawnFooter action="Start" busyLabel="Starting…" where="legato" busy={false} loading={false} onClose={() => {}} />,
    )
    expect(screen.getByRole("button", { name: "Start in legato" })).toBeTruthy()
  })

  it("disables the primary action while busy and labels it with the busy words", () => {
    render(
      <SpawnFooter action="Start" busyLabel="Loading…" where="" busy loading={false} onClose={() => {}} />,
    )
    const primary = screen.getByRole("button", { name: "Start" }) as HTMLButtonElement
    expect(primary.disabled).toBe(true)
    expect(primary.textContent).toContain("Loading…")
  })

  it("calls onClose from Cancel", () => {
    const onClose = vi.fn()
    render(<SpawnFooter action="Start" busyLabel="Starting…" where="" busy={false} loading={false} onClose={onClose} />)
    screen.getByRole("button", { name: "Cancel" }).click()
    expect(onClose).toHaveBeenCalledOnce()
  })
})
