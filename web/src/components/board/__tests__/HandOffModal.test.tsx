import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter } from "react-router-dom"
import { HandOffModal } from "../HandOffModal"
import type { BoardCard } from "../../../lib/board-types"

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

const card: BoardCard = {
  id: "T7x2", title: "Fix the flaky login test", priority: "", issue_type: "", status: "Ready", provider: "", has_warning: false,
  agent_active: false, agent_state: "", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
  workspace_id: null, workspace_name: "", workspace_color: "",
}

const repositories = [
  { name: "widget", repo: "acme/widget", primary_dir: "/src/widget" },
  { name: "notes", repo: "", primary_dir: "/src/notes" },
  { name: "gadget", repo: "acme/gadget", primary_dir: "" },
]

let posts: { url: string; body: Record<string, unknown> }[]
let handOffAnswer: Response | null
let reviewPasses: unknown = null
// The advert of vm-1, when a test gives it one; this Legato's skills and
// MCP connections.
let vm1Advert: unknown = null
let skills: { name: string; enabled: boolean; error?: string }[] = []
let mcpConnections: { name: string; enabled: boolean }[] = []
let vm3: Record<string, unknown> | null = null

beforeEach(() => {
  posts = []
  handOffAnswer = null
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const u = String(url)
    if (u.endsWith("/api/settings/workers")) {
      return json({
        workers: [
          { instance_id: "srv-bare", address: "https://vm-2.lan:3080", name: "vm-2", main_name: "workstation", sandbox: false, handoff_version: 2, paired_at: "2026-11-03T09:00:00Z" },
          { instance_id: "srv-vm1", address: "https://vm-1.lan:3080", name: "vm-1", main_name: "workstation", sandbox: true, handoff_version: 2, paired_at: "2026-11-03T09:00:00Z", ...(vm1Advert ? { advert: vm1Advert } : {}) },
          ...(vm3 ? [vm3] : []),
        ],
        instance_id: "srv-main", main_name: "workstation",
      })
    }
    if (u.endsWith("/api/settings/skills")) return json({ dir: "/skills", skills: skills.map((sk) => ({ description: "", path: "", ...sk })) })
    if (u.endsWith("/api/settings/mcp/connections")) return json({ connections: mcpConnections })
    if (u.endsWith("/api/adapters")) return json({ adapters: ["claude-code", "codex", "chimera"], default: "codex" })
    if (u.endsWith("/api/settings/workers/srv-vm1/review-passes") && reviewPasses) return json({ review_passes: reviewPasses })
    if (u.endsWith(`/api/tasks/${card.id}/handoff`) && init?.method === "POST") {
      posts.push({ url: u, body: JSON.parse(String(init.body)) })
      if (handOffAnswer) return handOffAnswer
      return json({ away: { worker_instance_id: "srv-vm1", worker: "vm-1", handoff_id: "ho-1", worker_task_id: "w1", purpose: "find-out", kind: "new-branch", repo: "acme/gadget", branch: "legato/t7x2", left_column: "Ready", handed_off_at: "2026-11-05T09:00:00Z", state: "pending" } }, 201)
    }
    return json({ error: "nope" }, 404)
  }))
})

afterEach(() => {
  reviewPasses = null
  vm1Advert = null
  skills = []
  mcpConnections = []
  vm3 = null
  cleanup()
  vi.unstubAllGlobals()
})

function renderForm(props: Partial<Parameters<typeof HandOffModal>[0]> = {}) {
  const onClose = vi.fn()
  const onHandedOff = vi.fn()
  render(<HandOffModal baseUrl="" open card={card} repositories={repositories} onClose={onClose} onHandedOff={onHandedOff} {...props} />)
  return { onClose, onHandedOff }
}

