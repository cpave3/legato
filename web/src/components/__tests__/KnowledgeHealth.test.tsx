import { describe, it, expect, vi, afterEach, beforeEach } from "vitest"
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { KnowledgeHealth as Health, KnowledgeSync } from "../../lib/knowledge"

const mockFetch = vi.fn()
const mockRetry = vi.fn()
vi.mock("../../lib/knowledge", () => ({
  fetchKnowledgeHealth: (...a: unknown[]) => mockFetch(...a),
  retryKnowledgeSync: (...a: unknown[]) => mockRetry(...a),
}))

import { KnowledgeHealth } from "../settings/KnowledgeHealth"

const now = new Date("2026-12-05T04:03:00Z")

function health(over: Partial<Health>): Health {
  return {
    configured: true, driver: "obsidian", vault: "/home/x/vault", folder: "legato", root: "/home/x/vault/legato",
    state: "ok", detail: "",
    last_scan_at: null, page_count: null, conflicted: null, unavailable_since: null, error: null,
    sync: { enabled: false, state: "stopped", detail: "turned off in Settings", since: null, last_synced_at: null, retry_offered: false },
    ...over,
  }
}

function synced(over: Partial<KnowledgeSync>): Health {
  return health({ sync: { enabled: true, state: "running", detail: "", since: "2026-12-05T04:00:00Z", last_synced_at: null, retry_offered: false, ...over } })
}

function show() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><KnowledgeHealth baseUrl="http://legato" /></QueryClientProvider>)
}

describe("KnowledgeHealth", () => {
  beforeEach(() => {
    mockFetch.mockReset()
    mockRetry.mockReset()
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

  it.each([
    [synced({ state: "running" }), "Obsidian Sync is running.", false],
    [synced({ state: "synced", last_synced_at: "2026-12-05T04:01:00Z" }), "Obsidian Sync: synced 2m ago", false],
    [synced({ state: "restarting", detail: "ob exited (exit code 1); trying again in 5s" }), "ob stopped; Legato starts it again shortly.", false],
    [synced({ state: "not_logged_in", detail: "run ob login on this host", retry_offered: true }), "Not logged in to Obsidian. Run ob login on this host, then Try again.", true],
    [synced({ state: "not_set_up", detail: "run ob sync-setup --path /home/x/vault on this host", retry_offered: true }), "Obsidian Sync is not set up for this vault. Run ob sync-setup --path /home/x/vault on this host, then Try again.", true],
    [synced({ state: "another_sync", detail: "another ob sync is running for this vault", retry_offered: true }), "Another ob sync runs for this vault. Stop it, then Try again.", true],
    [synced({ state: "auth_failing", detail: "ob cannot sign in to Obsidian; Legato stops it after 5 minutes of this" }), "ob cannot sign in to Obsidian. Legato stops it after 5 minutes of this.", false],
    [synced({ state: "auth_failing", detail: "stopped after 5 minutes of failed sign-in", retry_offered: true }), "Legato stopped ob after 5 minutes of failed sign-in. Run ob login on this host, then Try again.", true],
    [synced({ state: "not_installed", detail: "ob is not on Legato's PATH; install obsidian-headless@0.0.14", retry_offered: true }), "ob is not installed. Install it with npm install -g obsidian-headless@0.0.14, then Try again.", true],
    [synced({ state: "stopped", detail: "the vault folder /home/x/vault does not exist" }), "Obsidian Sync is stopped: the vault folder /home/x/vault does not exist", false],
  ])("shows Obsidian Sync's state for %#, with Try again where it waits for it", async (h, line, retry) => {
    mockFetch.mockResolvedValue(h)
    show()
    expect((await screen.findByTestId("knowledge-sync-state")).textContent).toBe(line)
    expect(screen.queryByRole("button", { name: "Try again" }) !== null).toBe(retry)
  })

  it("says nothing of Obsidian Sync while its switch is off", async () => {
    mockFetch.mockResolvedValue(health({}))
    show()
    await screen.findByTestId("knowledge-health-state")
    expect(screen.queryByTestId("knowledge-sync-state")).toBeNull()
  })

  it("asks Obsidian Sync to try again, and reads the state again", async () => {
    mockFetch.mockResolvedValue(synced({ state: "not_logged_in", detail: "run ob login on this host", retry_offered: true }))
    mockRetry.mockResolvedValue(undefined)
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }))
    await waitFor(() => expect(mockRetry).toHaveBeenCalledWith("http://legato"))
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(2))
  })

  it("shows a failed Try again as an error", async () => {
    mockFetch.mockResolvedValue(synced({ state: "not_set_up", detail: "run ob sync-setup --path /v on this host", retry_offered: true }))
    mockRetry.mockRejectedValue(new Error("connection refused"))
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }))
    expect((await screen.findByRole("alert")).textContent).toContain("Could not ask Obsidian Sync to try again: connection refused")
  })
})
