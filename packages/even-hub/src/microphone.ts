import { AudioInputSource } from "@evenrealities/even_hub_sdk"
import type { Dictation } from "./agent"
import type { TranscriptResult } from "./legato"
import type { App } from "./context"
import type { Speaking } from "./state"

// The longest message it records. The sound kept is cut at a minute's worth
// (16 kHz mono s16le) however fast it comes (the simulator's null microphone
// sends it as fast as it can), so a message always fits what the Legato app
// takes.
const MAX_RECORDING_S = 60
const MAX_RECORDING_BYTES = MAX_RECORDING_S * 16_000 * 2

// The glasses' microphone: the sound while a view listens, and the clock of it.
export class Microphone {
  readonly #app: Omit<App, "microphone">
  #recording: Uint8Array[] = []
  #recorded = 0
  #ticker: ReturnType<typeof setInterval> | undefined

  constructor(app: Omit<App, "microphone">) {
    this.#app = app
  }

  // Keeps the sound of the recording going.
  hear(pcm: Uint8Array): void {
    if (this.#recorded >= MAX_RECORDING_BYTES) return
    const chunk = pcm.subarray(0, MAX_RECORDING_BYTES - this.#recorded)
    this.#recording.push(chunk)
    this.#recorded += chunk.length
  }

  async stop(): Promise<void> {
    clearInterval(this.#ticker)
    this.#ticker = undefined
    await this.#app.bridge.audioControl(false)
  }

  async listen(open: Speaking): Promise<void> {
    const { state, bridge, show, enqueue } = this.#app
    this.#recording = []
    this.#recorded = 0
    open.dictation = { step: "listening", seconds: 0 }
    await show()
    if (!(await bridge.audioControl(true, AudioInputSource.Glasses))) {
      open.dictation = { step: "problem", problem: "The microphone didn't start." }
      return show()
    }
    const started = Date.now()
    this.#ticker = setInterval(
      () =>
        void enqueue(async () => {
          if (state.view !== open || open.dictation?.step !== "listening") return
          const seconds = Math.floor((Date.now() - started) / 1000)
          if (seconds >= MAX_RECORDING_S) return this.finish(open)
          open.dictation = { step: "listening", seconds }
          await show()
        }),
      1000,
    )
  }

  // Stops listening, and has Legato turn what was heard into words.
  async finish(open: Speaking): Promise<void> {
    const { state, legato, show, enqueue } = this.#app
    await this.stop()
    const pcm = joined(this.#recording)
    if (!pcm.length) {
      open.dictation = { step: "problem", problem: "Heard nothing." }
      return show()
    }
    this.#recording = []
    const asked: Dictation = { step: "transcribing" }
    open.dictation = asked
    await show()
    // Outside the queue, so a double tap drops the message at once and reads
    // go on; the words come back through it, and only to the same page.
    const failed: TranscriptResult = { ok: false, problem: "Transcription failed." }
    void legato.transcribe(state.at, pcm).catch(() => failed).then((heard) =>
      enqueue(async () => {
        if (state.view !== open || open.dictation !== asked) return
        open.dictation = heard.ok ? { step: "review", text: heard.text } : { step: "problem", problem: heard.problem }
        await show()
      }),
    )
  }
}

function joined(chunks: Uint8Array[]): Uint8Array {
  const all = new Uint8Array(chunks.reduce((n, chunk) => n + chunk.length, 0))
  let at = 0
  for (const chunk of chunks) {
    all.set(chunk, at)
    at += chunk.length
  }
  return all
}
