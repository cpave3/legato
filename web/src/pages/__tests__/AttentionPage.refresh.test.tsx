import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { MemoryRouter } from "react-router-dom"
import { afterEach, expect, it, vi } from "vitest"
import { AttentionPage } from "../AttentionPage"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../../lib/api", () => ({ apiFetch }))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useSettings", () => ({ useSettings: () => ({ data: {} }) }))
vi.mock("../../hooks/useWebSocket", () => ({ useWebSocket: () => ({ subscribe: () => () => {} }) }))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  apiFetch.mockReset()
})

it("shows when Attention last read successfully, keeps that time after a failed refresh, and can retry", async () => {
  const firstRead = Date.parse("2026-12-06T10:00:00Z")
  const secondRead = firstRead + 60_000
  const clock = vi.spyOn(Date, "now").mockReturnValue(firstRead)
  const response = () => new Response(JSON.stringify({ items: [] }))
  apiFetch.mockResolvedValueOnce(response())
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const page = render(<QueryClientProvider client={client}><MemoryRouter><AttentionPage /></MemoryRouter></QueryClientProvider>)
  const header = within(screen.getByRole("banner"))

  expect(await header.findByText(/^Updated /)).toHaveAttribute("title", new Date(firstRead).toLocaleString())
  expect(screen.getByText("Nothing waits for you")).toBeInTheDocument()

  clock.mockReturnValue(secondRead)
  let finish!: (response: Response) => void
  apiFetch.mockImplementationOnce(() => new Promise<Response>((resolve) => { finish = resolve }))
  fireEvent.click(header.getByRole("button", { name: "Refresh" }))
  expect(await header.findByRole("button", { name: "Refreshing" })).toBeDisabled()
  expect(header.getByRole("button", { name: "Refreshing" })).toHaveAttribute("aria-busy", "true")
  expect(header.getByText(/^Updated /)).toHaveAttribute("title", new Date(firstRead).toLocaleString())
  await act(async () => finish(response()))
  expect(await header.findByRole("button", { name: "Refresh" })).toBeEnabled()
  expect(header.getByText(/^Updated /)).toHaveAttribute("title", new Date(secondRead).toLocaleString())

  clock.mockReturnValue(secondRead + 60_000)
  apiFetch.mockResolvedValueOnce(new Response("Attention unavailable", { status: 503 }))
  fireEvent.click(header.getByRole("button", { name: "Refresh" }))
  expect(await screen.findByRole("alert")).toHaveTextContent("Could not load Attention: Attention unavailable")
  expect(screen.getByText("Showing the last successful request. Items may have changed.")).toBeInTheDocument()
  expect(header.getByText(/^Updated /)).toHaveAttribute("title", new Date(secondRead).toLocaleString())
  expect(header.getByRole("button", { name: "Refresh" })).toBeEnabled()

  apiFetch.mockResolvedValueOnce(response())
  fireEvent.click(screen.getByRole("button", { name: "Retry" }))
  expect(await screen.findByText("Nothing waits for you")).toBeInTheDocument()
  expect(header.getByText(/^Updated /)).toHaveAttribute("title", new Date(secondRead + 60_000).toLocaleString())
  expect(apiFetch.mock.calls.map((call) => call.slice(0, 2))).toEqual(Array.from({ length: 4 }, () => ["", "/api/attention"]))
  page.unmount()
  client.clear()
})
