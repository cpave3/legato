import { describe, it, expect, vi, afterEach, beforeEach } from "vitest"
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { LocalVoiceStatus } from "../../lib/localVoice"

const mockFetch = vi.fn()
const mockSetUp = vi.fn()
const mockRemove = vi.fn()
vi.mock("../../lib/localVoice", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/localVoice")>()),
  fetchLocalVoice: (...a: unknown[]) => mockFetch(...a),
  setUpLocalVoice: (...a: unknown[]) => mockSetUp(...a),
  removeLocalVoice: (...a: unknown[]) => mockRemove(...a),
}))

import { LocalVoiceSettings } from "../settings/LocalVoiceSettings"

const plan = { model: "transcribe-2-nano", quant: "q8_0", accelerator: "cpu", requested: "auto", download_bytes: 550_268_095 }

function status(over: Partial<LocalVoiceStatus>): LocalVoiceStatus {
  return {
    active: true, plan, installed: false, disk_bytes: 0,
    setup: { running: false },
    runtime: { backend: "local", model: "transcribe-2-nano", quant: "q8_0", accelerator: "cpu", state: "not_set_up", detail: "local transcription is not set up" },
    ...over,
  }
}

function show() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><LocalVoiceSettings baseUrl="http://legato" /></QueryClientProvider>)
}

describe("LocalVoiceSettings", () => {
  beforeEach(() => { mockFetch.mockReset(); mockSetUp.mockReset(); mockRemove.mockReset() })
  afterEach(cleanup)

  it("offers the setup with what it would download, and starts it", async () => {
    mockFetch.mockResolvedValue(status({}))
    mockSetUp.mockResolvedValue(status({ setup: { running: true, step: "Downloading cohere-transcribe-2-nano-q8_0.gguf", files: [{ name: "a", done: 275_134_048, total: 550_268_095 }] } }))
    show()
    expect((await screen.findByTestId("local-voice-state")).textContent).toBe("Not set up: dictation fails until you set it up.")
    expect(screen.getByText(/525 MB to download/)).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Set up local transcription" }))
    await waitFor(() => expect(mockSetUp).toHaveBeenCalledWith("http://legato"))
    const bar = await screen.findByRole("progressbar", { name: "Download progress" })
    expect(bar.getAttribute("aria-valuenow")).toBe("50")
    expect(screen.getByText("262 MB of 525 MB (50%)")).toBeTruthy()
  })

  it("says the model runs, and on the CPU when the GPU failed", async () => {
    mockFetch.mockResolvedValue(status({ installed: true, disk_bytes: 600_000_000, runtime: { backend: "local", model: "transcribe-2", quant: "q8_0", accelerator: "cpu", state: "ready", fallback: true } }))
    show()
    expect((await screen.findByTestId("local-voice-state")).textContent).toBe("Running transcribe-2 q8_0 on cpu, on the CPU because the GPU runtime failed to start.")
    expect(screen.queryByRole("button", { name: "Set up local transcription" })).toBeNull()
  })

  it("tells you to switch the backend when it is set up but Wyoming transcribes", async () => {
    mockFetch.mockResolvedValue(status({ active: false, installed: true, disk_bytes: 600_000_000 }))
    show()
    expect((await screen.findByTestId("local-voice-state")).textContent).toMatch(/Set Transcription to local and restart Legato/)
  })

  it("removes after a confirmation and says what it freed", async () => {
    mockFetch.mockResolvedValue(status({ installed: true, disk_bytes: 600_000_000, runtime: { backend: "local", state: "ready" } }))
    mockRemove.mockResolvedValue(600_000_000)
    show()
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }))
    fireEvent.click(await screen.findByRole("button", { name: "Remove local transcription" }))
    await waitFor(() => expect(mockRemove).toHaveBeenCalled())
    expect((await screen.findByText(/Removed, freeing/)).textContent).toBe("Removed, freeing 572 MB.")
  })

  it("shows a failed setup next to its source", async () => {
    mockFetch.mockResolvedValue(status({ setup: { running: false, error: "installing the model: cohere-transcribe-2-nano-q8_0.gguf: the download does not match its pinned SHA-256" } }))
    show()
    expect((await screen.findByText(/Could not set up local transcription/)).textContent).toMatch(/does not match its pinned SHA-256/)
  })
})
