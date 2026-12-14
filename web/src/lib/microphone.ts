// The microphone, wherever the web UI runs: one module for every page that
// listens (dictation in a message box, the Reeve's conversation, a
// knowledge room's open mic), so each gets the microphone the same way and
// says the same thing when it cannot.
//
// Where it comes from, in this order:
//
//   1. The Legato app's stream (`legatoShell.voiceStream`): the Android app
//      (AudioRecord) and the desktop app (parecord or arecord) record in the
//      page's place and send it 16 kHz mono 16-bit PCM in frames of 100 ms.
//      A page served over plain HTTP has no microphone of its own, and the
//      desktop app's WebKitGTK refuses getUserMedia even over HTTPS.
//   2. The Legato app's whole recording (`legatoShell.voice`), given back
//      when it stops: what apps older than the stream offer. It is not live,
//      so an open microphone never uses it.
//   3. The browser's own microphone (getUserMedia), which needs HTTPS.
//
// Every failure is a MicrophoneError with a code and words that say what to
// do on that platform. See docs/ai/web-ui.md § The microphone.

// The audio is 16 kHz mono 16-bit PCM, in frames of about 100 ms.
export const RATE = 16000
const FRAME = 1600

export type MicrophonePlatform = "browser" | "android" | "desktop"
export type MicrophoneSource = "app-stream" | "app-recording" | "browser" | "none"

// unavailable: this page has no microphone; denied: the platform refused
// it; busy: something else holds it; failed: anything else.
export type MicrophoneErrorCode = "unavailable" | "denied" | "busy" | "failed"

export class MicrophoneError extends Error {
  readonly code: MicrophoneErrorCode
  readonly platform: MicrophonePlatform
  constructor(code: MicrophoneErrorCode, platform: MicrophonePlatform, message: string) {
    super(message)
    this.name = "MicrophoneError"
    this.code = code
    this.platform = platform
  }
}

// onFrame gets each frame and its loudness, 0 to 1.
export type OnFrame = (pcm: ArrayBuffer, level: number) => void

export interface CaptureOptions {
  // The microphone stopped by itself (the device went away, the app lost
  // it), with why when it is known. Not called after stop or cancel.
  onStopped?: (why: string) => void
  // How loud it is, for a source whose frames come only at the end.
  onLevel?: (level: number) => void
}

export interface Microphone {
  readonly source: MicrophoneSource
  readonly platform: MicrophonePlatform
  // Whether frames come as the person speaks; false for a whole recording,
  // whose frames come when it stops.
  readonly live: boolean
  // start resolves once the microphone records; it rejects with a
  // MicrophoneError.
  start(onFrame: OnFrame, options?: CaptureOptions): Promise<void>
  // stop ends the capture and resolves once its last frame has been handed
  // to onFrame; it rejects with a MicrophoneError when a whole recording
  // cannot be read.
  stop(): Promise<void>
  // cancel ends the capture and drops anything still to come.
  cancel(): void
}

// level is a frame's loudness, 0 to 1.
export function level(pcm: Int16Array): number {
  if (!pcm.length) return 0
  let sum = 0
  for (const s of pcm) sum += s * s
  const rms = Math.sqrt(sum / pcm.length)
  // -60 dBFS and below is silence, full scale is 1.
  const db = 20 * Math.log10(Math.max(rms, 1) / 32768)
  return Math.max(0, Math.min(1, (db + 60) / 60))
}

export function toPcm16(samples: Float32Array): Int16Array {
  const pcm = new Int16Array(samples.length)
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]))
    pcm[i] = s < 0 ? s * 0x8000 : s * 0x7fff
  }
  return pcm
}

// Framer cuts a stream of samples into frames of FRAME; flush hands on what
// is left.
export class Framer {
  private buf = new Int16Array(0)
  private onFrame: OnFrame
  constructor(onFrame: OnFrame) { this.onFrame = onFrame }
  push(samples: Int16Array) {
    const all = new Int16Array(this.buf.length + samples.length)
    all.set(this.buf)
    all.set(samples, this.buf.length)
    let at = 0
    for (; at + FRAME <= all.length; at += FRAME) {
      const frame = all.slice(at, at + FRAME)
      this.onFrame(frame.buffer, level(frame))
    }
    this.buf = all.slice(at)
  }
  flush() {
    if (!this.buf.length) return
    const rest = this.buf
    this.buf = new Int16Array(0)
    this.onFrame(rest.buffer, level(rest))
  }
}

