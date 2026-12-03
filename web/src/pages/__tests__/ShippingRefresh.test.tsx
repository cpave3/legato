import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import { ShippingPage } from "../ShippingPage"
import type { ShippingLoop } from "../../lib/shipping"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"

// Refresh on the Shipping page (LEG-714), through the real hook: it asks
// Legato to read GitHub (POST /api/shipping/refresh) when the page opens and
// when pressed, shows it working, and a pull request merged on GitHub
// leaves the active list as soon as the read comes back.

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", async (original) => ({ ...await original<object>(), apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

const waiting: ShippingLoop = {
  loop_id: "rl-1", kind: "child_run", caller: "ship-it", run_id: "wr-1", link: "/workflows/runs/wr-1", task: { id: "LEG-7", title: "Fix login" }, repo: "acme/widget",
  layers: [{ number: 12, url: "https://github.com/acme/widget/pull/12", state: "open", draft: false, status: pull("ready") }],
  phase: "waiting_for_merge", summary: "Approved · waiting for the merge", pass: 1, max_passes: 5, needs_you: false, open: false, outcome: "approved", ready: true, read_at: "2026-11-30T02:00:00Z",
  work: { task_id: "LEG-7", key: "LEG-7", state: "ready_to_merge", lane: "needs_you", reason: "#12 is ready to merge", behind: [], as_of: "2026-11-30T02:00:00Z" },
}
const merged: ShippingLoop = { ...waiting, work: undefined, ready: false, phase: "ended", outcome: "merged", settling: true, summary: "Merged",
  layers: [{ ...waiting.layers[0], state: "merged" }] }

// The page's rows; their passes and steps are lists of their own.
const rows = () => [...document.querySelectorAll<HTMLElement>("li[data-place]")]

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } })

afterEach(() => { cleanup(); apiFetch.mockReset() })

describe("Refresh on the Shipping page", () => {
  it("reads GitHub when the page opens and when pressed, and a merged pull request leaves what is open", async () => {
    let github = waiting
    let release: () => void = () => {}
    apiFetch.mockImplementation(async (_base: string, path: string, init?: RequestInit) => {
      if (path === "/api/shipping") return json({ loops: [waiting] })
      if (path === "/api/shipping/refresh" && init?.method === "POST") {
        const loops = [github]
        if (github === merged) await new Promise<void>(resolve => { release = resolve })
        return json({ loops, refreshed_at: new Date().toISOString() })
      }
      if (path === "/api/work-items") return json({ items: [], sources: [], needs_you: { items: [], may_need_you: [] } })
      throw new Error(`unexpected ${path}`)
    })
    renderWithQueryClient(<MemoryRouter><ShippingPage /></MemoryRouter>)

    // Opening the page reads GitHub once.
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("", "/api/shipping/refresh", { method: "POST" }))
    await screen.findByRole("button", { name: "Refresh" })
    await screen.findByRole("link", { name: "Fix login" })
    const [row] = rows()
    expect(row).toHaveAttribute("data-place", "ready")
    expect(row).toHaveTextContent("Ready to merge")

    // Merged on GitHub; Refresh shows it is working until the read is back.
    github = merged
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }))
    const busy = await screen.findByRole("button", { name: "Refreshing" })
    expect(busy).toBeDisabled()
    expect(screen.getByText("Reading GitHub…")).toBeInTheDocument()
    release()

    await waitFor(() => expect(rows().filter(each => each.dataset.place !== "ended")).toHaveLength(0))
    expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled()
    expect(screen.getByText("Updated just now")).toBeInTheDocument()
    expect(screen.getByText("No review loops are open.")).toBeInTheDocument()
    // It is listed under what merged, on the same page.
    expect(screen.getByRole("heading", { name: "Merged in the last 7 days" })).toBeInTheDocument()
    const [ended] = rows()
    expect(ended).toHaveAttribute("data-place", "ended")
    expect(within(ended).getByText("Merged on GitHub · Legato is catching up")).toBeInTheDocument()
  })

  it("says when the refresh itself failed", async () => {
    apiFetch.mockImplementation(async (_base: string, path: string) => {
      if (path === "/api/shipping") return json({ loops: [waiting] })
      if (path === "/api/work-items") return json({ items: [], sources: [], needs_you: { items: [], may_need_you: [] } })
      return new Response("database is locked", { status: 500 })
    })
    renderWithQueryClient(<MemoryRouter><ShippingPage /></MemoryRouter>)
    expect(await screen.findByRole("alert")).toHaveTextContent("Refresh failed: database is locked")
  })
})
