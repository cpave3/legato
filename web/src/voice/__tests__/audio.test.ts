import { afterEach, describe, expect, it, vi } from "vitest"
import { microphoneAudio } from "../audio"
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
