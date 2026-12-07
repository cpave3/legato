import { describe, it, expect, vi, afterEach, beforeEach } from "vitest"
import { render, screen, cleanup } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { KnowledgeHealth as Health } from "../../lib/knowledge"

const mockFetch = vi.fn()
vi.mock("../../lib/knowledge", () => ({
  fetchKnowledgeHealth: (...a: unknown[]) => mockFetch(...a),
}))

import { KnowledgeHealth } from "../settings/KnowledgeHealth"

const now = new Date("2026-12-05T04:03:00Z")

function health(over: Partial<Health>): Health {
  return {
    configured: true, driver: "obsidian", vault: "/home/x/vault", folder: "legato", root: "/home/x/vault/legato",
    state: "ok", detail: "",
    last_scan_at: null, page_count: null, conflicted: null, unavailable_since: null, error: null,
    ...over,
  }
}

function show() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><KnowledgeHealth baseUrl="http://legato" /></QueryClientProvider>)
}

describe("KnowledgeHealth", () => {
  beforeEach(() => {
    mockFetch.mockReset()
    vi.useFakeTimers({ toFake: ["Date"] })
    vi.setSystemTime(now)
  })
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  it.each([
    [health({ configured: false, driver: "", vault: "", folder: "", root: "", state: "off" }), "No knowledge base. Choose a driver to give agents one."],
    [health({ vault: "", root: "", state: "vault_not_set", detail: "no vault set" }), "Set the vault's folder."],
    [health({ state: "vault_missing" }), "The vault folder /home/x/vault is missing. Is its disk mounted?"],
    [health({ state: "root_missing" }), "The folder legato is not in the vault. Check its name, or wait for Obsidian Sync to bring it."],
    [health({ state: "not_writable" }), "Legato cannot write to /home/x/vault/legato."],
    [health({ state: "ok", last_scan_at: "2026-12-05T04:00:00Z", page_count: 120, conflicted: 0 }), "120 pages · scanned 3m ago"],
    [health({ state: "ok", last_scan_at: "2026-12-05T04:00:00Z", page_count: 1, conflicted: 0 }), "1 page · scanned 3m ago"],
    [health({ state: "ok" }), "Not scanned yet"],
  ])("shows the line for %#", async (h, line) => {
    mockFetch.mockResolvedValue(h)
    show()
    expect((await screen.findByTestId("knowledge-health-state")).textContent).toBe(line)
    expect(mockFetch).toHaveBeenCalledWith("http://legato")
  })

  it("shows the engine's detail under the line", async () => {
    mockFetch.mockResolvedValue(health({ state: "vault_missing", detail: "the vault is not a folder" }))
    show()
    expect(await screen.findByText("the vault is not a folder")).toBeTruthy()
  })

  it("counts the conflicted copies, in any state", async () => {
    mockFetch.mockResolvedValue(health({ state: "root_missing", conflicted: 2, page_count: 5, last_scan_at: "2026-12-05T04:00:00Z" }))
    show()
    expect(await screen.findByText("2 conflicted copies: resolve them in Obsidian")).toBeTruthy()
  })

  it("says one conflicted copy, and none when there are none", async () => {
    mockFetch.mockResolvedValue(health({ conflicted: 1, page_count: 5, last_scan_at: "2026-12-05T04:00:00Z" }))
    show()
    expect(await screen.findByText("1 conflicted copy: resolve it in Obsidian")).toBeTruthy()
    cleanup()
    mockFetch.mockResolvedValue(health({ conflicted: 0, page_count: 5, last_scan_at: "2026-12-05T04:00:00Z" }))
    show()
    await screen.findByTestId("knowledge-health-state")
    expect(screen.queryByText(/conflicted/)).toBeNull()
  })

  it("says since when the root has been unavailable, and why", async () => {
    mockFetch.mockResolvedValue(health({ state: "root_missing", unavailable_since: "2026-12-05T02:03:00Z", error: "the folder is gone" }))
    show()
    expect((await screen.findByTestId("knowledge-health-unavailable")).textContent).toBe("Unavailable since 2h ago: the folder is gone")
  })

  it("shows a failed fetch as an error", async () => {
    mockFetch.mockRejectedValue(new Error("connection refused"))
    show()
    expect((await screen.findByRole("alert")).textContent).toContain("Could not read the knowledge base's health: connection refused")
  })
})
