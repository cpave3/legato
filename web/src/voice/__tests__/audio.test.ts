import { afterEach, describe, expect, it, vi } from "vitest"
import { canOpenMainVoice, microphoneAudio, openMainVoice } from "../audio"
import { microphone } from "../../lib/microphone"

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => { resolve = r })
  return { promise, resolve }
}

describe("the conversation's audio", () => {
  afterEach(() => vi.unstubAllGlobals())

  it("does not play a line whose download was stopped", async () => {
    const download = deferred<Response>()
    vi.stubGlobal("fetch", vi.fn(() => download.promise))
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: () => {} }))
    const play = vi.spyOn(HTMLMediaElement.prototype, "play")
    const audio = microphoneAudio("", microphone({ live: true }))
    const done = audio.play("/api/reeve/voice/lines/a")
    audio.stopPlayback()
    download.resolve(new Response(new Blob(["ID3"]), { status: 200 }))
    await done
    expect(play).not.toHaveBeenCalled()
    play.mockRestore()
  })

})

// Only the Android app opens the main's page for a worker's: the desktop
// app streams too, but has no such page to open.
describe("opening the main's voice", () => {
  afterEach(() => {
    delete (window as { legatoShell?: unknown }).legatoShell
    delete (window as { ReactNativeWebView?: unknown }).ReactNativeWebView
  })
  const inApp = (shell: Record<string, unknown>) => {
    const posted: unknown[] = []
    Object.assign(window, {
      legatoShell: { key: "k", voice: 1, voiceStream: 1, ...shell },
      ReactNativeWebView: { postMessage: (d: string) => posted.push(JSON.parse(d)) },
    })
    return posted
  }

  it("is offered in the Android app", () => {
    const posted = inApp({})
    expect(canOpenMainVoice()).toBe(true)
    expect(openMainVoice()).toBe(true)
    expect(posted).toEqual([{ legatoShell: "open-voice", key: "k" }])
  })

  it("is not offered in the desktop app", () => {
    const posted = inApp({ app: "desktop", os: "linux" })
    expect(canOpenMainVoice()).toBe(false)
    expect(openMainVoice()).toBe(false)
    expect(posted).toEqual([])
  })
})