// Resampler turns audio at the device's rate into 16 kHz: two low-pass
// filters at 6.5 kHz first, so sound above 8 kHz does not fold into speech,
// then linear interpolation, its phase carried from one block to the next.
export class Resampler {
  private step: number
  private filters: Biquad[]
  // Where the next output sample falls, in input samples from the last
  // sample of the previous block (index -1).
  private t = 0
  private prev = 0

  constructor(from: number, to: number) {
    this.step = from / to
    this.filters = from > to ? [new Biquad(from, 6500), new Biquad(from, 6500)] : []
  }

  push(input: Float32Array): Float32Array {
    const x = new Float32Array(input)
    for (const f of this.filters) f.run(x)
    const out: number[] = []
    let t = this.t
    while (t <= x.length - 1) {
      const i = Math.floor(t)
      const a = i < 0 ? this.prev : x[i]
      const b = x[i + 1] ?? a
      out.push(a + (b - a) * (t - i))
      t += this.step
    }
    if (x.length) {
      this.t = t - x.length
      this.prev = x[x.length - 1]
    }
    return Float32Array.from(out)
  }
}

// Biquad is a second-order Butterworth low-pass (the Audio EQ Cookbook's).
class Biquad {
  private b0: number; private b1: number; private b2: number; private a1: number; private a2: number
  private x1 = 0; private x2 = 0; private y1 = 0; private y2 = 0
  constructor(rate: number, cutoff: number) {
    const w = (2 * Math.PI * cutoff) / rate
    const alpha = Math.sin(w) / (2 * Math.SQRT1_2)
    const cos = Math.cos(w)
    const a0 = 1 + alpha
    this.b0 = (1 - cos) / 2 / a0
    this.b1 = (1 - cos) / a0
    this.b2 = this.b0
    this.a1 = (-2 * cos) / a0
    this.a2 = (1 - alpha) / a0
  }
  run(x: Float32Array) {
    for (let i = 0; i < x.length; i++) {
      const y = this.b0 * x[i] + this.b1 * this.x1 + this.b2 * this.x2 - this.a1 * this.y1 - this.a2 * this.y2
      this.x2 = this.x1; this.x1 = x[i]
      this.y2 = this.y1; this.y1 = y
      x[i] = y
    }
  }
}

// ---- The Legato app ----

// What the app tells the page it is and offers. `app` names the desktop
// app; one without it that has `mcp` is a desktop app older than `app`.
interface ShellObject { voice?: number; voiceStream?: number; key?: string; app?: string; mcp?: number; os?: string }
type ShellBridge = { postMessage?: (data: string) => void }

export interface AppShell {
  platform: "android" | "desktop"
  stream: boolean
  recording: boolean
  // os is the desktop app's system ("linux", "macos"); an older desktop
  // app does not say, and only its Linux build records.
  os?: string
  post: (msg: object) => void
}

// appShell is the Legato app the page runs in, or null in a browser.
export function appShell(): AppShell | null {
  const object = (window as { legatoShell?: ShellObject }).legatoShell
  const bridge = (window as { ReactNativeWebView?: ShellBridge }).ReactNativeWebView
  if (!object || typeof object.key !== "string" || typeof bridge?.postMessage !== "function") return null
  const key = object.key
  return {
    platform: object.app === "desktop" || object.mcp ? "desktop" : "android",
    stream: object.voiceStream === 1,
    recording: object.voice === 1,
    os: typeof object.os === "string" ? object.os : undefined,
    post: (msg) => bridge.postMessage?.(JSON.stringify({ ...msg, key })),
  }
}

// What the app says of its microphone, as `legato:shell-voice` events.
type ShellEvent =
  | { type: "stream-started" }
  | { type: "frame"; data: string }
  | { type: "stream-stopped" }
  | { type: "started" }
  | { type: "level"; level: number }
  | { type: "audio"; data: string; mime?: string }
  | { type: "cancelled" }
  | { type: "error"; message: string }

function listen(hear: (event: ShellEvent) => void): () => void {
  const listener = (ev: Event) => {
    const detail = (ev as CustomEvent<ShellEvent>).detail
    if (detail && typeof detail.type === "string") hear(detail)
  }
  window.addEventListener("legato:shell-voice", listener)
  return () => window.removeEventListener("legato:shell-voice", listener)
}

function bytesOf(base64: string): Uint8Array {
  return Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))
}

// How long stop waits for the app to say its stream has stopped.
const STOP_WAIT_MS = 1500

