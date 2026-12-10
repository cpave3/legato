import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { VoiceRecorder } from "../VoiceRecorder"

const mockFetch = vi.fn()
vi.stubGlobal("fetch", mockFetch)

afterEach(cleanup)

beforeEach(() => {
  mockFetch.mockReset()
  mockFetch.mockResolvedValue({ ok: true, status: 200, json: async () => ({ text: "dictated question" }) })
  const track = { stop: vi.fn(), addEventListener: vi.fn() }
  vi.stubGlobal("AudioContext", class {
    sampleRate = 16000
    destination = {}
    createMediaStreamSource() { return { connect: vi.fn(), disconnect: vi.fn() } }
    // A tenth of a second of sound as soon as the microphone is wired.
    createScriptProcessor() {
      const processor = {
        onaudioprocess: null as ((ev: unknown) => void) | null,
        connect: vi.fn(() => processor.onaudioprocess?.({ inputBuffer: { getChannelData: () => new Float32Array(1600).fill(0.1) } })),
        disconnect: vi.fn(),
      }
      return processor
    }
    close() { return Promise.resolve() }
  })
  Object.defineProperty(navigator, "mediaDevices", {
    configurable: true,
    value: { getUserMedia: vi.fn().mockResolvedValue({ getTracks: () => [track] }) },
  })
})

describe("VoiceRecorder", () => {
  it("returns transcription without requesting agent delivery", async () => {
    const onTranscription = vi.fn()
    render(<VoiceRecorder baseUrl="" transcriptionOnly onTranscription={onTranscription} />)

    const dictate = screen.getByRole("button", { name: "Voice dictation" })
    expect(dictate.className).toContain("size-11")
    expect(dictate.className).toContain("self-center")
    fireEvent.click(dictate)
    await screen.findByTitle("Click to add transcription")
    fireEvent.click(screen.getByTitle("Click to add transcription"))

    await waitFor(() => expect(onTranscription).toHaveBeenCalledWith("dictated question"))
    expect(mockFetch).toHaveBeenCalledWith("/api/voice/transcribe", expect.objectContaining({
      body: expect.stringContaining('"transcription_only":true'),
    }))
  })
})
