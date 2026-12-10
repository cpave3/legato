import { afterEach, describe, expect, it, vi } from "vitest"
import { MicrophoneError, Resampler, microphone, transcriberWav } from "../microphone"

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((r, j) => { resolve = r; reject = j })
  return { promise, resolve, reject }
}

class Track extends EventTarget {
  stop = vi.fn()
}

function stubBrowser({ state = "running", sourceFails = false, waking }: { state?: string; sourceFails?: boolean; waking?: Promise<void> } = {}) {
  const track = new Track()
  const stream = { getTracks: () => [track], getAudioTracks: () => [track] } as unknown as MediaStream
  const pending = deferred<MediaStream>()
  const getUserMedia = vi.fn(() => pending.promise)
  vi.stubGlobal("navigator", { ...navigator, mediaDevices: { getUserMedia } })
  const contexts: FakeContext[] = []
  const processors: { onaudioprocess: ((ev: unknown) => void) | null }[] = []
  class FakeContext {
    sampleRate = 16000
    destination = {}
    state = state
    closed = false
    resume = vi.fn(async () => { await waking; this.state = "running" })
    constructor() { contexts.push(this) }
    createMediaStreamSource() {
      if (sourceFails) throw new Error("NotSupportedError")
      return { connect: () => {}, disconnect: () => {} }
    }
    createScriptProcessor() {
      const p = { connect: () => {}, disconnect: () => {}, onaudioprocess: null }
      processors.push(p)
      return p
    }
    close() { this.closed = true; return Promise.resolve() }
  }
  vi.stubGlobal("AudioContext", FakeContext)
  const speak = (samples: number[]) => processors[0].onaudioprocess?.({ inputBuffer: { getChannelData: () => Float32Array.from(samples) } })
  return { track, stream, contexts, getUserMedia, speak, grant: () => pending.resolve(stream), refuse: (name: string) => pending.reject(new DOMException("refused", name)) }
}

// The Legato app the page runs in: what it says of itself, and what the
// page posts to it.
const posted: Record<string, unknown>[] = []
function inApp(shell: Record<string, unknown>) {
  Object.assign(window, {
    legatoShell: { key: "page-key", ...shell },
    ReactNativeWebView: { postMessage: (data: string) => posted.push(JSON.parse(data)) },
  })
}
const appSays = (detail: Record<string, unknown>) => window.dispatchEvent(new CustomEvent("legato:shell-voice", { detail }))
const base64 = (samples: number[]) => btoa(String.fromCharCode(...new Uint8Array(Int16Array.from(samples).buffer)))

afterEach(() => {
  posted.length = 0
  delete (window as { legatoShell?: unknown }).legatoShell
  delete (window as { ReactNativeWebView?: unknown }).ReactNativeWebView
  vi.unstubAllGlobals()
})

describe("which microphone a page gets", () => {
  it("takes the app's stream over its whole recording and the browser's, in the desktop app and the Android app", () => {
    stubBrowser()
    inApp({ voice: 1, voiceStream: 1, app: "desktop" })
    expect(microphone()).toMatchObject({ source: "app-stream", platform: "desktop", live: true })
    inApp({ voice: 1, voiceStream: 1 })
    expect(microphone({ live: true })).toMatchObject({ source: "app-stream", platform: "android", live: true })
  })

  it("dictates with an older app's whole recording, but never listens with it", () => {
    stubBrowser()
    inApp({ voice: 1, mcp: 1 })
    expect(microphone()).toMatchObject({ source: "app-recording", platform: "desktop", live: false })
    expect(microphone({ live: true })).toMatchObject({ source: "browser", platform: "desktop" })
  })

  it("uses the browser's microphone outside the app", () => {
    stubBrowser()
    expect(microphone({ live: true })).toMatchObject({ source: "browser", platform: "browser", live: true })
  })

  it("has none on a page served over plain HTTP, and says why", async () => {
    vi.stubGlobal("navigator", { ...navigator, mediaDevices: undefined })
    const mic = microphone()
    expect(mic.source).toBe("none")
    const err = await mic.start(() => {}).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(MicrophoneError)
    expect(err).toMatchObject({ code: "unavailable", platform: "browser" })
    expect((err as Error).message).toMatch(/HTTPS/)
  })
})