// appStream is the app's stream of its microphone.
function appStream(app: AppShell): Microphone {
  let unlisten: (() => void) | null = null
  let stopping: (() => void) | null = null
  let failStart: ((err: MicrophoneError) => void) | null = null
  const end = () => {
    unlisten?.()
    unlisten = null
    stopping?.()
    stopping = null
  }
  return {
    source: "app-stream",
    platform: app.platform,
    live: true,
    start(onFrame, options = {}) {
      end()
      return new Promise<void>((resolve, reject) => {
        let started = false
        let said = ""
        const begin = () => { if (!started) { started = true; failStart = null; resolve() } }
        failStart = (err) => { failStart = null; reject(err) }
        unlisten = listen((event) => {
          switch (event.type) {
            case "stream-started": begin(); break
            case "frame": {
              begin()
              const bytes = bytesOf(event.data)
              const pcm = new Int16Array(bytes.buffer, 0, Math.floor(bytes.length / 2))
              onFrame(pcm.slice().buffer, level(pcm))
              break
            }
            case "error":
              if (!started) {
                end()
                failStart?.(new MicrophoneError("failed", app.platform, event.message))
              } else said = event.message
              break
            case "stream-stopped":
              if (stopping) { end(); break }
              end()
              if (!started) failStart?.(new MicrophoneError("failed", app.platform, "the app stopped the microphone before it started"))
              else options.onStopped?.(said)
              break
          }
        })
        app.post({ legatoShell: "voice-stream", action: "start" })
      })
    },
    stop() {
      if (!unlisten) return Promise.resolve()
      failStart?.(new MicrophoneError("failed", app.platform, "stopped before the microphone was ready"))
      return new Promise<void>((resolve) => {
        const timer = window.setTimeout(end, STOP_WAIT_MS)
        stopping = () => { window.clearTimeout(timer); resolve() }
        app.post({ legatoShell: "voice-stream", action: "stop" })
      })
    },
    cancel() {
      if (!unlisten) return
      failStart?.(new MicrophoneError("failed", app.platform, "stopped before the microphone was ready"))
      end()
      app.post({ legatoShell: "voice-stream", action: "stop" })
    },
  }
}

// The samples of a WAV that already holds 16 kHz mono 16-bit PCM, as the
// desktop app records; null for anything else.
export function transcriberWav(bytes: Uint8Array): Int16Array | null {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const tag = (at: number) => String.fromCharCode(...bytes.subarray(at, at + 4))
  if (bytes.length < 12 || tag(0) !== "RIFF" || tag(8) !== "WAVE") return null
  let pcm = false
  for (let at = 12; at + 8 <= bytes.length; ) {
    const size = view.getUint32(at + 4, true)
    const body = at + 8
    if (tag(at) === "fmt " && size >= 16) {
      pcm = view.getUint16(body, true) === 1 && view.getUint16(body + 2, true) === 1 &&
        view.getUint32(body + 4, true) === RATE && view.getUint16(body + 14, true) === 16
    } else if (tag(at) === "data") {
      if (!pcm) return null
      const count = Math.floor(Math.min(size, bytes.length - body) / 2)
      const samples = new Int16Array(count)
      for (let i = 0; i < count; i++) samples[i] = view.getInt16(body + i * 2, true)
      return samples
    }
    at = body + size + (size % 2)
  }
  return null
}

// The app's whole recording as samples: the desktop app's WAV is read as it
// is, since the WebKitGTK its AppImage carries has no GStreamer plugins and
// its decodeAudioData never settles. Anything else (the Android app records
// AAC) is decoded in a context at 16 kHz.
async function decodeRecording(base64: string): Promise<Int16Array> {
  const bytes = bytesOf(base64)
  const wav = transcriberWav(bytes)
  if (wav) return wav
  const audio = await new OfflineAudioContext(1, 1, RATE).decodeAudioData(bytes.buffer as ArrayBuffer)
  return toPcm16(audio.getChannelData(0))
}

