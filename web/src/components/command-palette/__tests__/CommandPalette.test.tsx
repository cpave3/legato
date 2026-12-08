import "@testing-library/jest-dom/vitest"
import { useState } from "react"
import { describe, expect, it, vi, beforeEach } from "vitest"
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom"
import { AgentSelectionProvider, useAgentSelection } from "../../../hooks/useAgentSelection"
import { ServerProvider } from "../../ServerProvider"
import type { AgentInfo } from "../../../lib/agentWire"
import { createQueryClient, queryKeys } from "../../../lib/query"
import type { PaletteProvider } from "../../../lib/commandPalette/types"
import { CommandPalette } from "../CommandPalette"
import { useCommandPaletteShortcut } from "../useCommandPaletteShortcut"

function makeAgent(overrides: Partial<AgentInfo> & { task_id: string }): AgentInfo {
  return {
    id: 1,
    task_title: "Default title",
    tmux_session: `legato-${overrides.task_id}`,
    command: "legato",
    agent_kind: "claude-code",
    status: "running",
    activity: "working",
    glance: "working",
    started_at: "2026-12-08T00:00:00Z",
    working_seconds: 240,
    waiting_seconds: 0,
    error_seconds: 0,
    ...overrides,
  }
}

const sampleAgents: AgentInfo[] = [
  makeAgent({
    task_id: "LEG-1023",
    task_title: "Command palette: press / anywhere",
    agent_kind: "antigravity",
    glance: "needs_you",
    activity: "waiting",
    stage: "planning",
    clone: { repo: "cpave3/legato", branch: "legato/LEG-1023-command-palette" },
  }),
  makeAgent({
    task_id: "LEG-959_reviewer",
    card_task_id: "LEG-959",
    slot: "reviewer",
    task_title: "Antigravity in the native panel",
    agent_kind: "claude-code",
    glance: "needs_you",
    activity: "waiting",
    stage: "reviewing",
    clone: { repo: "cpave3/legato", branch: "legato/LEG-959-badge" },
    workflow_run_id: "wr-884c2a190b12",
  }),
  makeAgent({
    task_id: "AUT-412",
    task_title: "Retry Stripe invoice webhooks",
    agent_kind: "codex",
    glance: "working",
    stage: "implementing",
    clone: { repo: "autopilot-dev/autopilot", branch: "legato/AUT-412-stripe" },
  }),
]

function LocationProbe() {
  const location = useLocation()
  const { selectedAgentId } = useAgentSelection()
  return (
    <div>
      <span data-testid="loc">{location.pathname + location.search}</span>
      <span data-testid="selected-agent">{selectedAgentId ?? "none"}</span>
    </div>
  )
}

function Harness({
  initialPath = "/board",
  initialOpen = false,
  providers,
  client = createQueryClient(),
}: {
  initialPath?: string
  initialOpen?: boolean
  providers?: PaletteProvider[]
  client?: ReturnType<typeof createQueryClient>
}) {
  const [open, setOpen] = useState(initialOpen)
  useCommandPaletteShortcut(open, () => setOpen(true))
  return (
    <ServerProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[initialPath]}>
          <AgentSelectionProvider>
            <button type="button" onClick={() => setOpen(true)}>Open palette</button>
            <input type="text" aria-label="Chat composer" />
            <div className="xterm"><div data-testid="xterm-inner" tabIndex={0} /></div>
            <Routes>
              <Route path="*" element={<LocationProbe />} />
            </Routes>
            {open && <CommandPalette onClose={() => setOpen(false)} providers={providers} />}
          </AgentSelectionProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </ServerProvider>
  )
}

