import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { WSMessage } from "../../lib/agentWire"
import { NativeAgentPanel } from "../NativeAgentPanel"

let wsListener: ((msg: WSMessage) => void) | null = null

vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({
    connected: true,
    connectionGeneration: 1,
    send: vi.fn(),
    subscribe: (handler: (msg: WSMessage) => void) => {
      wsListener = handler
      return () => {
        if (wsListener === handler) wsListener = null
      }
    },
  }),
}))

vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ baseUrl: "" }),
}))

function emitNativeEvent(agentId: string, event: Record<string, unknown>) {
  act(() => {
    wsListener?.({
      type: "chimera_event",
      agent_id: agentId,
      content: JSON.stringify(event),
    })
  })
}

const neonSettingsState = {
  model: "google/gemini-4-neon",
  overrides: {},
  defaults: { reasoningEffort: "high" },
  effective: { reasoningEffort: "high" },
  capabilities: {
    schemaVersion: 1,
    modelId: "gemini-4-neon",
    profile: "google",
    source: "legato-acp-bridge/1",
    fingerprint: "gemini-4-neon",
    settings: {
      reasoningEffort: {
        status: "supported",
        type: "enum",
        values: ["low", "medium", "high", "xhigh"],
        default: "high",
      },
    },
  },
}

const readyModels = [
  { ref: "google/gemini-4-neon", isDefault: true },
  { ref: "google/gemini-4-flash", isDefault: false },
]

const readyModes = [
  { name: "default", description: "Default", cycle: false },
  { name: "plan", description: "Plan", cycle: false },
]