describe("the app's stream", () => {
  it("starts when the app says so, and hands on each frame with its level", async () => {
    inApp({ voice: 1, voiceStream: 1, app: "desktop" })
    const mic = microphone({ live: true })
    const frames: number[][] = []
    const started = mic.start((pcm, level) => { frames.push([...new Int16Array(pcm)]); expect(level).toBeGreaterThan(0) })
    expect(posted).toEqual([{ legatoShell: "voice-stream", action: "start", key: "page-key" }])
    appSays({ type: "stream-started" })
    await started
    appSays({ type: "frame", data: base64([1000, -1000]) })
    expect(frames).toEqual([[1000, -1000]])
    mic.cancel()
  })

  it("rejects a start the app refuses, in the app's words", async () => {
    inApp({ voiceStream: 1 })
    const started = microphone({ live: true }).start(() => {})
    appSays({ type: "error", message: "Legato may not use the microphone. Allow it in the app's settings." })
    await expect(started).rejects.toMatchObject({ code: "failed", platform: "android", message: "Legato may not use the microphone. Allow it in the app's settings." })
  })

  it("waits for the app to stop, so no frame is lost", async () => {
    inApp({ voiceStream: 1, app: "desktop" })
    const mic = microphone({ live: true })
    const frames: number[] = []
    const started = mic.start((pcm) => frames.push(new Int16Array(pcm).length))
    appSays({ type: "stream-started" })
    await started
    let done = false
    const stopped = mic.stop().then(() => { done = true })
    expect(posted.at(-1)).toEqual({ legatoShell: "voice-stream", action: "stop", key: "page-key" })
    appSays({ type: "frame", data: base64([1, 2, 3]) })
    await Promise.resolve()
    expect(done).toBe(false)
    appSays({ type: "stream-stopped" })
    await stopped
    expect(frames).toEqual([3])
  })

  it("says why the stream stopped by itself", async () => {
    inApp({ voiceStream: 1, app: "desktop" })
    const onStopped = vi.fn()
    const started = microphone({ live: true }).start(() => {}, { onStopped })
    appSays({ type: "stream-started" })
    await started
    appSays({ type: "error", message: "parecord stopped recording: no such device" })
    appSays({ type: "stream-stopped" })
    expect(onStopped).toHaveBeenCalledWith("parecord stopped recording: no such device")
  })

  it("hears nothing more once cancelled", async () => {
    inApp({ voiceStream: 1 })
    const mic = microphone({ live: true })
    const onFrame = vi.fn()
    const onStopped = vi.fn()
    const started = mic.start(onFrame, { onStopped })
    appSays({ type: "stream-started" })
    await started
    mic.cancel()
    appSays({ type: "frame", data: base64([1]) })
    appSays({ type: "stream-stopped" })
    expect(onFrame).not.toHaveBeenCalled()
    expect(onStopped).not.toHaveBeenCalled()
  })
})

describe("an older app's whole recording", () => {
  it("hands on the desktop app's WAV as frames when it stops, with levels as it records", async () => {
    inApp({ voice: 1, mcp: 1 })
    const mic = microphone()
    const frames: number[][] = []
    const onLevel = vi.fn()
    const started = mic.start((pcm) => frames.push([...new Int16Array(pcm)]), { onLevel })
    expect(posted).toEqual([{ legatoShell: "voice", action: "start", key: "page-key" }])
    appSays({ type: "started" })
    await started
    appSays({ type: "level", level: 0.4 })
    expect(onLevel).toHaveBeenCalledWith(0.4)
    const stopped = mic.stop()
    expect(posted.at(-1)).toEqual({ legatoShell: "voice", action: "stop", key: "page-key" })
    appSays({ type: "audio", data: btoa(String.fromCharCode(...wav([5, -5]))), mime: "audio/wav" })
    await stopped
    expect(frames).toEqual([[5, -5]])
  })

  it("rejects the stop when the app could not record", async () => {
    inApp({ voice: 1 })
    const mic = microphone()
    const started = mic.start(() => {})
    appSays({ type: "started" })
    await started
    const stopped = mic.stop()
    appSays({ type: "error", message: "Nothing was recorded." })
    await expect(stopped).rejects.toMatchObject({ code: "failed", message: "Nothing was recorded." })
  })
})