// appRecording is the app's whole recording, for apps older than its
// stream: its frames come when it stops.
function appRecording(app: AppShell): Microphone {
  let unlisten: (() => void) | null = null
  let finish: ((err?: MicrophoneError) => void) | null = null
  let failStart: ((err: MicrophoneError) => void) | null = null
  const end = () => { unlisten?.(); unlisten = null }
  return {
    source: "app-recording",
    platform: app.platform,
    live: false,
    start(onFrame, options = {}) {
      end()
      return new Promise<void>((resolve, reject) => {
        let started = false
        failStart = (err) => { failStart = null; reject(err) }
        unlisten = listen((event) => {
          switch (event.type) {
            case "started": started = true; failStart = null; resolve(); break
            case "level": options.onLevel?.(event.level); break
            case "audio": {
              const done = finish
              finish = null
              end()
              decodeRecording(event.data).then((pcm) => {
                onFrame(pcm.slice().buffer, level(pcm))
                done?.()
              }, (err: unknown) => done?.(new MicrophoneError("failed", app.platform, `could not read the recording: ${err instanceof Error ? err.message : String(err)}`)))
              break
            }
            case "cancelled": {
              const done = finish
              finish = null
              end()
              if (done) done()
              else if (!started) failStart?.(new MicrophoneError("failed", app.platform, "the app stopped the microphone before it started"))
              else options.onStopped?.("")
              break
            }
            case "error": {
              const err = new MicrophoneError("failed", app.platform, event.message)
              const done = finish
              finish = null
              end()
              if (done) done(err)
              else if (!started) failStart?.(err)
              else options.onStopped?.(event.message)
              break
            }
          }
        })
        app.post({ legatoShell: "voice", action: "start" })
      })
    },
    stop() {
      if (!unlisten) return Promise.resolve()
      failStart?.(new MicrophoneError("failed", app.platform, "stopped before the microphone was ready"))
      return new Promise<void>((resolve, reject) => {
        finish = (err) => (err ? reject(err) : resolve())
        app.post({ legatoShell: "voice", action: "stop" })
      })
    },
    cancel() {
      if (!unlisten) return
      failStart?.(new MicrophoneError("failed", app.platform, "stopped before the microphone was ready"))
      finish = null
      end()
      app.post({ legatoShell: "voice", action: "cancel" })
    },
  }
}

// ---- The browser ----

// What the browser's refusal means, and what to do about it where the page
// runs: in a browser, or in a Legato app that could not record for it.
function browserError(err: unknown, platform: MicrophonePlatform, app: AppShell | null): MicrophoneError {
  const name = err instanceof DOMException || err instanceof Error ? err.name : ""
  const message = err instanceof Error ? err.message : String(err)
  switch (name) {
    case "NotAllowedError":
    case "SecurityError":
      return new MicrophoneError("denied", platform, deniedWords(platform, app))
    case "NotFoundError":
    case "OverconstrainedError":
      return new MicrophoneError("unavailable", platform, "No microphone was found. Connect one, then try again.")
    case "NotReadableError":
    case "AbortError":
      return new MicrophoneError("busy", platform, "The microphone could not be opened: another program may be using it. Close it, then try again.")
  }
  return new MicrophoneError("failed", platform, message || "the microphone could not start")
}

// deniedWords says where to allow the microphone on a platform.
export function deniedWords(platform: MicrophonePlatform, app: AppShell | null): string {
  if (platform === "desktop" && !recordsItself(app)) {
    return "macOS keeps the microphone from the Legato app. Allow it in System Settings › Privacy & Security › Microphone, then try again."
  }
  if (platform === "desktop") {
    return app?.recording
      ? "This version of the Legato desktop app cannot stream its microphone to the page. Update the app, then try again."
      : "The Legato desktop app records with parecord or arecord, and neither is installed. Install pulseaudio-utils or alsa-utils, then restart the app."
  }
  if (platform === "android") return "This version of the Legato app cannot stream its microphone to the page. Update the app, then try again."
  return "The browser blocks the microphone for this page. Allow it in the site's settings (the icon at the left of the address bar), then try again."
}

// recordsItself says whether the desktop app records with a program of its
// own (its Linux build) rather than lending the page its web view's.
function recordsItself(app: AppShell | null): boolean {
  return !app?.os || app.os === "linux"
}

