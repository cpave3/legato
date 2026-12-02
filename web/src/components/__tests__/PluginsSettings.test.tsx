import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { PluginsSettings } from "../settings/PluginsSettings"
import type { Plugin } from "../../lib/plugins"

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } })
let puts: unknown[]

beforeEach(() => {
  puts = []
  const plugins: Plugin[] = [
    { name: "broken", description: "", label: "", actions: [], path: "/p/broken", error: "PLUGIN.yaml: no name", enabled: true, requirements: [] },
    { name: "report", description: "A report", label: "Report", actions: [{ name: "run", timeout: 300 }], path: "/p/report", enabled: true, requirements: [{ kind: "command", name: "git", met: false }] },
  ]
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method !== "PUT") return json({ dir: "/p", plugins })
    puts.push({ url, body: JSON.parse(String(init.body)) })
    return json({ ...plugins[1], enabled: false })
  }))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("PluginsSettings", () => {
  it("lists each plugin with what it adds and requires, or its mistake, and turns one off", async () => {
    render(<PluginsSettings baseUrl="" />)
    const report = await screen.findByRole("listitem", { name: "report" })
    expect(report.textContent).toContain("Adds the button Report · actions: run (300 s)")
    expect(report.textContent).toContain("gitmissing")
    expect(report.textContent).toContain("Its actions do not run until what is missing is there.")
    const broken = screen.getByRole("listitem", { name: "broken" })
    expect(broken.textContent).toContain("PLUGIN.yaml: no name")
    expect(within(broken).queryByRole("button")).toBeNull()
    const toggle = within(report).getByRole("button", { name: "Use report" })
    fireEvent.click(toggle)
    await waitFor(() => expect(puts).toEqual([{ url: "/api/settings/plugins/report", body: { enabled: false } }]))
    await waitFor(() => expect(toggle.getAttribute("aria-pressed")).toBe("false"))
  })
})
