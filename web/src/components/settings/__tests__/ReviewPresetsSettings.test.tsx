import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { renderWithQueryClient as render } from "../../../test/renderWithQueryClient"
import { ReviewPresetsSettings } from "../ReviewPresetsSettings"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../../lib/api", () => ({ apiFetch }))

const listing = {
  default: "strict",
  presets: [
    { name: "legato-v1", source: "builtin", valid: true, digest: "sha256:0123456789abcdef", yaml: "stages:\n  publisher: github\n" },
    { name: "strict", description: "Strict rules", extends: "legato-v1", source: "config", valid: true, digest: "sha256:fedcba9876543210", yaml: "extends: legato-v1\nstages:\n  rules: shape\n" },
    { name: "mine", extends: "nowhere", source: "saved", valid: false, reason: `review preset "mine": extends "nowhere", which is no review preset`, yaml: "extends: nowhere\n" },
  ],
}

const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }))

function serve(put: (path: string, body: { yaml: string }, headers: Headers) => Promise<Response>) {
  apiFetch.mockImplementation((_: string, path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET"
    if (method === "GET" && path === "/api/settings/review-presets") return json(listing)
    if (method === "PUT") return put(path, JSON.parse(String(init?.body)), new Headers(init?.headers))
    if (method === "DELETE") return json({ status: "ok" })
    return json({ error: "unexpected" }, 500)
  })
}

const row = (name: string) => screen.findByRole("listitem", { name })

describe("ReviewPresetsSettings", () => {
  beforeEach(() => apiFetch.mockReset())
  afterEach(cleanup)

  it("lists each preset with its source, digest and validity, the default marked", async () => {
    serve(() => json({}))
    render(<ReviewPresetsSettings baseUrl="" />)
    const builtin = await row("legato-v1")
    expect(within(builtin).getByText("Built in")).toBeTruthy()
    expect(within(builtin).getByText("0123456789ab")).toBeTruthy()
    const strict = await row("strict")
    expect(within(strict).getByText("config.yaml")).toBeTruthy()
    expect(within(strict).getByText("Default")).toBeTruthy()
    expect(within(strict).getByText("Strict rules")).toBeTruthy()
    const mine = await row("mine")
    expect(within(mine).getByText("Set here")).toBeTruthy()
    expect(within(mine).getByText("Invalid")).toBeTruthy()
    expect(within(mine).getByText(/which is no review preset/)).toBeTruthy()
  })

  it("shows built-in and config.yaml presets read-only, and edits saved ones", async () => {
    serve(() => json({}))
    render(<ReviewPresetsSettings baseUrl="" />)
    const strict = await row("strict")
    expect(within(strict).queryByRole("button", { name: "Edit strict" })).toBeNull()
    fireEvent.click(within(strict).getByRole("button", { name: "Show YAML of strict" }))
    expect(within(strict).getByText(/rules: shape/)).toBeTruthy()
    expect(within(await row("legato-v1")).queryByRole("button", { name: /Remove/ })).toBeNull()
    const mine = await row("mine")
    fireEvent.click(within(mine).getByRole("button", { name: "Edit mine" }))
    expect((within(mine).getByRole("textbox", { name: "mine as YAML" }) as HTMLTextAreaElement).value).toBe("extends: nowhere\n")
  })

  it("saves a new preset as YAML, and shows why one cannot be saved", async () => {
    const put = vi.fn((_path: string, body: { yaml: string }) => body.yaml.includes("publisher: []")
      ? json({ error: `review preset "fast": publisher takes exactly one module` }, 400)
      : json({ name: "fast", source: "saved", valid: true, yaml: body.yaml }))
    serve(put)
    render(<ReviewPresetsSettings baseUrl="" />)
    await row("legato-v1")
    fireEvent.click(screen.getByRole("button", { name: "Add a review preset" }))
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "fast" } })
    fireEvent.change(screen.getByRole("textbox", { name: "New preset as YAML" }), { target: { value: "extends: legato-v1\nstages:\n  publisher: []\n" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    expect((await screen.findByRole("alert")).textContent).toContain("publisher takes exactly one module")
    expect(put).toHaveBeenCalledWith("/api/settings/review-presets/fast", { yaml: "extends: legato-v1\nstages:\n  publisher: []\n" }, expect.anything())
    // The text stays to be fixed.
    fireEvent.change(screen.getByRole("textbox", { name: "New preset as YAML" }), { target: { value: "extends: legato-v1\n" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "New preset as YAML" })).toBeNull())
    expect(screen.getByRole("status").textContent).toContain("Saved fast")
  })

  it("adds only a new preset: a saved one of the name is refused with why, and left as it is", async () => {
    const put = vi.fn((_path: string, _body: { yaml: string }, headers: Headers) => headers.get("If-None-Match") === "*"
      ? json({ error: `review preset "mine": a saved review preset already has this name; edit it, or choose another name` }, 409)
      : json({ name: "mine", source: "saved", valid: true, yaml: "" }))
    serve(put)
    render(<ReviewPresetsSettings baseUrl="" />)
    await row("mine")
    fireEvent.click(screen.getByRole("button", { name: "Add a review preset" }))
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "mine" } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    expect((await screen.findByRole("alert")).textContent).toContain("a saved review preset already has this name")
    expect(put).toHaveBeenCalledTimes(1)
    expect(put.mock.calls[0][2].get("If-None-Match")).toBe("*")
    expect(screen.getByRole("textbox", { name: "New preset as YAML" })).toBeTruthy()
  })

  it("edits a saved preset in place, not as a new one", async () => {
    const put = vi.fn((_path: string, body: { yaml: string }, _headers: Headers) => json({ name: "mine", source: "saved", valid: true, yaml: body.yaml }))
    serve(put)
    render(<ReviewPresetsSettings baseUrl="" />)
    const mine = await row("mine")
    fireEvent.click(within(mine).getByRole("button", { name: "Edit mine" }))
    fireEvent.click(within(mine).getByRole("button", { name: "Save" }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][2].get("If-None-Match")).toBeNull()
  })

  it("removes a saved preset once confirmed", async () => {
    serve(() => json({}))
    render(<ReviewPresetsSettings baseUrl="" />)
    fireEvent.click(within(await row("mine")).getByRole("button", { name: "Remove mine" }))
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }))
    await waitFor(() => expect(apiFetch.mock.calls.some(([, path, init]) => path === "/api/settings/review-presets/mine" && init?.method === "DELETE")).toBe(true))
  })
})