// browserMicrophone is the page's own microphone (getUserMedia, which
// needs HTTPS).
function browserMicrophone(platform: MicrophonePlatform, app: AppShell | null): Microphone {
  let release: (() => void) | null = null
  let flush: (() => void) | null = null
  // Each start's own; stopping before the microphone is granted cancels it.
  let starting = 0
  const end = () => {
    starting++
    release?.()
    release = null
  }
  return {
    source: "browser",
    platform,
    live: true,
    async start(onFrame, options = {}) {
      end()
      const mine = starting
      let stream: MediaStream
      try {
        stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } })
      } catch (err) {
        throw browserError(err, platform, app)
      }
      if (mine !== starting) {
        stream.getTracks().forEach((t) => t.stop())
        throw new MicrophoneError("failed", platform, "stopped before the microphone was ready")
      }
      // A context at 16 kHz resamples for us where the browser can; one that
      // will not take the stream at that rate (Firefox) runs at the device's.
      const wire = (rate?: number) => {
        const ctx = rate ? new AudioContext({ sampleRate: rate }) : new AudioContext()
        try {
          return { ctx, source: ctx.createMediaStreamSource(stream) }
        } catch (err) {
          // codeeval-ignore lost-errors/empty-handler: the context is discarded for the error rethrown below; a close that fails leaves nothing to release
          ctx.close().catch(() => {})
          throw err
        }
      }
      let ctx: AudioContext | undefined
      let source: MediaStreamAudioSourceNode
      let processor: ScriptProcessorNode
      const framer = new Framer(onFrame)
      try {
        try {
          ({ ctx, source } = wire(RATE))
        } catch {
          ({ ctx, source } = wire())
        }
        processor = ctx.createScriptProcessor(2048, 1, 1)
        const resampler = ctx.sampleRate === RATE ? null : new Resampler(ctx.sampleRate, RATE)
        processor.onaudioprocess = (ev) => {
          const input = ev.inputBuffer.getChannelData(0)
          framer.push(toPcm16(resampler ? resampler.push(input) : input))
        }
        source.connect(processor)
        processor.connect(ctx.destination)
        // A context made without a tap on the page starts suspended.
        if (ctx.state === "suspended") await Promise.race([ctx.resume(), new Promise((r) => setTimeout(r, 1000))])
        if (mine !== starting) throw new MicrophoneError("failed", platform, "stopped before the microphone was ready")
      } catch (err) {
        stream.getTracks().forEach((t) => t.stop())
        // codeeval-ignore lost-errors/empty-handler: the context is discarded for the error thrown below; a close that fails leaves nothing to release
        ctx?.close().catch(() => {})
        throw err instanceof MicrophoneError ? err : browserError(err, platform, app)
      }
      const live = ctx
      const mineRelease = () => {
        processor.onaudioprocess = null
        processor.disconnect()
        source.disconnect()
        stream.getTracks().forEach((t) => t.stop())
        // codeeval-ignore lost-errors/empty-handler: closing a context that is closing already throws; there is nothing left to release
        live.close().catch(() => {})
      }
      release = mineRelease
      flush = () => framer.flush()
      // The device went away, or the browser took the microphone back.
      for (const track of stream.getTracks()) {
        track.addEventListener("ended", () => {
          if (release !== mineRelease) return
          end()
          options.onStopped?.("")
        })
      }
    },
    async stop() {
      const last = release ? flush : null
      end()
      last?.()
      flush = null
    },
    cancel() {
      end()
      flush = null
    },
  }
}

// A browser offers getUserMedia only to a secure page (HTTPS or localhost).
function browserHasMicrophone(): boolean {
  return typeof navigator !== "undefined" && typeof navigator.mediaDevices?.getUserMedia === "function"
}

// none is a page with no microphone: start says why.
function none(platform: MicrophonePlatform, why: MicrophoneError): Microphone {
  return {
    source: "none",
    platform,
    live: false,
    start: () => Promise.reject(why),
    stop: () => Promise.resolve(),
    cancel: () => {},
  }
}

export interface MicrophoneWanted {
  // live: the frames are wanted as the person speaks (an open microphone);
  // the app's whole recording is then never used.
  live?: boolean
}

// microphone is the best microphone this page has (see the top of this
// file). Its source is "none" when it has none; then start rejects with an
// "unavailable" MicrophoneError that says why.
export function microphone({ live = false }: MicrophoneWanted = {}): Microphone {
  const app = appShell()
  const platform: MicrophonePlatform = app?.platform ?? "browser"
  if (app?.stream) return appStream(app)
  if (app?.recording && !live) return appRecording(app)
  if (browserHasMicrophone()) return browserMicrophone(platform, app)
  if (app && (platform === "android" || recordsItself(app))) return none(platform, new MicrophoneError("unavailable", platform, deniedWords(platform, app)))
  if (app) return none(platform, new MicrophoneError("unavailable", platform, "This page has no microphone: the app's web view allows one only over HTTPS. Turn on web.tls."))
  return none(platform, new MicrophoneError("unavailable", platform, "This page has no microphone: browsers allow one only over HTTPS. Use the Legato app, or turn on web.tls."))
}

// hasMicrophone says whether the page has a microphone of the kind wanted.
export function hasMicrophone(wanted: MicrophoneWanted = {}): boolean {
  return microphone(wanted).source !== "none"
}

// microphoneMessage is what to show for a failure to start or keep the
// microphone: a MicrophoneError's own words, else the reason's.
export function microphoneMessage(err: unknown): string {
  if (err instanceof Error) return err.message
  return String(err || "the microphone failed")
}
