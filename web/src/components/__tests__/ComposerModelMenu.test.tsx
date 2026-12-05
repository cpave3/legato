import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"
import { ComposerModelMenu } from "../ComposerModelMenu"

afterEach(cleanup)

it("says in words which models see images, with no emoji", () => {
  render(<ComposerModelMenu models={[{ ref: "alpha", vision: true, isDefault: false }, { ref: "beta", isDefault: false }]} model="alpha" efforts={[]} onModel={vi.fn()} onEffort={vi.fn()} />)
  fireEvent.click(screen.getByRole("button", { name: /alpha/ }))

  expect(screen.getByRole("menuitemradio", { name: /alpha.*Sees images/ })).toBeTruthy()
  expect(screen.getByRole("menuitemradio", { name: "beta" })).toBeTruthy()
  expect(screen.getByRole("menu").textContent).not.toMatch(/\p{Extended_Pictographic}/u)
})
