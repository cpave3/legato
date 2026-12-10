import { renderHook, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { RoomVoice } from "../../../lib/knowledgeRooms"
import type { RoomSocket } from "../roomSocket"
import { useRoomMic } from "../roomHooks"

// The room's open mic gets the microphone as dictation does
// (lib/microphone.ts): the desktop app's stream there, where WebKitGTK
// refuses getUserMedia (LEG-1054).

const posted: Record<string, unknown>[] = []
const appSays = (detail: Record<string, unknown>) => window.dispatchEvent(new CustomEvent("legato:shell-voice", { detail }))

function room() {
  const sent: unknown[] = []
  const audio: ArrayBuffer[] = []
  const socket = { current: { send: (msg: unknown) => sent.push(msg), sendAudio: (pcm: ArrayBuffer) => audio.push(pcm) } as unknown as RoomSocket }
  const heard: RoomVoice[] = []
  const onVoice = { current: (voice: RoomVoice) => { heard.push(voice) } }
  return { sent, audio, socket, heard, onVoice }
}

afterEach(() => {
  posted.length = 0
  delete (window as { legatoShell?: unknown }).legatoShell
  delete (window as { ReactNativeWebView?: unknown }).ReactNativeWebView
  vi.unstubAllGlobals()
})

describe("the room's open mic", () => {
  it("streams the desktop app's microphone, and asks the room to listen once it records", async () => {
    const getUserMedia = vi.fn()
    vi.stubGlobal("navigator", { ...navigator, mediaDevices: { getUserMedia } })
    Object.assign(window, {
      legatoShell: { voice: 1, voiceStream: 1, app: "desktop", key: "k" },
      ReactNativeWebView: { postMessage: (data: string) => posted.push(JSON.parse(data)) },
    })
    const r = room()
    const { unmount } = renderHook(() => useRoomMic(true, r.socket, r.onVoice))

    expect(posted).toEqual([{ legatoShell: "voice-stream", action: "start", key: "k" }])
    expect(r.sent).toEqual([])
    appSays({ type: "stream-started" })
    await waitFor(() => expect(r.sent).toEqual([{ type: "voice", on: true }]))
    appSays({ type: "frame", data: btoa("\x01\x00\x02\x00") })
    expect(r.audio.map((pcm) => [...new Int16Array(pcm)])).toEqual([[1, 2]])
    expect(getUserMedia).not.toHaveBeenCalled()

    unmount()
    expect(posted.at(-1)).toEqual({ legatoShell: "voice-stream", action: "stop", key: "k" })
    expect(r.sent.at(-1)).toEqual({ type: "voice", on: false })
    expect(r.heard).toEqual([])
  })

  it("says where to allow the microphone when the browser refuses it", async () => {
    vi.stubGlobal("navigator", { ...navigator, mediaDevices: { getUserMedia: vi.fn().mockRejectedValue(new DOMException("refused", "NotAllowedError")) } })
    const r = room()
    renderHook(() => useRoomMic(true, r.socket, r.onVoice))

    await waitFor(() => expect(r.heard).toHaveLength(1))
    expect(r.heard[0]).toEqual({ kind: "mic_failed", text: expect.stringMatching(/Allow it in the site's settings/) })
    expect(r.sent).toEqual([])
  })

  it("says why the app's stream stopped", async () => {
    Object.assign(window, {
      legatoShell: { voiceStream: 1, app: "desktop", key: "k" },
      ReactNativeWebView: { postMessage: (data: string) => posted.push(JSON.parse(data)) },
    })
    const r = room()
    renderHook(() => useRoomMic(true, r.socket, r.onVoice))
    appSays({ type: "stream-started" })
    await waitFor(() => expect(r.sent).toHaveLength(1))
    appSays({ type: "error", message: "parecord stopped recording: no such device" })
    appSays({ type: "stream-stopped" })

    expect(r.heard).toEqual([{ kind: "mic_failed", text: "the microphone stopped: parecord stopped recording: no such device" }])
  })
})