describe("HandOffModal", () => {
  it("asks for the worker, the purpose, where the work starts, the repository and the agent tool", async () => {
    renderForm()
    const dialog = screen.getByRole("dialog", { name: "Hand off “Fix the flaky login test”" })

    // The workers, with the one without the sandbox refused up front.
    const worker = await within(dialog).findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    const bare = within(worker).getByRole("option", { name: /vm-2/ }) as HTMLOptionElement
    expect(bare.disabled).toBe(true)
    expect(bare.textContent).toMatch(/sandbox off/i)

    // Purpose, make a change by default.
    expect((within(dialog).getByRole("radio", { name: /Make a change/ }) as HTMLInputElement).checked).toBe(true)
    expect(within(dialog).getByRole("radio", { name: /Find out/ })).toBeTruthy()

    // Where the work starts: a new branch, named after the task.
    const fresh = within(dialog).getByRole("radio", { name: /A new branch/ }) as HTMLInputElement
    expect(fresh.checked).toBe(true)
    expect(within(dialog).getByText("legato/t7x2")).toBeTruthy()

    // The repositories with a GitHub name, as the spawn dialog offers them,
    // after a placeholder: none is chosen for the person.
    const repo = within(dialog).getByRole("combobox", { name: "Repository" }) as HTMLSelectElement
    expect(Array.from(repo.options).map((o) => o.value)).toEqual(["", "acme/widget", "acme/gadget"])
    expect(repo.value).toBe("")
    expect(repo.required).toBe(true)

    // The agent tools, the default first; never a plain shell.
    const tool = await within(dialog).findByRole("combobox", { name: "Agent tool" }) as HTMLSelectElement
    await waitFor(() => expect(tool.options.length).toBe(3))
    expect(Array.from(tool.options).map((o) => o.value)).toEqual(["codex", "claude-code", "chimera"])
  })

  it("hands the task off with what was chosen", async () => {
    const { onHandedOff, onClose } = renderForm()
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    fireEvent.click(screen.getByRole("radio", { name: /Find out/ }))
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/gadget" } })
    const tool = screen.getByRole("combobox", { name: "Agent tool" }) as HTMLSelectElement
    await waitFor(() => expect(tool.options.length).toBe(3))
    fireEvent.change(tool, { target: { value: "claude-code" } })
    // The chosen tool's mark leads the field.
    expect(tool.parentElement?.querySelector("[data-agent-mark]")?.getAttribute("data-agent-mark")).toBe("claude")
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))

    await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
    expect(posts[0].body).toEqual({ worker: "srv-vm1", purpose: "find-out", kind: "new-branch", repo: "acme/gadget", agent_kind: "claude-code" })
    expect(onHandedOff.mock.calls[0][0].worker).toBe("vm-1")
    expect(onClose).toHaveBeenCalled()
  })

  it("turns off the worker's managed hooks that were unticked, for a change only", async () => {
    vm1Advert = { version: "dev", features: ["managed_hooks"], sandbox: true, agents: [{ name: "claude-code", installed: true, tiers: [], prompts_off: true }], default_agent: "claude-code", mcp_tools: true, mcp_connections: [], skills: [], repositories: null,
      managed_hooks: [{ name: "gate", description: "Net debt.", agent_tools: ["claude-code"] }, { name: "chimera-only", agent_tools: ["chimera"] }] }
    renderForm()
    const gate = await screen.findByRole("checkbox", { name: "gate" }) as HTMLInputElement
    expect(gate.checked).toBe(true)
    expect(screen.queryByRole("checkbox", { name: "chimera-only" })).toBeNull()
    fireEvent.click(gate)
    fireEvent.click(screen.getByRole("radio", { name: /Find out/ }))
    expect(screen.queryByRole("checkbox", { name: "gate" })).toBeNull()
    fireEvent.click(screen.getByRole("radio", { name: /Make a change/ }))
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/gadget" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
    await waitFor(() => expect(posts.length).toBe(1))
    expect(posts[0].body.hooks_off).toEqual(["gate"])
  })

  it("starts from a branch already pushed, named in a field of its own", async () => {
    const { onHandedOff } = renderForm()
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    expect(screen.queryByRole("textbox", { name: "Branch" })).toBeNull()

    fireEvent.click(screen.getByRole("radio", { name: /A pushed branch/ }))
    const branch = screen.getByRole("textbox", { name: "Branch" }) as HTMLInputElement
    const send = screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement
    // Not without the branch's name.
    expect(send.disabled).toBe(true)
    fireEvent.change(branch, { target: { value: "  fix/login-timeout " } })
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
    expect(send.disabled).toBe(false)
    fireEvent.click(send)

    await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
    expect(posts[0].body).toEqual({ worker: "srv-vm1", purpose: "make-change", kind: "pushed-branch", branch: "fix/login-timeout", repo: "acme/widget", agent_kind: "codex" })
  })

  it("says why the worker or the main refused, in the server's words", async () => {
    handOffAnswer = json({ error: `vm-1 refused the handoff: this worker does not know the agent tool "codex" (it knows claude-code)` }, 422)
    const { onHandedOff } = renderForm()
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toBe(`vm-1 refused the handoff: this worker does not know the agent tool "codex" (it knows claude-code)`)
    expect(onHandedOff).not.toHaveBeenCalled()
    expect(screen.getByRole("dialog")).toBeTruthy()
  })

  it("does not hand off until a repository is chosen, and never picks one itself", async () => {
    const { onHandedOff } = renderForm()
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    const send = screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement
    expect(send.disabled).toBe(true)
    fireEvent.submit(send.closest("form")!)
    expect(posts.length).toBe(0)
    expect(onHandedOff).not.toHaveBeenCalled()

    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/gadget" } })
    expect(send.disabled).toBe(false)
  })

  it("does not fill in a repository when the list arrives after the form opened", async () => {
    const view = render(<HandOffModal baseUrl="" open card={card} repositories={[]} onClose={vi.fn()} onHandedOff={vi.fn()} />)
    view.rerender(<HandOffModal baseUrl="" open card={card} repositories={repositories} onClose={vi.fn()} onHandedOff={vi.fn()} />)
    const repo = await screen.findByRole("combobox", { name: "Repository" }) as HTMLSelectElement
    expect(repo.value).toBe("")
  })

  it("lays the choices out to fit a phone: stacked, wrapping, nothing cut off", async () => {
    renderForm()
    const dialog = screen.getByRole("dialog")
    for (const name of [/Make a change/, /A new branch/]) {
      const group = within(dialog).getByRole("radio", { name }).closest("fieldset")!
      const row = group.querySelector("label")!.parentElement!
      expect(row.className).toMatch(/\bflex-col\b/)
      expect(row.className).toMatch(/\bsm:flex-row\b/)
      expect(row.querySelector(".truncate")).toBeNull()
    }
    // The panel scrolls inside the screen instead of running off it.
    expect(dialog.className).toMatch(/max-h-/)
    expect(dialog.querySelector("form")!.className).toMatch(/\boverflow-hidden\b|\bmin-h-0\b/)
  })

  it("says to stop the task's agent here first", async () => {
    renderForm({ card: { ...card, agent_active: true, agent_state: "working" } })
    expect(screen.getByText(/stop this task's agent before handing it off/i)).toBeTruthy()
    expect((screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("asks for a repository by name when none is offered", async () => {
    renderForm({ repositories: [] })
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    const repo = screen.getByRole("textbox", { name: "Repository" }) as HTMLInputElement
    expect(repo.value).toBe("")
    expect((screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(repo, { target: { value: "acme/other" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
    await waitFor(() => expect(posts.length).toBe(1))
    expect(posts[0].body.repo).toBe("acme/other")
  })

  it("offers a worker's review passes, at its own settings, and sends only what changed", async () => {
    reviewPasses = {
      defaults: { enabled: true, agent: "codex", model: "gpt-5.5", skill: "3-tier-review", max_passes: 3 },
      adapters: [{ name: "codex", tiers: ["careful"] }, { name: "claude-code" }],
      skills: ["3-tier-review", "code-review"],
    }
    const { onHandedOff } = renderForm()
    const section = await screen.findByRole("group", { name: "Review passes" })
    expect((within(section).getByRole("combobox", { name: "Reviewer" }) as HTMLSelectElement).value).toBe("codex")
    expect((within(section).getByRole("combobox", { name: "Review skill" }) as HTMLSelectElement).value).toBe("3-tier-review")
    fireEvent.change(within(section).getByRole("combobox", { name: "Review skill" }), { target: { value: "code-review" } })
    fireEvent.change(within(section).getByRole("spinbutton", { name: "Passes at most" }), { target: { value: "5" } })
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))

    await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
    expect(posts[0].body.review).toEqual({ skill: "code-review", max_passes: 5 })
  })

  it("offers the worker's review presets with its default chosen, and sends one picked", async () => {
    reviewPasses = {
      defaults: { enabled: true, agent: "codex", max_passes: 3 },
      adapters: [{ name: "codex" }],
      skills: [],
      presets: [{ name: "legato-v1", digest: "sha256:aaa" }, { name: "strict", digest: "sha256:bbb", description: "Every finding blocks" }],
      default_preset: "legato-v1",
    }
    const { onHandedOff } = renderForm()
    const section = await screen.findByRole("group", { name: "Review passes" })
    const preset = within(section).getByRole("combobox", { name: "Review preset" }) as HTMLSelectElement
    expect(preset.value).toBe("legato-v1")
    expect(within(preset).getByRole("option", { name: "legato-v1 (default)" })).toBeTruthy()
    fireEvent.change(preset, { target: { value: "strict" } })
    expect(within(section).getByText("Every finding blocks")).toBeTruthy()
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))

    await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
    expect(posts[0].body.review).toEqual({ preset: "strict" })
  })

  it("hides the review passes of a worker that has none", async () => {
    renderForm()
    const worker = await screen.findByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    await waitFor(() => expect(worker.value).toBe("srv-vm1"))
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(screen.queryByRole("group", { name: "Review passes" })).toBeNull()
  })

  it("points to Settings when no worker is paired", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      const u = String(url)
      if (u.endsWith("/api/settings/workers")) return json({ workers: [], instance_id: "srv-main", main_name: "workstation" })
      if (u.endsWith("/api/adapters")) return json({ adapters: [], default: "" })
      return json({ error: "nope" }, 404)
    }))
    render(<MemoryRouter><HandOffModal baseUrl="" open card={card} repositories={repositories} onClose={vi.fn()} onHandedOff={vi.fn()} /></MemoryRouter>)
    const link = await screen.findByRole("link", { name: "Add a worker" })
    expect(link.getAttribute("href")).toBe("/settings#workers")
    const worker = screen.getByRole("combobox", { name: "Worker" }) as HTMLSelectElement
    expect(within(worker).getByRole("option", { name: "No worker can take it" })).toBeTruthy()
    const tool = screen.getByRole("combobox", { name: "Agent tool" })
    expect(within(tool).getByRole("option", { name: "The worker's default" })).toBeTruthy()
  })

  it("says what reading the workers failed with", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ error: "workers unreadable" }, 500)))
    renderForm()
    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toMatch(/workers unreadable|500/)
  })

  it("says what the agent may do, following the purpose", async () => {
    renderForm()
    await waitFor(() => expect((screen.getByRole("combobox", { name: "Worker" }) as HTMLSelectElement).value).toBe("srv-vm1"))
    expect(screen.getByText(/works on its own in vm-1's sandbox and can push its branches and open draft PRs\./)).toBeTruthy()
    fireEvent.click(screen.getByRole("radio", { name: /Find out/ }))
    expect(screen.getByText(/works on its own in vm-1's sandbox and pushes nothing\./)).toBeTruthy()
  })

  it("labels a repository by name and GitHub name when they differ", async () => {
    renderForm({ repositories: [{ name: "Widget app", repo: "acme/widget", primary_dir: "" }] })
    const repo = await screen.findByRole("combobox", { name: "Repository" })
    expect(within(repo).getByRole("option", { name: "Widget app · acme/widget" })).toBeTruthy()
  })

  it("shows Handing off while the handoff is sent", async () => {
    let release: (r: Response) => void = () => {}
    handOffAnswer = null
    const base = (globalThis.fetch as unknown as (url: string, init?: RequestInit) => Promise<Response>)
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      if (String(url).endsWith("/handoff") && init?.method === "POST") return new Promise<Response>((resolve) => { release = resolve })
      return base(url, init)
    }))
    renderForm()
    await waitFor(() => expect((screen.getByRole("combobox", { name: "Worker" }) as HTMLSelectElement).value).toBe("srv-vm1"))
    fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
    fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
    const sending = await screen.findByRole("button", { name: "Handing off…" }) as HTMLButtonElement
    expect(sending.disabled).toBe(true)
    expect((screen.getByRole("button", { name: "Cancel" }) as HTMLButtonElement).disabled).toBe(true)
    release(json({ error: "later" }, 422))
    await screen.findByRole("alert")
  })

  describe("review passes", () => {
    const passes = {
      defaults: { enabled: true, agent: "codex", tier: "careful", model: "gpt-5.5", max_passes: 3 },
      adapters: [{ name: "codex", tiers: ["careful"] }, { name: "claude-code" }],
      skills: ["code-review"],
    }

    it("starts the reviewer's tier, model and skill at the worker's settings", async () => {
      reviewPasses = passes
      renderForm()
      const section = await screen.findByRole("group", { name: "Review passes" })
      expect((within(section).getByRole("combobox", { name: "Reviewer tier" }) as HTMLSelectElement).value).toBe("careful")
      expect((within(section).getByRole("textbox", { name: "Reviewer model" }) as HTMLInputElement).value).toBe("gpt-5.5")
      const skill = within(section).getByRole("combobox", { name: "Review skill" }) as HTMLSelectElement
      expect(skill.value).toBe("")
      expect(within(skill).getByRole("option", { name: "None" })).toBeTruthy()
      expect((within(section).getByRole("spinbutton", { name: "Passes at most" }) as HTMLInputElement).value).toBe("3")
    })

    it("clears the tier and model for another reviewer, which has no tiers", async () => {
      reviewPasses = passes
      const { onHandedOff } = renderForm()
      const section = await screen.findByRole("group", { name: "Review passes" })
      fireEvent.change(within(section).getByRole("combobox", { name: "Reviewer" }), { target: { value: "claude-code" } })
      expect(within(section).queryByRole("combobox", { name: "Reviewer tier" })).toBeNull()
      expect((within(section).getByRole("textbox", { name: "Reviewer model" }) as HTMLInputElement).value).toBe("")
      fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
      fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
      await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
      expect(posts[0].body.review).toEqual({ agent: "claude-code" })
    })

    it("hides the reviewer's settings when passes are turned off, and sends that", async () => {
      reviewPasses = passes
      const { onHandedOff } = renderForm()
      const section = await screen.findByRole("group", { name: "Review passes" })
      fireEvent.click(within(section).getByRole("checkbox", { name: "Review this handoff's pull requests" }))
      expect(within(section).queryByRole("combobox", { name: "Reviewer" })).toBeNull()
      fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
      fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
      await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
      expect(posts[0].body.review).toEqual({ enabled: false })
    })

    it("hides them, and sends none, for a handoff that only finds out", async () => {
      reviewPasses = passes
      const { onHandedOff } = renderForm()
      const section = await screen.findByRole("group", { name: "Review passes" })
      fireEvent.click(within(section).getByRole("checkbox", { name: "Review this handoff's pull requests" }))
      fireEvent.click(screen.getByRole("radio", { name: /Find out/ }))
      expect(screen.queryByRole("group", { name: "Review passes" })).toBeNull()
      fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
      fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
      await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
      expect(posts[0].body.review).toBeUndefined()
    })
  })

  describe("with the worker's advert", () => {
    const advert = {
      version: "dev", features: [], sandbox: true, mcp_tools: true, mcp_connections: ["burnlite"], skills: ["tdd"],
      repositories: ["acme/widget", "cpave3/legato"], default_agent: "chimera",
      agents: [
        { name: "claude-code", installed: true, tiers: [], prompts_off: true },
        { name: "chimera", installed: true, tiers: [], prompts_off: true },
        { name: "codex", installed: false, tiers: [], prompts_off: true },
      ],
    }

    it("offers the worker's processes, its default first, with what each does", async () => {
      vm1Advert = { ...advert, features: ["workflow"], workflows: [
        { name: "build", title: "Build with checks", description: "Builds it and runs task check before it pushes.", purposes: ["make-change"], inputs: ["task"], default: false },
        { name: "handoff", title: "Handed-off task", description: "Runs it the way the built-in process does.", purposes: [], inputs: ["task"], default: true },
        { name: "look", title: "Look into it", description: "Answers in a note.", purposes: ["find-out"], inputs: ["task"], default: false },
      ] }
      const { onHandedOff } = renderForm()
      const process = await screen.findByRole("combobox", { name: "Process" }) as HTMLSelectElement
      expect(Array.from(process.options).map((o) => o.textContent)).toEqual(["Handed-off task (default)", "Build with checks"])
      expect(process.value).toBe("")
      expect(screen.getByText("Runs it the way the built-in process does.")).toBeTruthy()

      fireEvent.change(process, { target: { value: "build" } })
      expect(screen.getByText("Builds it and runs task check before it pushes.")).toBeTruthy()
      // Find out offers only what takes it, and a choice that does not is dropped.
      fireEvent.click(screen.getByRole("radio", { name: /Find out/ }))
      expect(Array.from(process.options).map((o) => o.value)).toEqual(["", "look"])
      expect(process.value).toBe("")
      fireEvent.click(screen.getByRole("radio", { name: /Make a change/ }))
      fireEvent.change(process, { target: { value: "build" } })

      fireEvent.change(screen.getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
      fireEvent.click(screen.getByRole("button", { name: "Hand off" }))
      await waitFor(() => expect(onHandedOff).toHaveBeenCalledTimes(1))
      expect(posts[0].body.workflow).toBe("build")
    })

    it("hides Process for a worker that advertises no workflows", async () => {
      vm1Advert = { ...advert, features: ["workflow"], workflows: [] }
      renderForm()
      await screen.findByRole("combobox", { name: "Agent tool" })
      await waitFor(() => expect((screen.getByRole("combobox", { name: "Worker" }) as HTMLSelectElement).value).toBe("srv-vm1"))
      expect(screen.queryByRole("combobox", { name: "Process" })).toBeNull()
    })

    it("offers only the repositories the worker can clone, and those only it has", async () => {
      vm1Advert = advert
      renderForm()
      const repo = await screen.findByRole("combobox", { name: "Repository" }) as HTMLSelectElement
      await waitFor(() => expect(within(repo).queryByRole("option", { name: /cpave3\/legato/ })).toBeTruthy())
      expect((within(repo).getByRole("option", { name: /acme\/widget/ }) as HTMLOptionElement).disabled).toBe(false)
      const gadget = within(repo).getByRole("option", { name: /acme\/gadget/ }) as HTMLOptionElement
      expect(gadget.disabled).toBe(true)
      expect(gadget.textContent).toMatch(/vm-1 can't clone it/)
    })

    it("lists the worker's installed tools, its default first", async () => {
      vm1Advert = advert
      renderForm()
      const tool = await screen.findByRole("combobox", { name: "Agent tool" }) as HTMLSelectElement
      await waitFor(() => expect(tool.value).toBe("chimera"))
      const names = within(tool).getAllByRole("option").map((o) => o.getAttribute("value"))
      expect(names).toEqual(["chimera", "claude-code"])
    })

    it("warns of the skills and MCP connections the worker lacks", async () => {
      vm1Advert = advert
      skills = [{ name: "tdd", enabled: true }, { name: "pr", enabled: true }, { name: "off", enabled: false }]
      mcpConnections = [{ name: "burnlite", enabled: true }, { name: "linear", enabled: true }]
      renderForm()
      const warning = await screen.findByText(/Not on vm-1:/)
      expect(warning.textContent).toContain("skill pr")
      expect(warning.textContent).toContain("MCP connection linear")
      expect(warning.textContent).not.toContain("skill off")
      expect(warning.textContent).not.toContain("tdd")
    })

    it("picks the worker's default tool even when this Legato's tools are read first", async () => {
      // This Legato's default (codex in these tests) is installed there
      // too: the worker's own default still wins until the person chooses.
      vm1Advert = { ...advert, agents: [...advert.agents.filter((a) => a.name !== "codex"), { name: "codex", installed: true, tiers: [], prompts_off: true }] }
      renderForm()
      const tool = await screen.findByRole("combobox", { name: "Agent tool" }) as HTMLSelectElement
      await waitFor(() => expect(tool.value).toBe("chimera"))
      fireEvent.change(tool, { target: { value: "codex" } })
      expect(tool.value).toBe("codex")
    })

    it("blocks a typed repository the worker can't clone", async () => {
      vm1Advert = advert
      renderForm({ repositories: [] })
      const repo = await screen.findByRole("textbox", { name: "Repository" })
      fireEvent.change(repo, { target: { value: "other/thing" } })
      expect(await screen.findByText(/vm-1 can't clone other\/thing/)).toBeTruthy()
      expect((screen.getByRole("button", { name: "Hand off" }) as HTMLButtonElement).disabled).toBe(true)
    })

    it("shows a worker that can't take handoffs, unselectable, with why", async () => {
      vm3 = { instance_id: "srv-vm3", address: "https://vm-3", name: "vm-3", main_name: "workstation", sandbox: true, handoff_version: 2,
        paired_at: "2026-11-03T09:00:00Z", cannot_take_handoffs: "can't take handoffs: its board has no columns" }
      renderForm()
      const worker = await screen.findByRole("combobox", { name: "Worker" })
      const option = await within(worker).findByRole("option", { name: /vm-3/ }) as HTMLOptionElement
      expect(option.disabled).toBe(true)
      expect(option.textContent).toContain("its board has no columns")
    })

    it("offers the worker's advertised models, clears stale choices on tool switch, and sends the chosen model", async () => {
      vm1Advert = {
        ...advert,
        features: ["model"],
        agents: [
          {
            name: "chimera",
            installed: true,
            tiers: [],
            prompts_off: true,
            models: {
              adapter: "chimera",
              supports_selection: true,
              supports_enumeration: true,
              allows_custom: true,
              provider_qualified: true,
              models: [{ id: "local/My Model", label: "Local", provider: "local" }],
            },
          },
          {
            name: "claude-code",
            installed: true,
            tiers: [],
            prompts_off: true,
            models: {
              adapter: "claude-code",
              supports_selection: true,
              supports_enumeration: false,
              allows_custom: true,
              provider_qualified: false,
              models: [],
            },
          },
        ],
      }
      renderForm()
      const dialog = screen.getByRole("dialog")
      const modelTrigger = await within(dialog).findByRole("combobox", { name: "Model" })
      fireEvent.click(modelTrigger)
      fireEvent.click(await screen.findByRole("option", { name: /Local/ }))
      expect(modelTrigger.textContent).toContain("local/My Model")

      // Switching tool clears stale Chimera model and keeps Claude Code as a picker (not a text box).
      const tool = within(dialog).getByRole("combobox", { name: "Agent tool" })
      fireEvent.change(tool, { target: { value: "claude-code" } })
      await waitFor(() => expect(within(dialog).getByRole("combobox", { name: "Model" }).textContent).toContain("Default"))
      expect(within(dialog).queryByRole("textbox", { name: "Model" })).toBeNull()

      // Switch back to chimera, pick model, choose repo, submit.
      fireEvent.change(tool, { target: { value: "chimera" } })
      fireEvent.click(within(dialog).getByRole("combobox", { name: "Model" }))
      fireEvent.click(await screen.findByRole("option", { name: /Local/ }))
      fireEvent.change(within(dialog).getByRole("combobox", { name: "Repository" }), { target: { value: "acme/widget" } })
      fireEvent.click(within(dialog).getByRole("button", { name: "Hand off" }))

      await waitFor(() => expect(posts).toHaveLength(1))
      expect(posts[0].body).toMatchObject({ agent_kind: "chimera", model: "local/My Model" })
    })
  })
})
