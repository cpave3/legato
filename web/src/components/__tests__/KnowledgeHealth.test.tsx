import { describe, it, expect, vi, afterEach, beforeEach } from "vitest"
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { KnowledgeHealth as Health, KnowledgeOb, KnowledgeSync } from "../../lib/knowledge"

const mockFetch = vi.fn()
const mockRetry = vi.fn()
const mockConfirm = vi.fn()
const mockInstallOb = vi.fn()
vi.mock("../../lib/knowledge", () => ({
  fetchKnowledgeHealth: (...a: unknown[]) => mockFetch(...a),
  retryKnowledgeSync: (...a: unknown[]) => mockRetry(...a),
  confirmDesktopApp: (...a: unknown[]) => mockConfirm(...a),
  installOb: (...a: unknown[]) => mockInstallOb(...a),
}))

import { KnowledgeHealth } from "../settings/KnowledgeHealth"

const now = new Date("2026-12-05T04:03:00Z")

function health(over: Partial<Health>): Health {
  return {
    configured: true, driver: "obsidian", vault: "/home/x/vault", folder: "legato", root: "/home/x/vault/legato",
    state: "ok", detail: "",
    last_scan_at: null, page_count: null, conflicted: null, unavailable_since: null, error: null,
    sync: {
      enabled: false, state: "stopped", detail: "turned off in Settings", since: null, last_synced_at: null, retry_offered: false,
      vault: "~/vault", duplicate: null, needs_confirmation: false, known: [],
    },
    ob: null,
    ...over,
  }
}

function synced(over: Partial<KnowledgeSync>): Health {
  return health({ sync: {
    enabled: true, state: "running", detail: "", since: "2026-12-05T04:00:00Z", last_synced_at: null, retry_offered: false,
    vault: "~/vault", duplicate: null, needs_confirmation: false, known: [], ...over,
  } })
}

// withoutOb is Legato running Obsidian Sync with no ob on its PATH.
function withoutOb(over: Partial<KnowledgeOb> = {}): Health {
  return {
    ...synced({ state: "not_installed", detail: "ob is not on Legato's PATH", retry_offered: true }),
    ob: { found: false, path: "", version: "", tested: "0.0.14", npm_found: true, node_ok: true, ...over },
  }
}

function show() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><KnowledgeHealth baseUrl="http://legato" /></QueryClientProvider>)
}