describe("NativeAgentPanel catalog refresh and mode updates", () => {
  afterEach(() => {
    wsListener = null
    cleanup()
    vi.restoreAllMocks()
  })

  it("shows model, effort, and mode pickers once session-open events arrive after an empty mount, and applies changes", async () => {
    let opened = false
    const postedBodies: Array<{ path: string; body: Record<string, unknown> }> = []

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const path = String(input)
      if (init?.method === "POST") {
        const body = JSON.parse(String(init.body || "{}")) as Record<string, unknown>
        postedBodies.push({ path, body })
        if (path.endsWith("/chimera/model")) {
          const nextModel = (body.model as string | undefined) ?? (body.expectedModel as string)
          const nextEffort = (body.settings as { reasoningEffort?: string } | undefined)?.reasoningEffort ?? "high"
          const nextState = {
            ...neonSettingsState,
            model: nextModel,
            defaults: { reasoningEffort: nextEffort },
            effective: { reasoningEffort: nextEffort },
          }
          return new Response(JSON.stringify({ to: nextModel, settingsState: nextState }), { status: 200 })
        }
        return new Response(null, { status: 204 })
      }
      if (path.includes("/chimera/snapshot")) {
        return new Response(JSON.stringify({
          id: "task-1",
          status: "idle",
          mode: opened ? "default" : "",
          model: opened ? {
            providerId: "google",
            modelId: "gemini-4-neon",
            settings: { reasoningEffort: "high" },
            settingsDefaults: { reasoningEffort: "high" },
            capabilities: neonSettingsState.capabilities,
          } : { providerId: "google", modelId: "" },
          messages: [],
          toolCalls: [],
        }), { status: 200 })
      }
      if (path.endsWith("/chimera/models")) {
        return new Response(JSON.stringify(opened ? readyModels : []), { status: 200 })
      }
      if (path.endsWith("/chimera/modes")) {
        return new Response(JSON.stringify(opened ? readyModes : []), { status: 200 })
      }
      if (path.endsWith("/api/macros")) {
        return new Response(JSON.stringify({ macros: [] }), { status: 200 })
      }
      return new Response("[]", { status: 200 })
    })

    render(<NativeAgentPanel agentId="task-1" agentKind="antigravity" />)
    await screen.findByText("Session ready — send a message to start")

    // Initially the session has not opened yet: neither picker is shown.
    expect(screen.queryByTitle("Change model")).toBeNull()
    expect(screen.queryByTitle("Change mode")).toBeNull()

    // Now session/new completes on the bridge and announces mode, model, and settings.
    opened = true
    emitNativeEvent("task-1", { eventId: "e-1", type: "mode_changed", mode: "default" })
    emitNativeEvent("task-1", { eventId: "e-2", type: "model_changed", to: "google/gemini-4-neon" })
    emitNativeEvent("task-1", { eventId: "e-3", type: "model_settings_changed", settingsState: neonSettingsState })

    // Both pickers appear automatically without remounting or reloading.
    const modelButton = await screen.findByTitle("Change model")
    const modeButton = await screen.findByTitle("Change mode")
    expect(modelButton.textContent).toContain("gemini-4-neon")
    expect(modelButton.textContent).toContain("high")
    expect(modeButton.textContent).toContain("default")

    // Open model menu: verify models and effort levels are listed and apply immediately.
    fireEvent.click(modelButton)
    expect(await screen.findByRole("menuitemradio", { name: /google\/gemini-4-neon/ })).not.toBeNull()
    const flashOption = screen.getByRole("menuitemradio", { name: /google\/gemini-4-flash/ })
    expect(screen.getByRole("menuitemradio", { name: "xhigh" })).not.toBeNull()

    fireEvent.click(flashOption)
    await waitFor(() => {
      expect(postedBodies).toContainEqual({
        path: "/api/agents/task-1/chimera/model",
        body: { model: "google/gemini-4-flash", expectedModel: "google/gemini-4-neon" },
      })
    })
    await waitFor(() => {
      expect(screen.getByTitle("Change model").textContent).toContain("gemini-4-flash")
    })

    // Reopen and pick effort level xhigh.
    fireEvent.click(screen.getByTitle("Change model"))
    fireEvent.click(await screen.findByRole("menuitemradio", { name: "xhigh" }))
    await waitFor(() => {
      expect(postedBodies).toContainEqual({
        path: "/api/agents/task-1/chimera/model",
        body: { expectedModel: "google/gemini-4-flash", settings: { reasoningEffort: "xhigh" } },
      })
    })
    await waitFor(() => {
      expect(screen.getByTitle("Change model").textContent).toContain("xhigh")
    })
  })

  it("refreshes models, modes, and empty commands on resync when events were missed", async () => {
    let opened = false
    let commandsRequests = 0

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const path = String(input)
      if (path.includes("/chimera/snapshot")) {
        return new Response(JSON.stringify({
          id: "task-1",
          status: "idle",
          mode: opened ? "plan" : "",
          model: opened ? {
            providerId: "google",
            modelId: "gemini-4-neon",
            settings: { reasoningEffort: "high" },
            settingsDefaults: { reasoningEffort: "high" },
            capabilities: neonSettingsState.capabilities,
          } : { providerId: "google", modelId: "" },
          messages: [],
          toolCalls: [],
        }), { status: 200 })
      }
      if (path.endsWith("/chimera/models")) {
        return new Response(JSON.stringify(opened ? readyModels : []), { status: 200 })
      }
      if (path.endsWith("/chimera/modes")) {
        return new Response(JSON.stringify(opened ? readyModes : []), { status: 200 })
      }
      if (path.endsWith("/chimera/commands")) {
        commandsRequests++
        return new Response(JSON.stringify(opened ? [{ name: "compact", description: "Compact", body: "", path: "", source: "antigravity" }] : []), { status: 200 })
      }
      if (path.endsWith("/api/macros")) {
        return new Response(JSON.stringify({ macros: [] }), { status: 200 })
      }
      return new Response("[]", { status: 200 })
    })

    render(<NativeAgentPanel agentId="task-1" agentKind="antigravity" />)
    await screen.findByText("Session ready — send a message to start")
    expect(screen.queryByTitle("Change model")).toBeNull()
    expect(screen.queryByTitle("Change mode")).toBeNull()

    // Session finishes without delivering events; a resync catches up.
    opened = true
    act(() => {
      wsListener?.({ type: "chimera_sync_required", agent_id: "task-1" })
    })

    await screen.findByTitle("Change model")
    const modeButton = await screen.findByTitle("Change mode")
    expect(modeButton.textContent).toContain("plan")
    await waitFor(() => expect(commandsRequests).toBeGreaterThanOrEqual(2))
  })

  it("keeps mode_changed that arrived while a snapshot was in flight", async () => {
    let resolveSnapshot!: (resp: Response) => void
    let snapshotCalls = 0

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const path = String(input)
      if (path.includes("/chimera/snapshot")) {
        snapshotCalls++
        if (snapshotCalls === 1) {
          return new Promise<Response>((resolve) => { resolveSnapshot = resolve })
        }
        return new Response(JSON.stringify({ id: "task-1", status: "idle", mode: "plan", messages: [], toolCalls: [] }), { status: 200 })
      }
      if (path.endsWith("/chimera/modes")) {
        return new Response(JSON.stringify(readyModes), { status: 200 })
      }
      if (path.endsWith("/api/macros")) {
        return new Response(JSON.stringify({ macros: [] }), { status: 200 })
      }
      return new Response("[]", { status: 200 })
    })

    render(<NativeAgentPanel agentId="task-1" agentKind="antigravity" />)
    await waitFor(() => expect(snapshotCalls).toBe(1))

    // mode_changed arrives while the initial snapshot (which still had mode: "") is in flight.
    emitNativeEvent("task-1", { eventId: "e-mode", type: "mode_changed", mode: "plan" })

    act(() => {
      resolveSnapshot(new Response(JSON.stringify({ id: "task-1", status: "idle", mode: "", messages: [], toolCalls: [] }), { status: 200 }))
    })

    const modeButton = await screen.findByTitle("Change mode")
    expect(modeButton.textContent).toContain("plan")
  })
})