describe("the browser's microphone", () => {
  it("says where to allow it when the browser refuses it", async () => {
    const browser = stubBrowser()
    const started = microphone({ live: true }).start(() => {})
    browser.refuse("NotAllowedError")
    await expect(started).rejects.toMatchObject({ code: "denied", platform: "browser", message: expect.stringMatching(/site's settings/) })
  })

  // The desktop app's WebKitGTK refuses getUserMedia: the app records in its
  // place, so a refusal there means the app could not.
  it("says what the desktop app needs when its page falls back to the browser and is refused", async () => {
    const noRecorder = stubBrowser()
    inApp({ app: "desktop" })
    const started = microphone({ live: true }).start(() => {})
    noRecorder.refuse("NotAllowedError")
    await expect(started).rejects.toMatchObject({ code: "denied", platform: "desktop", message: expect.stringMatching(/parecord or arecord/) })

    const oldApp = stubBrowser()
    inApp({ voice: 1, mcp: 1 })
    const again = microphone({ live: true }).start(() => {})
    oldApp.refuse("NotAllowedError")
    await expect(again).rejects.toMatchObject({ platform: "desktop", message: expect.stringMatching(/Update the app/) })
  })

  // The desktop app records only on Linux: on a Mac its web view's own
  // microphone is the one, and macOS is where it is allowed.
  it("says where a Mac allows the desktop app the microphone", async () => {
    const mac = stubBrowser()
    inApp({ app: "desktop", os: "macos" })
    const started = microphone({ live: true }).start(() => {})
    mac.refuse("NotAllowedError")
    await expect(started).rejects.toMatchObject({ code: "denied", platform: "desktop", message: expect.stringMatching(/System Settings/) })
    await expect(started).rejects.not.toMatchObject({ message: expect.stringMatching(/parecord/) })
  })

  it("asks for HTTPS, not a recorder, when the Mac app's page has no microphone", async () => {
    vi.stubGlobal("navigator", { ...navigator, mediaDevices: undefined })
    inApp({ app: "desktop", os: "macos" })
    const mic = microphone({ live: true })
    expect(mic.source).toBe("none")
    await expect(mic.start(() => {})).rejects.toMatchObject({ code: "unavailable", message: expect.stringMatching(/HTTPS/) })
  })

  it("leaves the microphone closed when stopped while the audio is waking", async () => {
    const resumed = deferred<void>()
    const browser = stubBrowser({ state: "suspended", waking: resumed.promise })
    const mic = microphone({ live: true })
    const started = mic.start(() => {})
    browser.grant()
    await vi.waitFor(() => expect(browser.contexts[0]?.resume).toHaveBeenCalled())
    mic.cancel()
    resumed.resolve()
    await expect(started).rejects.toMatchObject({ code: "failed" })
    expect(browser.track.stop).toHaveBeenCalled()
    expect(browser.contexts[0].closed).toBe(true)
  })

  it("tells a microphone in use from one that is missing", async () => {
    const busy = stubBrowser()
    const one = microphone({ live: true }).start(() => {})
    busy.refuse("NotReadableError")
    await expect(one).rejects.toMatchObject({ code: "busy" })
    const missing = stubBrowser()
    const two = microphone({ live: true }).start(() => {})
    missing.refuse("NotFoundError")
    await expect(two).rejects.toMatchObject({ code: "unavailable" })
  })

  it("hands on what is left of the last frame when stopped", async () => {
    const browser = stubBrowser()
    const mic = microphone()
    const frames: number[] = []
    const started = mic.start((pcm) => frames.push(new Int16Array(pcm).length))
    browser.grant()
    await started
    browser.speak(new Array(2000).fill(0.1))
    expect(frames).toEqual([1600])
    await mic.stop()
    expect(frames).toEqual([1600, 400])
    expect(browser.track.stop).toHaveBeenCalled()
  })

  it("releases a microphone granted after capture was stopped", async () => {
    const browser = stubBrowser()
    const mic = microphone({ live: true })
    const started = mic.start(() => {})
    mic.cancel()
    browser.grant()
    await expect(started).rejects.toBeInstanceOf(MicrophoneError)
    expect(browser.track.stop).toHaveBeenCalled()
  })

  it("releases the microphone when setting up the audio fails", async () => {
    const browser = stubBrowser({ sourceFails: true })
    const started = microphone({ live: true }).start(() => {})
    browser.grant()
    await expect(started).rejects.toBeInstanceOf(MicrophoneError)
    expect(browser.track.stop).toHaveBeenCalled()
    expect(browser.contexts.every((c) => c.closed)).toBe(true)
  })

  it("resumes an audio context the browser started suspended", async () => {
    const browser = stubBrowser({ state: "suspended" })
    const started = microphone({ live: true }).start(() => {})
    browser.grant()
    await started
    expect(browser.contexts[0].resume).toHaveBeenCalled()
  })

  it("says so when the microphone's track ends", async () => {
    const browser = stubBrowser()
    const onStopped = vi.fn()
    const started = microphone({ live: true }).start(() => {}, { onStopped })
    browser.grant()
    await started
    browser.track.dispatchEvent(new Event("ended"))
    expect(onStopped).toHaveBeenCalled()
  })
})

// A WAV of 16 kHz mono 16-bit samples, as the desktop app records.
function wav(samples: number[]): Uint8Array {
  const view = new DataView(new ArrayBuffer(44 + samples.length * 2))
  const text = (at: number, s: string) => [...s].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)))
  text(0, "RIFF"); view.setUint32(4, 36 + samples.length * 2, true); text(8, "WAVE")
  text(12, "fmt "); view.setUint32(16, 16, true); view.setUint16(20, 1, true); view.setUint16(22, 1, true)
  view.setUint32(24, 16000, true); view.setUint32(28, 32000, true); view.setUint16(32, 2, true); view.setUint16(34, 16, true)
  text(36, "data"); view.setUint32(40, samples.length * 2, true)
  samples.forEach((s, i) => view.setInt16(44 + i * 2, s, true))
  return new Uint8Array(view.buffer)
}

