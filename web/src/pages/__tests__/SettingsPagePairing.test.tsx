import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter, useLocation } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { QueryClientProvider } from "@tanstack/react-query"
import { apiFetch } from "../../lib/api"
import { setToken } from "../../lib/auth"
import { createQueryClient } from "../../lib/query"
import { SettingsPage } from "../Settings"

const addServer = vi.fn()
const scan = { url: "" }

vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ baseUrl: "", servers: [], addServer, removeServer: vi.fn(), setActiveServer: vi.fn() }),
}))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: { hot_reload_enabled: false } }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))
vi.mock("../../lib/api", () => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/auth", () => ({ setToken: vi.fn(), getToken: vi.fn(() => "") }))
// The camera is not in jsdom: the scanner is a button that reads scan.url.
vi.mock("../../components/QRScanner", () => ({
  QRScanner: ({ onScan, onClose }: { onScan: (data: { url: string; token: string }) => void; onClose: () => void }) => <div role="dialog" aria-label="Scan QR code">
    <button onClick={() => onScan({ url: scan.url, token: "tok" })}>Scan</button>
    <button onClick={onClose}>Close scanner</button>
  </div>,
}))

const mockedApiFetch = vi.mocked(apiFetch)

function Where() {
  const { search, hash } = useLocation()
  return <p data-testid="where">{search}{hash}</p>
}

function renderPage(entry: string) {
  return render(<QueryClientProvider client={createQueryClient()}><MemoryRouter initialEntries={[entry]}><SettingsPage /><Where /></MemoryRouter></QueryClientProvider>)
}

describe("SettingsPage pairing by QR code", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockedApiFetch.mockResolvedValue(new Response("{}", { status: 404 }))
    vi.stubGlobal("matchMedia", vi.fn((query: string) => ({ matches: query === "(min-width: 1024px)", addEventListener: vi.fn(), removeEventListener: vi.fn() })))
  })

  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it("opens the scanner from ?pair=qr, and a scanned server joins this browser's servers", async () => {
    scan.url = "https://other.example:3080"
    renderPage("/settings?pair=qr#pair-browser")
    fireEvent.click(screen.getByRole("button", { name: "Scan" }))
    expect(setToken).toHaveBeenCalledWith("tok", "https://other.example:3080")
    expect(setToken).toHaveBeenCalledTimes(1)
    expect(addServer).toHaveBeenCalledWith("other.example", "https://other.example:3080")
    expect(screen.queryByRole("dialog", { name: "Scan QR code" })).toBeNull()
    // Clearing ?pair=qr leaves the fragment too, so the page opens at its first section.
    expect(screen.getByTestId("where")).toHaveTextContent(/^$/)
    fireEvent.click(screen.getByRole("link", { name: "Connections" }))
    expect(await screen.findByText("Paired with https://other.example:3080")).toBeVisible()
  })

  it("keeps this origin's token without adding it as another server", () => {
    scan.url = window.location.origin
    renderPage("/settings?pair=qr#pair-browser")
    fireEvent.click(screen.getByRole("button", { name: "Scan" }))
    expect(setToken).toHaveBeenCalledWith("tok", window.location.origin)
    expect(setToken).toHaveBeenCalledWith("tok")
    expect(addServer).not.toHaveBeenCalled()
  })

  it("refuses a code whose server address is not a URL", () => {
    const alert = vi.fn()
    vi.stubGlobal("alert", alert)
    scan.url = "not a url"
    renderPage("/settings?pair=qr#pair-browser")
    fireEvent.click(screen.getByRole("button", { name: "Scan" }))
    expect(alert).toHaveBeenCalledWith("Invalid server URL in QR code: not a url")
    expect(setToken).not.toHaveBeenCalled()
    expect(screen.getByRole("dialog", { name: "Scan QR code" })).toBeVisible()
  })

  it("opens the scanner from the Pair this browser card and closes it", () => {
    renderPage("/settings#pair-browser")
    expect(screen.queryByRole("dialog", { name: "Scan QR code" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Scan QR code" }))
    fireEvent.click(screen.getByRole("button", { name: "Close scanner" }))
    expect(screen.queryByRole("dialog", { name: "Scan QR code" })).toBeNull()
  })

  it("says when the configuration lists could not load, and retries them", async () => {
    let lists = 0
    mockedApiFetch.mockImplementation(async (_base, path) => {
      if (path === "/api/config/settings") return Response.json({ settings: [] })
      if (path === "/api/config/lists") { lists++; return new Response("{}", { status: 500 }) }
      return new Response("{}", { status: 404 })
    })
    renderPage("/settings#system")
    expect(await screen.findByText(/Could not load configuration lists/)).toBeVisible()
    const before = lists
    fireEvent.click(screen.getByRole("button", { name: "Retry lists" }))
    await waitFor(() => expect(lists).toBeGreaterThan(before))
  })
})