describe("CommandPalette", () => {
  beforeEach(() => {
    localStorage.clear()
    vi.restoreAllMocks()
  })

  it("does not fetch /api/agents while closed, opens on /, filters live, and navigates on Enter", async () => {
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify(sampleAgents), { status: 200 }))
    vi.stubGlobal("fetch", fetchSpy)

    render(<Harness initialPath="/board" />)
    expect(fetchSpy).not.toHaveBeenCalled()

    // Pressing / opens the palette and fetches agents once
    fireEvent.keyDown(document.body, { key: "/" })
    const combobox = await screen.findByRole("combobox", { name: "Search agents" })
    expect(combobox).toHaveFocus()
    await waitFor(() => expect(screen.getByRole("listbox")).toBeTruthy())
    expect(fetchSpy).toHaveBeenCalledTimes(1)

    // Typing "grav" filters to matching agents and highlights text
    fireEvent.change(combobox, { target: { value: "grav" } })
    const options = screen.getAllByRole("option")
    expect(options).toHaveLength(2)
    expect(options[0]).toHaveAttribute("aria-selected", "true")
    expect(combobox.getAttribute("aria-activedescendant")).toBe(options[0].id)

    // ArrowDown moves selection, Enter opens the second hit
    fireEvent.keyDown(window, { key: "ArrowDown" })
    expect(options[1]).toHaveAttribute("aria-selected", "true")
    expect(combobox.getAttribute("aria-activedescendant")).toBe(options[1].id)

    fireEvent.keyDown(window, { key: "Enter" })
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull())
    expect(screen.getByTestId("loc").textContent).toBe("/agents?task=LEG-1023")
  })

  it("ignores / in text inputs and terminals, and restores focus on Escape", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(sampleAgents), { status: 200 })))
    render(<Harness />)

    const composer = screen.getByRole("textbox", { name: "Chat composer" })
    composer.focus()
    fireEvent.keyDown(composer, { key: "/" })
    expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull()

    const term = screen.getByTestId("xterm-inner")
    term.focus()
    fireEvent.keyDown(term, { key: "/" })
    expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull()

    const trigger = screen.getByRole("button", { name: "Open palette" })
    trigger.focus()
    fireEvent.click(trigger)
    expect(await screen.findByRole("dialog", { name: "Command palette" })).toBeTruthy()

    fireEvent.keyDown(document, { key: "Escape" })
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull())
    expect(trigger).toHaveFocus()
  })

  it("selects the agent directly without URL redirect when already on /agents", async () => {
    const client = createQueryClient()
    client.setQueryData(queryKeys.agents(""), sampleAgents)
    render(<Harness initialPath="/agents" initialOpen client={client} />)

    const combobox = screen.getByRole("combobox", { name: "Search agents" })
    fireEvent.change(combobox, { target: { value: "AUT-412" } })
    fireEvent.keyDown(window, { key: "Enter" })

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Command palette" })).toBeNull())
    expect(screen.getByTestId("selected-agent").textContent).toBe("AUT-412")
    expect(screen.getByTestId("loc").textContent).toBe("/agents")
  })

  it("shows empty state with Clear search when nothing matches", async () => {
    const client = createQueryClient()
    client.setQueryData(queryKeys.agents(""), sampleAgents)
    render(<Harness initialOpen client={client} />)

    const combobox = screen.getByRole("combobox", { name: "Search agents" })
    fireEvent.change(combobox, { target: { value: "billing-v3" } })
    expect(screen.getByText(/No agents match “billing-v3”/)).toBeTruthy()

    fireEvent.click(within(screen.getByRole("listbox")).getByRole("button", { name: "Clear search" }))
    expect(combobox).toHaveValue("")
    expect(screen.getAllByRole("option")).toHaveLength(3)
  })

  it("shows an error notice with Retry when /api/agents fails", async () => {
    const fetchSpy = vi.fn()
      .mockResolvedValueOnce(new Response("server unreachable", { status: 503 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(sampleAgents), { status: 200 }))
    vi.stubGlobal("fetch", fetchSpy)

    render(<Harness initialOpen />)
    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toContain("Could not load agents")

    fireEvent.click(screen.getByRole("button", { name: "Retry" }))
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(3))
  })

  it("does not hijack Enter when a button inside the palette has focus", () => {
    const client = createQueryClient()
    client.setQueryData(queryKeys.agents(""), sampleAgents)
    render(<Harness initialPath="/board" initialOpen client={client} />)

    const combobox = screen.getByRole("combobox", { name: "Search agents" })
    fireEvent.change(combobox, { target: { value: "grav" } })
    const clearBtn = screen.getByRole("button", { name: "Clear search" })
    clearBtn.focus()
    const event = new KeyboardEvent("keydown", { key: "Enter", cancelable: true, bubbles: true })
    clearBtn.dispatchEvent(event)

    expect(event.defaultPrevented).toBe(false)
    expect(screen.getByRole("dialog", { name: "Command palette" })).toBeTruthy()
    expect(screen.getByTestId("loc").textContent).toBe("/board")
  })

  it("supports pluggable providers alongside the built-in agents provider", () => {
    const client = createQueryClient()
    client.setQueryData(queryKeys.agents(""), sampleAgents)
    const runExtra = vi.fn()
    const extraProvider: PaletteProvider = {
      id: "custom",
      label: "Custom",
      search: (q) => q === "custom" ? [{
        id: "custom",
        label: "Custom",
        items: [{
          id: "c-1",
          providerId: "custom",
          score: 100,
          matches: [],
          primaryAction: { id: "run", label: "Run custom", run: runExtra },
        }],
      }] : [],
    }

    render(<Harness initialOpen client={client} providers={[extraProvider]} />)
    const combobox = screen.getByRole("combobox", { name: "Search agents" })
    fireEvent.change(combobox, { target: { value: "custom" } })
    fireEvent.keyDown(window, { key: "Enter" })
    expect(runExtra).toHaveBeenCalledTimes(1)
  })
})