describe("transcriberWav", () => {
  it("reads 16 kHz mono 16-bit PCM and nothing else", () => {
    expect([...transcriberWav(wav([1, -2, 3]))!]).toEqual([1, -2, 3])
    const other = wav([1])
    new DataView(other.buffer).setUint32(24, 44100, true)
    expect(transcriberWav(other)).toBeNull()
  })
})

function sine(freq: number, rate: number, seconds: number): Float32Array {
  const out = new Float32Array(Math.round(rate * seconds))
  for (let i = 0; i < out.length; i++) out[i] = 0.5 * Math.sin((2 * Math.PI * freq * i) / rate)
  return out
}

function rms(samples: Float32Array, skip = 0): number {
  let sum = 0
  for (let i = skip; i < samples.length; i++) sum += samples[i] * samples[i]
  return Math.sqrt(sum / (samples.length - skip))
}

function resample(from: number, input: Float32Array, chunk: number): Float32Array {
  const r = new Resampler(from, 16000)
  const parts: Float32Array[] = []
  for (let at = 0; at < input.length; at += chunk) parts.push(r.push(input.subarray(at, at + chunk)))
  const out = new Float32Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) { out.set(p, at); at += p.length }
  return out
}

describe("Resampler", () => {
  it("keeps speech-band sound at 16 kHz", () => {
    const out = resample(48000, sine(1000, 48000, 1), 2048)
    expect(Math.abs(out.length - 16000)).toBeLessThanOrEqual(1)
    expect(rms(out, 160)).toBeGreaterThan(0.33)
  })

  it("filters out sound above 8 kHz instead of folding it into speech", () => {
    // Taking every third sample would turn 12 kHz into a 4 kHz tone at full level.
    const out = resample(48000, sine(12000, 48000, 1), 2048)
    expect(rms(out, 160)).toBeLessThan(0.05)
  })

  it("resamples a rate that is not a multiple of 16 kHz, and chunking changes nothing", () => {
    const input = sine(440, 44100, 1)
    const a = resample(44100, input, 2048)
    const b = resample(44100, input, 777)
    expect(Math.abs(a.length - 16000)).toBeLessThanOrEqual(1)
    expect(b.length).toBe(a.length)
    for (let i = 0; i < a.length; i++) expect(b[i]).toBeCloseTo(a[i], 6)
  })
})

