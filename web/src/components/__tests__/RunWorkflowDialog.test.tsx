import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { MemoryRouter, useLocation } from "react-router-dom"
import { useQueryClient } from "@tanstack/react-query"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"
import { queryKeys } from "../../lib/query"
import { RunWorkflowDialog } from "../RunWorkflowDialog"
import type { WorkflowDefinition } from "../../lib/workflow"

const mockFetch = vi.fn()
vi.stubGlobal("fetch", mockFetch)
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

afterEach(() => { cleanup(); vi.resetAllMocks() })

function LocationPath() {
  const location = useLocation()
  return <output aria-label="location">{location.pathname}{location.search}</output>
}

const definition: WorkflowDefinition = {
  schema_version: 1, name: "triage", title: "Triage", source: "triage.yaml",
  inputs: { subject: { type: "task", required: true }, count: { type: "integer", required: true } },
  steps: [],
}

describe("RunWorkflowDialog", () => {
  it("keeps initial task inputs read-only and submits them under their declared key", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    const task = screen.getByLabelText("subject") as HTMLInputElement
    expect(task.readOnly).toBe(true)
    expect(task.value).toBe("TASK-1")
    fireEvent.change(screen.getByLabelText("count"), { target: { value: "3" } })
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(mockFetch).toHaveBeenCalled())
    expect(JSON.parse(mockFetch.mock.calls[0][1].body)).toEqual({ inputs: { subject: "TASK-1", count: "3" } })
  })

  it("submits displayed choice and boolean defaults without requiring edits", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const withDefaults = { ...definition, inputs: { subject: definition.inputs!.subject, count: { type: "integer" as const, default: 2 }, mode: { type: "string" as const, choices: ["fast", "safe"] }, notify: { type: "boolean" as const } } }
    render(<MemoryRouter><RunWorkflowDialog definition={withDefaults} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(mockFetch).toHaveBeenCalled())
    expect(JSON.parse(mockFetch.mock.calls[0][1].body).inputs).toEqual({ subject: "TASK-1", count: "2", mode: "fast", notify: "false" })
  })

  it("supports custom fields for a typed repository input", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const repositoryDefinition = { ...definition, inputs: { subject: definition.inputs!.subject, repository: { type: "repository" as const, required: true } } }
    render(<MemoryRouter><RunWorkflowDialog definition={repositoryDefinition} repositories={[{ name: "Legato", repo: "cpave3/legato", primary_dir: "/projects/legato", base_branch: "main" }]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    fireEvent.change(screen.getByLabelText("repository"), { target: { value: "__custom" } })
    fireEvent.change(screen.getByLabelText("repository repository"), { target: { value: "owner/custom" } })
    fireEvent.change(screen.getByLabelText("repository primary directory"), { target: { value: "/projects/custom" } })
    fireEvent.change(screen.getByLabelText("repository base branch"), { target: { value: "develop" } })
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(mockFetch).toHaveBeenCalled())
    const submitted = JSON.parse(mockFetch.mock.calls[0][1].body).inputs.repository
    expect(JSON.parse(submitted)).toEqual({ repo: "owner/custom", primary_dir: "/projects/custom", base_branch: "develop" })
  })

  it("opens the selected task agent after starting when configured", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const agentDefinition = { ...definition, after_start: "agent" as const, inputs: { subject: definition.inputs!.subject } }
    render(<MemoryRouter><RunWorkflowDialog definition={agentDefinition} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /><LocationPath /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(screen.getByLabelText("location").textContent).toBe("/agents?task=TASK-1"))
  })

  it("closes without navigating after starting when configured to stay", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const onClose = vi.fn()
    const stayDefinition = { ...definition, after_start: "stay" as const, inputs: { subject: definition.inputs!.subject } }
    render(<MemoryRouter initialEntries={["/board"]}><RunWorkflowDialog definition={stayDefinition} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={onClose} /><LocationPath /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(screen.getByLabelText("location").textContent).toBe("/board")
  })

  it("asks for a required input before starting", () => {
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    fireEvent.submit(screen.getByRole("dialog").querySelector("form")!)
    expect(screen.getByRole("alert").textContent).toBe("count is required")
    expect(mockFetch).not.toHaveBeenCalled()
  })

  it("opens the run it started, saying it is starting meanwhile", async () => {
    let finish: (value: unknown) => void = () => {}
    mockFetch.mockReturnValue(new Promise(resolve => { finish = resolve }))
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1", count: "1" }} readOnlyInputs={["subject"]} onClose={() => {}} /><LocationPath /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    expect((screen.getByRole("button", { name: "Starting…" }) as HTMLButtonElement).disabled).toBe(true)
    finish({ ok: true, json: async () => ({ run: { id: "wr-9" } }) })
    await waitFor(() => expect(screen.getByLabelText("location").textContent).toBe("/workflows/runs/wr-9"))
  })

  it("says why a start was refused, with its link", async () => {
    const refused = (code: string) => ({ ok: true, json: async () => ({ run: { id: "wr-1", status: "failed", error: "run error" }, steps: [{ status: "failed", error: "PR #4 is held", error_link: "/workflows/runs/wr-0", error_code: code }] }) })
    mockFetch.mockResolvedValue(refused("review_loop_active"))
    const onClose = vi.fn()
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1", count: "1" }} readOnlyInputs={["subject"]} onClose={onClose} /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    const link = await screen.findByRole("link", { name: "Open the review loop" })
    expect(screen.getByRole("alert").textContent).toBe("PR #4 is held")
    expect(link.getAttribute("href")).toBe("/workflows/runs/wr-0")
    expect((screen.getByRole("button", { name: "Start" }) as HTMLButtonElement).disabled).toBe(false)
    fireEvent.click(link)
    expect(onClose).toHaveBeenCalled()
    cleanup()
    mockFetch.mockResolvedValue(refused("other"))
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1", count: "1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    expect(await screen.findByRole("link", { name: "Open" })).toBeTruthy()
  })

  it("leaves hidden inputs out, and draws secrets, descriptions, choices and required marks", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const rich = { ...definition, inputs: { token: { type: "string" as const, secret: true, description: "An API token" }, size: { type: "string" as const, choices: ["s", "m"], required: true }, skip: { type: "string" as const, default: "x" } } }
    render(<MemoryRouter><RunWorkflowDialog definition={rich} repositories={[]} hiddenInputs={["skip"]} onClose={() => {}} /></MemoryRouter>)
    expect(screen.queryByLabelText("skip")).toBeNull()
    expect((screen.getByLabelText("token") as HTMLInputElement).type).toBe("password")
    expect(screen.getByText("An API token")).toBeTruthy()
    expect(screen.getByText("size *")).toBeTruthy()
    fireEvent.change(screen.getByLabelText("size"), { target: { value: "m" } })
    fireEvent.change(screen.getByLabelText("token"), { target: { value: "t" } })
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(mockFetch).toHaveBeenCalled())
    expect(JSON.parse(mockFetch.mock.calls[0][1].body).inputs).toEqual({ token: "t", size: "m" })
  })

  it("fills the repository inputs from a preset, and takes a preset for a typed repository input", async () => {
    mockFetch.mockResolvedValue({ ok: true, json: async () => ({ run: { id: "wr-1" } }) })
    const presets = [{ name: "Legato", repo: "cpave3/legato", primary_dir: "/p/legato" }]
    const withRepo = { ...definition, inputs: { repo: { type: "string" as const }, primary_dir: { type: "string" as const }, base_branch: { type: "string" as const }, where: { type: "repository" as const } } }
    render(<MemoryRouter><RunWorkflowDialog definition={withRepo} repositories={presets} onClose={() => {}} /></MemoryRouter>)
    fireEvent.change(screen.getByLabelText("Repository preset"), { target: { value: "Legato" } })
    expect((screen.getByLabelText("repo") as HTMLInputElement).value).toBe("cpave3/legato")
    expect((screen.getByLabelText("primary_dir") as HTMLInputElement).value).toBe("/p/legato")
    expect((screen.getByLabelText("base_branch") as HTMLInputElement).value).toBe("")
    fireEvent.change(screen.getByLabelText("Repository preset"), { target: { value: "" } })
    fireEvent.change(screen.getByLabelText("where"), { target: { value: "Legato" } })
    fireEvent.click(screen.getByRole("button", { name: "Start" }))
    await waitFor(() => expect(mockFetch).toHaveBeenCalled())
    expect(JSON.parse(mockFetch.mock.calls[0][1].body).inputs).toEqual({ repo: "cpave3/legato", primary_dir: "/p/legato", base_branch: "", where: "Legato" })
  })

  it("offers no repository preset without presets or repository inputs", () => {
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[{ name: "L", repo: "a/b", primary_dir: "/x" }]} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    expect(screen.queryByLabelText("Repository preset")).toBeNull()
  })

  it("keeps API errors visible for correction", async () => {
    mockFetch.mockResolvedValue({ ok: false, text: async () => "invalid count" })
    render(<MemoryRouter><RunWorkflowDialog definition={definition} repositories={[]} initialValues={{ subject: "TASK-1" }} readOnlyInputs={["subject"]} onClose={() => {}} /></MemoryRouter>)
    fireEvent.change(screen.getByLabelText("count"), { target: { value: "3" } })
    fireEvent.submit(screen.getByRole("dialog").querySelector("form")!)
    await waitFor(() => expect(screen.getByText(/invalid count/)).toBeTruthy())
    expect(screen.getByRole("dialog")).toBeTruthy()
  })

  describe("review-loop's preset", () => {
    const reviewLoop: WorkflowDefinition = {
      schema_version: 2, name: "review-loop", title: "Review loop", source: "builtin",
      inputs: { repo: { type: "string", required: true }, pr_number: { type: "integer" }, preset: { type: "string", default: "" } },
      steps: [],
    }
    const listing = {
      default: "legato-v1",
      presets: [
        { name: "legato-v1", source: "builtin", valid: true, digest: "sha256:aa", yaml: "" },
        { name: "strict", source: "config", valid: true, digest: "sha256:bb", yaml: "" },
        { name: "broken", source: "saved", valid: false, reason: "extends nowhere", yaml: "" },
      ],
    }
    const serve = (presets: () => Promise<unknown>) => mockFetch.mockImplementation((url: string) =>
      String(url).includes("/api/settings/review-presets") ? presets() : Promise.resolve({ ok: true, json: async () => ({ run: { id: "wr-1" } }) }))
    // Refresh is what settings_changed does to the presets' query.
    function Refresh() {
      const client = useQueryClient()
      return <button type="button" onClick={() => void client.invalidateQueries({ queryKey: queryKeys.reviewPresets("") })}>Refresh presets</button>
    }
    const open = () => renderWithQueryClient(<MemoryRouter><RunWorkflowDialog definition={reviewLoop} repositories={[]} initialValues={{ repo: "o/r", pr_number: "7" }} readOnlyInputs={["repo", "pr_number"]} onClose={() => {}} /><Refresh /></MemoryRouter>)
    const started = () => mockFetch.mock.calls.find(([url]) => String(url).includes("/run"))

    it("offers the usable presets with the default selected, and starts with the one chosen", async () => {
      serve(async () => ({ ok: true, json: async () => listing }))
      open()
      const picker = await screen.findByRole("combobox", { name: "preset" }) as HTMLSelectElement
      expect(Array.from(picker.options).map(o => o.textContent)).toEqual(["legato-v1 (default)", "strict"])
      expect(picker.value).toBe("")
      fireEvent.change(picker, { target: { value: "strict" } })
      fireEvent.click(screen.getByRole("button", { name: "Start" }))
      await waitFor(() => expect(started()).toBeTruthy())
      expect(JSON.parse(started()![1].body).inputs.preset).toBe("strict")
    })

    it("follows the presets' query, so a settings change reaches it", async () => {
      let presets = listing.presets.slice(0, 1)
      serve(async () => ({ ok: true, json: async () => ({ ...listing, presets }) }))
      open()
      const picker = await screen.findByRole("combobox", { name: "preset" }) as HTMLSelectElement
      expect(Array.from(picker.options).map(o => o.textContent)).toEqual(["legato-v1 (default)"])
      presets = listing.presets
      fireEvent.click(screen.getByRole("button", { name: "Refresh presets" }))
      await waitFor(() => expect(Array.from(picker.options).map(o => o.textContent)).toEqual(["legato-v1 (default)", "strict"]))
    })

    it("does not offer a default that cannot be used, and says why", async () => {
      serve(async () => ({ ok: true, json: async () => ({ ...listing, default: "broken" }) }))
      open()
      const picker = await screen.findByRole("combobox", { name: "preset" }) as HTMLSelectElement
      expect(Array.from(picker.options).map(o => [o.textContent, o.disabled])).toEqual([["Choose a preset", true], ["legato-v1", false], ["strict", false]])
      expect(picker.value).toBe("")
      expect(screen.getByRole("alert").textContent).toBe("The default preset broken cannot be used: extends nowhere")
      fireEvent.change(picker, { target: { value: "strict" } })
      fireEvent.click(screen.getByRole("button", { name: "Start" }))
      await waitFor(() => expect(started()).toBeTruthy())
      expect(JSON.parse(started()![1].body).inputs.preset).toBe("strict")
    })

    it("starts with the default when none is chosen", async () => {
      serve(async () => ({ ok: true, json: async () => listing }))
      open()
      await screen.findByRole("combobox", { name: "preset" })
      fireEvent.click(screen.getByRole("button", { name: "Start" }))
      await waitFor(() => expect(started()).toBeTruthy())
      expect(JSON.parse(started()![1].body).inputs.preset ?? "").toBe("")
    })

    it("says why the presets could not be listed, and takes a typed name", async () => {
      serve(async () => ({ ok: false, status: 503, statusText: "", json: async () => ({ error: "review presets are not available here" }) }))
      open()
      expect(await screen.findByText(/Could not list the review presets: review presets are not available here/)).toBeTruthy()
      fireEvent.change(screen.getByRole("textbox", { name: "preset" }), { target: { value: "mine" } })
      fireEvent.click(screen.getByRole("button", { name: "Start" }))
      await waitFor(() => expect(started()).toBeTruthy())
      expect(JSON.parse(started()![1].body).inputs.preset).toBe("mine")
    })
  })
})