describe("KnowledgeHealth", () => {
  beforeEach(() => {
    mockFetch.mockReset()
    mockRetry.mockReset()
    mockConfirm.mockReset()
    mockInstallOb.mockReset()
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
    [synced({ state: "another_sync", detail: "the Obsidian app (flatpak) is running with /home/x/vault open", retry_offered: true, duplicate: { kind: "flatpak", path: "/home/x/vault", detected_at: "2026-12-05T04:00:00Z" } }), "Another sync of this vault was found: flatpak at /home/x/vault. Stop it, then Try again.", true],
    [synced({ state: "another_sync", detail: "cannot check for the Obsidian app on this system", retry_offered: true, duplicate: { kind: "unsupported", path: "", detected_at: "2026-12-05T04:00:00Z" } }), "Another sync of this vault was found: cannot check for the Obsidian app on this system.", true],
    [synced({ state: "another_sync", detail: "the Obsidian app (native) is running with /home/x/vault open", retry_offered: true }), "The other sync is gone. Press Try again to start.", true],
    [synced({ state: "needs_confirmation", needs_confirmation: true, known: [{ kind: "native", path: "/home/x/vault", unresolvable: false, error: "" }] }), "Obsidian Sync waits for you to confirm the Obsidian app on this machine.", false],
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

  it("asks to confirm the app, naming each install and vault, and saves the vault as typed", async () => {
    mockFetch.mockResolvedValue(synced({
      state: "needs_confirmation", needs_confirmation: true, known: [
        { kind: "native", path: "/home/x/vault", unresolvable: false, error: "" },
        { kind: "flatpak", path: "/run/user/1000/doc/ab12/vault", unresolvable: true, error: "" },
        { kind: "snap", path: "/home/x/snap/obsidian/current/.config/obsidian", unresolvable: false, error: "could not read the app's known vaults" },
      ],
    }))
    mockConfirm.mockResolvedValue("saved")
    show()
    const question = await screen.findByTestId("knowledge-sync-confirm")
    expect(question.textContent).toContain("Obsidian (native) on this machine knows /home/x/vault")
    expect(question.textContent).toContain("Obsidian (flatpak) on this machine knows /run/user/1000/doc/ab12/vault (a sandboxed path Legato cannot check)")
    expect(question.textContent).toContain("Obsidian (snap): could not read the app's known vaults")
    expect(question.textContent).toContain("Legato will sync ~/vault; the app must not sync it too. Confirm?")
    fireEvent.click(screen.getByRole("button", { name: "Confirm" }))
    await waitFor(() => expect(mockConfirm).toHaveBeenCalledWith("http://legato", "~/vault"))
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(2))
  })

  it("asks while ob runs too, and never while it is not asked for", async () => {
    mockFetch.mockResolvedValue(synced({ state: "synced", needs_confirmation: true, known: [{ kind: "native", path: "/home/x", unresolvable: false, error: "" }] }))
    show()
    expect((await screen.findByTestId("knowledge-sync-confirm")).textContent).toContain("Obsidian (native) on this machine knows /home/x")
    cleanup()
    mockFetch.mockResolvedValue(synced({ state: "running" }))
    show()
    await screen.findByTestId("knowledge-sync-state")
    expect(screen.queryByTestId("knowledge-sync-confirm")).toBeNull()
  })

  it("says where to change a confirmation config.yaml pins", async () => {
    mockFetch.mockResolvedValue(synced({ state: "needs_confirmation", needs_confirmation: true, known: [{ kind: "native", path: "/home/x/vault", unresolvable: false, error: "" }] }))
    mockConfirm.mockResolvedValue("pinned")
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Confirm" }))
    expect(await screen.findByText("Set in config.yaml: change it there")).toBeTruthy()
  })

  it("shows a failed confirmation as an error", async () => {
    mockFetch.mockResolvedValue(synced({ state: "needs_confirmation", needs_confirmation: true, known: [{ kind: "native", path: "/home/x/vault", unresolvable: false, error: "" }] }))
    mockConfirm.mockRejectedValue(new Error("connection refused"))
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Confirm" }))
    expect((await screen.findByRole("alert")).textContent).toContain("Could not confirm the Obsidian app: connection refused")
  })

  it("offers to install ob while Legato runs Obsidian Sync without it, naming the command", async () => {
    mockFetch.mockResolvedValue(withoutOb())
    mockInstallOb.mockResolvedValue({ installed: true, on_path: true, version: "0.0.14" })
    show()
    expect((await screen.findByTestId("knowledge-ob-install")).textContent).toContain("npm install -g obsidian-headless@0.0.14")
    fireEvent.click(screen.getByRole("button", { name: "Install ob" }))
    await waitFor(() => expect(mockInstallOb).toHaveBeenCalledWith("http://legato"))
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(2))
  })

  it.each([
    ["no npm", withoutOb({ npm_found: false, node_ok: false })],
    ["an old Node", withoutOb({ node_ok: false })],
  ])("shows only the command with %s", async (_, h) => {
    mockFetch.mockResolvedValue(h)
    show()
    const offer = await screen.findByTestId("knowledge-ob-install")
    expect(offer.textContent).toContain("npm install -g obsidian-headless@0.0.14")
    expect(offer.textContent).toContain("needs Node 22 or newer")
    expect(screen.queryByRole("button", { name: "Install ob" })).toBeNull()
  })

  it.each([
    ["Obsidian Sync is off", health({})],
    ["ob is installed", { ...withoutOb(), ob: { found: true, path: "/usr/bin/ob", version: "0.0.14", tested: "0.0.14", npm_found: true, node_ok: true } }],
  ])("offers no install when %s", async (_, h) => {
    mockFetch.mockResolvedValue(h)
    show()
    await screen.findByTestId("knowledge-health-state")
    expect(screen.queryByTestId("knowledge-ob-install")).toBeNull()
  })

  it("says when npm's bin folder is not on Legato's PATH", async () => {
    mockFetch.mockResolvedValue(withoutOb())
    const message = "installed, but /home/x/.npm-global/bin is not on Legato's PATH: add it and restart Legato"
    mockInstallOb.mockResolvedValue({ installed: true, on_path: false, message, bin_dir: "/home/x/.npm-global/bin" })
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Install ob" }))
    expect(await screen.findByText(message)).toBeTruthy()
  })

  it("shows a failed install with npm's error and the command to run by hand", async () => {
    mockFetch.mockResolvedValue(withoutOb())
    mockInstallOb.mockRejectedValue(Object.assign(new Error("npm install failed: npm error code EACCES"), {
      command: "npm install -g obsidian-headless@0.0.14", npmError: "npm error code EACCES",
    }))
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Install ob" }))
    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toContain("Could not install ob: npm install failed: npm error code EACCES")
    expect(alert.textContent).toContain("Run it by hand: npm install -g obsidian-headless@0.0.14")
  })
})
