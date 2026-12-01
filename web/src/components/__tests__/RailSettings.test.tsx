import { describe, it, expect, vi, afterEach, beforeEach } from "vitest"
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ConfigSetting } from "../../lib/configSettings"

const mockSet = vi.fn()
vi.mock("../../lib/configSettings", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/configSettings")>()),
  setConfigSetting: (...a: unknown[]) => mockSet(...a),
}))

import { RailSettings } from "../settings/RailSettings"
import { readAutoOpen, resetAutoOpenMemory } from "../../lib/railAutoOpen"

const groups = ["actions", "questions", "approvals", "agents", "workflows", "plans", "review", "merge", "legato"]
function settings(overrides: Record<string, Partial<ConfigSetting>> = {}): ConfigSetting[] {
  return groups.map((group) => ({
    key: `web.rail.${group}`, title: `Rail: ${group}`, kind: "bool", class: "change", mode: "live",
    value: true, source: "default", pinned: false,
    ...overrides[group],
  }))
}

function wrap(node: React.ReactNode) {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{node}</QueryClientProvider>)
}

describe("RailSettings", () => {
  afterEach(() => cleanup())
  beforeEach(() => {
    window.localStorage.clear()
    resetAutoOpenMemory()
    mockSet.mockReset()
    mockSet.mockResolvedValue({})
  })

  it("shows a switch for each kind of item, with its default, under who it comes from", () => {
    wrap(<RailSettings baseUrl="http://legato" settings={settings()} />)

    const agents = screen.getByRole("group", { name: "From agents" })
    const legato = screen.getByRole("group", { name: "From Legato" })
    for (const name of ["Actions", "Questions"]) {
      expect(within(agents).getByRole("button", { name }).getAttribute("aria-pressed")).toBe("true")
    }
    expect(within(legato).getByRole("button", { name: "Approvals" }).getAttribute("aria-pressed")).toBe("true")
    expect(within(legato).getByRole("button", { name: "Ready for review" }).getAttribute("aria-pressed")).toBe("true")
    expect(within(legato).getByRole("button", { name: "Merge blockers" }).getAttribute("aria-pressed")).toBe("true")
    // Finished work and the like are FYI: the rail never shows them.
    expect(screen.queryByRole("button", { name: "Finished work" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Anything else" })).toBeNull()
    expect(screen.getByText(/Mission Control and the list of every item still have it/)).toBeTruthy()
  })

  it("saves a change", async () => {
    wrap(<RailSettings baseUrl="http://legato" settings={settings()} />)

    fireEvent.click(screen.getByRole("button", { name: "Merge blockers" }))
    await waitFor(() => expect(mockSet).toHaveBeenCalledWith("http://legato", "web.rail.merge", false))
    fireEvent.click(screen.getByRole("button", { name: "Questions" }))
    await waitFor(() => expect(mockSet).toHaveBeenCalledWith("http://legato", "web.rail.questions", false))
  })

  it("leaves a switch config.yaml sets alone", () => {
    wrap(<RailSettings baseUrl="http://legato" settings={settings({ plans: { pinned: true, source: "config.yaml", value: false } })} />)

    expect((screen.getByRole("button", { name: "Plans" }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByLabelText("Pinned by config.yaml")).toBeTruthy()
    expect(screen.queryByText(/edit the file/)).toBeNull()
  })

  it("sets how long the sheet stays away on a phone once closed", async () => {
    const snooze: ConfigSetting = {
      key: "web.rail.snooze", title: "After you close it on a phone", kind: "duration", class: "change", mode: "live",
      value: "", default_label: "30m", source: "default", pinned: false,
      help: "How long the needs-you sheet stays closed before it opens by itself again.",
    }
    wrap(<RailSettings baseUrl="http://legato" settings={[...settings(), snooze]} />)

    const phone = screen.getByRole("group", { name: "On a phone" })
    const field = within(phone).getByRole("textbox", { name: "After you close it on a phone" }) as HTMLInputElement
    expect(field.placeholder).toBe("30m")
    fireEvent.change(field, { target: { value: "1h" } })
    fireEvent.click(within(phone).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(mockSet).toHaveBeenCalledWith("http://legato", "web.rail.snooze", "1h"))
  })

  it("keeps when the phone's sheet opens by itself in this browser, not on the server", () => {
    wrap(<RailSettings baseUrl="http://legato" settings={settings()} />)

    const phone = screen.getByRole("group", { name: "On a phone" })
    expect(within(phone).getByText(/this device only/i)).toBeTruthy()
    const inView = within(phone).getByRole("button", { name: "For the agent in view" })
    const rest = within(phone).getByRole("button", { name: "For items that don't hold work" })
    expect(inView.getAttribute("aria-pressed")).toBe("true")
    expect(rest.getAttribute("aria-pressed")).toBe("true")

    fireEvent.click(inView)
    expect(inView.getAttribute("aria-pressed")).toBe("false")
    fireEvent.click(rest)
    expect(readAutoOpen("http://legato")).toEqual({ agentInView: false, everything: false })
    expect(mockSet).not.toHaveBeenCalled()
  })
})
