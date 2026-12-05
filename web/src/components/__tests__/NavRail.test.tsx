import "@testing-library/jest-dom/vitest"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { MemoryRouter } from "react-router-dom"
import { expect, it, vi } from "vitest"
import { NavRail } from "../NavRail"
import { navSections } from "../../lib/navSections"

vi.mock("../../hooks/useServerTint", () => ({ useServerTint: () => "", useServerVersion: () => "" }))

it("exposes server disclosure and current choice, dismisses by keyboard and restores focus", async () => {
  const user = userEvent.setup()
  const onSwitch = vi.fn()
  render(<MemoryRouter><NavRail sections={navSections()} connected servers={[{ name: "Worker", url: "https://worker.test" }]} activeServerName="Local" baseUrl="" onSwitchServer={onSwitch} /></MemoryRouter>)
  const trigger = screen.getByRole("button", { name: "Server: Local" })
  expect(trigger).toHaveAttribute("aria-expanded", "false")
  trigger.focus()
  await user.keyboard("{Enter}")
  expect(trigger).toHaveAttribute("aria-expanded", "true")
  const current = screen.getByRole("button", { name: "Local" })
  expect(current).toHaveAttribute("aria-current", "true")
  expect(current).toHaveFocus()
  await user.keyboard("{Escape}")
  expect(screen.queryByRole("button", { name: "Worker" })).not.toBeInTheDocument()
  expect(trigger).toHaveFocus()
  await user.keyboard("{Enter}{Tab}{Enter}")
  expect(onSwitch).toHaveBeenCalledWith("https://worker.test")
  expect(trigger).toHaveFocus()
  await user.keyboard("{Enter}{Shift>}{Tab}{/Shift}{Shift>}{Tab}{/Shift}")
  expect(trigger).toHaveAttribute("aria-expanded", "false")
})

it("announces connection changes separately from Mission", () => {
  const view = (connected: boolean) => <MemoryRouter><NavRail sections={navSections({ mission: { min: 4, max: 4 } })} connected={connected} servers={[]} activeServerName="Local" baseUrl="" onSwitchServer={() => {}} /></MemoryRouter>
  const { rerender } = render(view(false))
  expect(screen.getByRole("status", { name: "Connection" })).toHaveTextContent("Offline")
  expect(screen.getByRole("link", { name: "Mission: 4 need you" })).toBeInTheDocument()
  rerender(view(true))
  expect(screen.getByRole("status", { name: "Connection" })).toHaveTextContent("Synced")
})

it("links Shipping beside Review", () => {
  render(<MemoryRouter initialEntries={["/shipping"]}><NavRail sections={navSections()} connected servers={[]} activeServerName="Local" baseUrl="" onSwitchServer={() => {}} /></MemoryRouter>)
  const shipping = screen.getByRole("link", { name: "Shipping" })
  expect(shipping).toHaveAttribute("href", "/shipping")
  expect(shipping).toHaveAttribute("aria-current", "page")
  const names = screen.getAllByRole("link").map(link => link.getAttribute("aria-label") ?? link.textContent)
  expect(names.indexOf("Shipping")).toBe(names.indexOf("Review") + 1)
})

it("links Designs after Plans, with its waiting count", () => {
  render(<MemoryRouter initialEntries={["/designs/dz-1"]}><NavRail sections={navSections({ designs: 2 })} connected servers={[]} activeServerName="Local" baseUrl="" onSwitchServer={() => {}} /></MemoryRouter>)
  const designs = screen.getByRole("link", { name: "Designs: 2 to decide" })
  expect(designs).toHaveAttribute("href", "/designs")
  expect(designs).toHaveAttribute("aria-current", "page")
  const names = screen.getAllByRole("link").map(link => link.getAttribute("aria-label") ?? link.textContent)
  expect(names.indexOf("Designs: 2 to decide")).toBe(names.indexOf("Plans") + 1)
})
