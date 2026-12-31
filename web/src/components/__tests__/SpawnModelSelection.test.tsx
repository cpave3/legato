import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import type { SpawnAgentRequest } from "../../lib/spawnRequest"
import { SpawnAgentDialog } from "../SpawnAgentDialog"
import { SpawnEphemeralModal } from "../SpawnEphemeralModal"
import { TaskAgentAction } from "../board/TaskAgentAction"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useAgentSelection", () => ({ useAgentSelection: () => ({ setSelectedAgentId: vi.fn() }) }))
vi.mock("../../hooks/useRunningAgent", () => ({ useRunningAgent: () => ({ agent: null, agents: [], loading: false }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))
vi.mock("../../hooks/useSettings", () => ({
  useSettings: () => ({
    data: { working_dir: "/default", sandbox_enabled: false, sandbox_docker_enabled: false, fresh_clones_enabled: false, repositories: [] },
  }),
}))
vi.mock("../../lib/api", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/api")>(), apiFetch }))

const adaptersWithModels = {
  adapters: ["antigravity", "chimera", "claude-code", "codex"],
  default: "chimera",
  accounts: [],
  models: {
    chimera: {
      adapter: "chimera",
      supports_selection: true,
      supports_enumeration: true,
      allows_custom: true,
      provider_qualified: true,
      default_model: "default-prov/fast",
      models: [
        { id: "default-prov/fast", label: "Fast", provider: "default-prov", is_default: true },
        { id: "local-prov/My Model With Spaces", label: "Local Spaced", provider: "local-prov" },
      ],
      note: "Models are provider-qualified (<provider>/<model>).",
    },
    "claude-code": {
      adapter: "claude-code",
      supports_selection: true,
      supports_enumeration: false,
      allows_custom: true,
      provider_qualified: false,
      models: [],
      note: "Claude Code does not list models ahead of launch.",
    },
    codex: {
      adapter: "codex",
      supports_selection: true,
      supports_enumeration: true,
      allows_custom: true,
      provider_qualified: false,
      default_model: "gpt-5.4",
      models: [{ id: "gpt-5.4", label: "GPT-5.4", provider: "openai", is_default: true }],
      untrusted_providers: ["project_only"],
      note: "Project provider(s) project_only in .codex/config.toml are unavailable until this workspace is trusted.",
    },
    antigravity: {
      adapter: "antigravity",
      supports_selection: true,
      supports_enumeration: true,
      allows_custom: false,
      provider_qualified: false,
      models: [
        { id: "gemini-4-neon-high", label: "Gemini Neon (High)", provider: "google" },
        { id: "gemini-4-carbon-low", label: "Gemini Carbon (Low)", provider: "google" },
      ],
    },
    shell: {
      adapter: "shell",
      supports_selection: false,
      supports_enumeration: false,
      allows_custom: false,
      provider_qualified: false,
      models: [],
      note: "Shell sessions do not use a model.",
    },
  },
}

const presets = {
  presets: [{ name: "legato", path: "/home/me/Projects/legato", display: "~/Projects/legato", saved: true }],
  default: { path: "/home/me/Projects/legato", display: "~/Projects/legato" },
}

function json(body: unknown, status = 200) {
  return Promise.resolve(new Response(JSON.stringify(body), { status }))
}

let posts: { path: string; body: Record<string, unknown> }[] = []

function serve(postOverride?: (path: string, body: Record<string, unknown>) => Promise<Response>) {
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    const cleanPath = path.split("?")[0]
    const method = init?.method ?? "GET"
    if (method === "POST") {
      const parsed = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>
      posts.push({ path: cleanPath, body: parsed })
      if (postOverride) return postOverride(cleanPath, parsed)
      return json({ status: "ok", task_id: "T-1", created: true }, 201)
    }
    if (cleanPath === "/api/adapters") return json(adaptersWithModels)
    if (cleanPath === "/api/directories/presets") return json(presets)
    if (cleanPath === "/api/job-clones") return json({ clones: [] })
    if (cleanPath === "/api/resources") return json({ resources: [] })
    if (cleanPath === "/api/macros") return json({ macros: [] })
    if (cleanPath === "/api/engrams") return json({ enabled: false, engrams: [] })
    if (cleanPath === "/api/managed-hooks") return json({ hooks: [] })
    return json({})
  })
}

describe("Launch model selection across SpawnAgentDialog, SpawnEphemeralModal, and TaskAgentAction", () => {
  beforeEach(() => {
    posts = []
    apiFetch.mockReset()
    serve()
  })
  afterEach(cleanup)

  it("drives choices from adapter capabilities, clears stale choices when switching agents, and handles shell clearly", async () => {
    const submitted: SpawnAgentRequest[] = []
    render(
      <QueryClientProvider client={createQueryClient()}>
        <SpawnAgentDialog
          open
          onClose={() => {}}
          name="Start agent"
          description="Start an agent"
          action="Start"
          acting="Starting…"
          onSubmit={async (req) => { submitted.push(req) }}
        />
      </QueryClientProvider>,
    )

    // Default adapter is chimera: select shows provider-qualified options including spaces.
    const select = await screen.findByRole("combobox", { name: "Model" }) as HTMLSelectElement
    fireEvent.change(select, { target: { value: "local-prov/My Model With Spaces" } })
    expect(select.value).toBe("local-prov/My Model With Spaces")

    // Switch to Antigravity (enumerated, no custom): stale Chimera choice is cleared.
    fireEvent.click(screen.getByRole("radio", { name: "Antigravity" }))
    await waitFor(() => expect((screen.getByRole("combobox", { name: "Model" }) as HTMLSelectElement).value).toBe(""))
    expect(screen.queryByRole("option", { name: "Custom model…" })).toBeNull()
    fireEvent.change(screen.getByRole("combobox", { name: "Model" }), { target: { value: "gemini-4-neon-high" } })

    // Switch to Claude Code (unenumerated, custom input): stale Antigravity choice is cleared.
    fireEvent.click(screen.getByRole("radio", { name: "Claude Code" }))
    const input = await screen.findByRole("textbox", { name: "Model" }) as HTMLInputElement
    expect(input.value).toBe("")
    fireEvent.change(input, { target: { value: "claude-opus-4-7" } })

    // Switch to Shell: shows clear non-selectable note instead of a picker.
    fireEvent.click(screen.getByRole("radio", { name: "Shell" }))
    expect(await screen.findByText("Shell sessions do not use a model.")).toBeTruthy()
    expect(screen.queryByLabelText("Model")).toBeNull()

    // Switch back to Chimera and submit a provider-qualified model with spaces.
    fireEvent.click(screen.getByRole("radio", { name: "Chimera" }))
    const chimeraSelect = await screen.findByRole("combobox", { name: "Model" }) as HTMLSelectElement
    expect(chimeraSelect.value).toBe("")
    fireEvent.change(chimeraSelect, { target: { value: "local-prov/My Model With Spaces" } })
    fireEvent.click(screen.getByRole("button", { name: /^Start/ }))

    await waitFor(() => expect(submitted).toHaveLength(1))
    expect(submitted[0]).toMatchObject({ agentKind: "chimera", model: "local-prov/My Model With Spaces" })
  })

  it("disables model while resuming a saved session and enables it for a new session", async () => {
    const submitted: SpawnAgentRequest[] = []
    render(
      <QueryClientProvider client={createQueryClient()}>
        <SpawnAgentDialog
          open
          onClose={() => {}}
          name="Open task agent"
          description="Resume or start new"
          action="Open agent"
          acting="Opening…"
          resumableAgentKinds={["chimera"]}
          onSubmit={async (req) => { submitted.push(req) }}
        />
      </QueryClientProvider>,
    )

    const disabledSelect = await screen.findByRole("combobox", { name: "Model" }) as HTMLSelectElement
    expect(disabledSelect.disabled).toBe(true)
    expect(disabledSelect.textContent).toContain("Saved session model")

    // Switch to Start new session → model picker enables.
    fireEvent.click(screen.getByRole("radio", { name: /Start new/i }))
    await waitFor(() => expect((screen.getByRole("combobox", { name: "Model" }) as HTMLSelectElement).disabled).toBe(false))
    fireEvent.change(screen.getByRole("combobox", { name: "Model" }), { target: { value: "local-prov/My Model With Spaces" } })
    fireEvent.click(screen.getByRole("button", { name: /^Open agent/ }))

    await waitFor(() => expect(submitted).toHaveLength(1))
    expect(submitted[0]).toMatchObject({ agentKind: "chimera", model: "local-prov/My Model With Spaces", sessionPolicy: "new" })
  })

  it("sends chosen model on SpawnEphemeralModal and shows server rejection errors without closing", async () => {
    const onClose = vi.fn()
    serve(() => Promise.resolve(new Response("invalid model: provider ghost not configured", { status: 400 })))
    render(
      <QueryClientProvider client={createQueryClient()}>
        <SpawnEphemeralModal open onClose={onClose} />
      </QueryClientProvider>,
    )

    const select = await screen.findByRole("combobox", { name: "Model" })
    fireEvent.change(select, { target: { value: "__custom__" } })
    const custom = await screen.findByRole("textbox", { name: "Custom model" })
    fireEvent.change(custom, { target: { value: "ghost/nope" } })
    fireEvent.click(screen.getByRole("button", { name: /^Spawn/ }))

    await waitFor(() => expect(posts).toHaveLength(1))
    expect(posts[0].path).toBe("/api/agents/spawn")
    expect(posts[0].body).toMatchObject({ agent_kind: "chimera", model: "ghost/nope" })
    expect(await screen.findByText(/provider ghost not configured/)).toBeTruthy()
    expect(onClose).not.toHaveBeenCalled()
  })

  it("sends chosen model on TaskAgentAction and omits model when left on default", async () => {
    render(
      <MemoryRouter>
        <QueryClientProvider client={createQueryClient()}>
          <TaskAgentAction taskId="T-1" />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    fireEvent.click(screen.getByRole("button", { name: "Open agent" }))
    const select = await screen.findByRole("combobox", { name: "Model" })
    fireEvent.change(select, { target: { value: "local-prov/My Model With Spaces" } })
    fireEvent.click(screen.getByRole("button", { name: /^Open agent in/ }))

    await waitFor(() => expect(posts).toHaveLength(1))
    expect(posts[0].path).toBe("/api/tasks/T-1/agent")
    expect(posts[0].body).toMatchObject({ agent_kind: "chimera", model: "local-prov/My Model With Spaces" })
  })
})
