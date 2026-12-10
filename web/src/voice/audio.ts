import { apiFetch } from "../lib/api"
import { appShell, hasMicrophone, microphone, type Microphone } from "../lib/microphone"
import type { AudioPort } from "./session"

// The Reeve's conversation: the microphone from ../lib/microphone (the app's
// stream, else the browser's), and the Reeve's lines played by the page.

// LinePlayer plays the Reeve's lines with an <audio> element, fetching
// each with the server's token: a page cannot add a header to <audio src>.
// stop also cancels a line still downloading.
class LinePlayer {
  private audio: HTMLAudioElement | null = null
  private done: (() => void) | null = null
  private download: AbortController | null = null
  private generation = 0
  private baseUrl: string
  constructor(baseUrl: string) { this.baseUrl = baseUrl }

  async play(url: string): Promise<void> {
    this.stop()
    const mine = ++this.generation
    const download = new AbortController()
    this.download = download
    let src = ""
    try {
      const res = await apiFetch(this.baseUrl, url, { signal: download.signal })
      if (!res.ok) throw new Error(`line: ${res.status}`)
      const blob = await res.blob()
      if (mine !== this.generation) return
      src = URL.createObjectURL(blob)
    } catch (err) {
      if (mine !== this.generation) return
      throw err
    } finally {
      if (this.download === download) this.download = null
    }
    const audio = new Audio(src)
    this.audio = audio
    try {
      await new Promise<void>((resolve) => {
        this.done = resolve
        audio.onended = () => resolve()
        audio.onerror = () => resolve()
        audio.play().catch(() => resolve())
      })
    } finally {
      URL.revokeObjectURL(src)
      if (this.audio === audio) this.audio = null
      this.done = null
    }
  }

  stop() {
    this.generation++
    this.download?.abort()
    this.download = null
    this.audio?.pause()
    this.done?.()
  }
}

// microphoneAudio is a conversation's audio: a live microphone, and lines
// played with an <audio> element.
export function microphoneAudio(baseUrl: string, mic: Microphone): AudioPort {
  const player = new LinePlayer(baseUrl)
  return {
    canPlay: true,
    startCapture: (onFrame, onStopped) => mic.start(onFrame, { onStopped: () => onStopped?.() }),
    stopCapture: () => mic.cancel(),
    play: (url) => player.play(url),
    stopPlayback: () => player.stop(),
  }
}

// canOpenMainVoice reports whether the app the page runs in can open the
// main's page with the voice sheet: the Android app can; the desktop app,
// which streams too, cannot.
export function canOpenMainVoice(): boolean {
  const app = appShell()
  return app?.platform === "android" && app.stream
}

// openMainVoice asks the app to open the main's page with the voice sheet:
// a worker's page cannot talk to the main's Reeve.
export function openMainVoice(): boolean {
  const app = appShell()
  if (!app || !canOpenMainVoice()) return false
  app.post({ legatoShell: "open-voice" })
  return true
}

// voiceAudio is the audio a page can hold a conversation with; null when
// it has no live microphone.
export function voiceAudio(baseUrl: string): AudioPort | null {
  if (!hasMicrophone({ live: true })) return null
  return microphoneAudio(baseUrl, microphone({ live: true }))
}
