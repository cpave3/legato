import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { invoke } from "@tauri-apps/api/core"
import { listen } from "@tauri-apps/api/event"
import { VoiceCapsule, VoiceCard } from "@web-voice/VoiceWidgets"
import { capped, EVENT_NAMES, initialModel, keyCaps, reduce, shown, type VoiceEvent, type WidgetModel } from "./model"
import { useWidgetDrag } from "./drag"
import { Feed } from "./Feed"
import { initializeTheme } from "../theme"
import { errorText } from "../api"
import { problemLines, useCalls, type Track } from "../calls"

// The voice window's page: the capsule at rest, the card in a
// conversation. Rust tells it what to draw (voice-* events) and does what
// its buttons ask (voice_action); it holds no token.

type Status = { ready: boolean; reason: string; setting: string; main: string }
type KeyInfo = { key?: string | null }
// The most the widget may be on the screen it is on, and the corner or edge
// it keeps to (src-tauri/src/app.rs, WidgetLayout).
type Layout = { width: number; height: number; anchor: string }

// How often the capsule asks whether the main can listen, while at rest.
export const STATUS_EVERY = 30_000
// How long a card that says how a conversation ended stays.
export const ENDED_FOR = 6_000

// What each of the widget's voice buttons does, as a failure names it.
const ACTIONS: Record<string, string> = {
  talk: "start talking",
  send: "send",
  cancel: "cancel",
  stop: "stop the Reeve",
  reply: "reply",
  end: "end the conversation",
}

// What the widget asks Rust as it starts, and the main's readiness every
// STATUS_EVERY while it is open; each read that fails is said on the widget.
function useStartupReads(track: Track, setModel: (f: (m: WidgetModel) => WidgetModel) => void, setLayout: (l: Layout) => void) {
  useEffect(() => {
    const status = () => track("ask whether the main can listen", invoke<Status>("voice_status"), (s) => setModel((m) => (m.phase === "idle" || m.phase === "not_ready"
      ? { ...m, phase: s.ready ? "idle" : "not_ready", readiness: s }
      : { ...m, readiness: { ...m.readiness, main: s.main || m.readiness.main } })))
    status()
    const timer = setInterval(status, STATUS_EVERY)
    const offTargets = listen("voice-targets-changed", status)
    track("read where the widget may go", invoke<Layout>("voice_widget_layout"), setLayout)
    track("read the voice key", invoke<KeyInfo>("voice_key_info"), (k) => setModel((m) => ({ ...m, keyText: k.key ?? "" })))
    return () => {
      clearInterval(timer)
      void offTargets.then((f) => f())
    }
  }, [track, setModel, setLayout])
}

export function Widget() {
  const [model, setModel] = useState<WidgetModel>(initialModel)
  const [themeError, setThemeError] = useState("")
  useEffect(() => {
    let active = true
    const initialized = initializeTheme().catch(error => { if (active) setThemeError(errorText(error)) })
    return () => { active = false; void initialized.then(stop => stop?.()) }
  }, [])
  const [problems, track] = useCalls()
  const act = (action: string) => () => track(ACTIONS[action] ?? action, invoke("voice_action", { action }))
  const [layout, setLayout] = useState<Layout | null>(null)
  const apply = (event: VoiceEvent) => setModel((m) => reduce(m, event))

  useEffect(() => {
    const offs = EVENT_NAMES.map((name) => listen(name, (e) => apply({ name, payload: e.payload } as VoiceEvent)))
    const offLayout = listen<Layout>("voice-widget-layout", (e) => setLayout(e.payload))
    return () => { for (const off of [...offs, offLayout]) off.then((f) => f()) }
  }, [])
  useStartupReads(track, setModel, setLayout)

  // A card that says how the conversation ended goes after a while.
  useEffect(() => {
    if (model.phase !== "ended") return
    const timer = setTimeout(() => setModel((m) => (m.phase === "ended" ? { ...m, phase: "idle" } : m)), ENDED_FOR)
    return () => clearTimeout(timer)
  }, [model.phase])

  // The window is sized to what it draws, so no transparent margin takes clicks.
  const box = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = box.current
    if (!el || typeof ResizeObserver === "undefined") return
    const tell = () => {
      const r = el.getBoundingClientRect()
      track("size the widget", invoke("voice_widget_size", { width: Math.ceil(r.width), height: Math.ceil(r.height) }))
    }
    const observer = new ResizeObserver(tell)
    observer.observe(el)
    tell()
    return () => observer.disconnect()
  }, [track])

  const menu = (e: React.MouseEvent) => {
    e.preventDefault()
    track("open the widget's menu", invoke("voice_widget_menu"))
  }

  // Dragging the widget places it; a click still talks.
  const drag = useWidgetDrag()

  const close = () => setModel((m) => ({ ...m, phase: "idle" }))
  // Hides the widget only: the app and its main window go on, the voice key
  // still talks (the widget shows for the conversation), and Settings or the
  // widget's own menu brings it back.
  const hide = () => track("hide the widget", invoke("voice_widget_hide"))
  const name = "The Reeve"
  const drawn = shown(model)
  return (
    // A flex column kept to what fits on the screen: the capsule or card
    // keeps its size, and an element marked data-widget-feed scrolls in
    // what is left (widget.css). Children align to the anchor's side.
    <div
      ref={box}
      className="voice-widget"
      data-anchor={layout?.anchor}
      style={layout ? ({ "--widget-max-w": `${layout.width}px`, "--widget-max-h": `${layout.height}px` } as React.CSSProperties) : undefined}
      onContextMenu={menu}
      {...drag}
    >
      {drawn.host ? (
        // A line on the main's speakers: no conversation to stop or reply
        // in, so no buttons; the key still starts one.
        <VoiceCard view={capped(drawn.view)} main={model.readiness.main} />
      ) : drawn.surface === "card" ? (
        <VoiceCard
          view={capped(drawn.view)}
          main={model.readiness.main}
          keyLabel={model.keyText || undefined}
          onListen={act("talk")}
          onSend={act("send")}
          onCancel={act("cancel")}
          onStop={act("stop")}
          onReply={act("reply")}
          onClose={model.phase === "ended" ? close : act("end")}
        />
      ) : (
        // The capsule is a button itself, so its close button sits beside
        // it, over its corner, rather than inside it.
        <div className="voice-capsule-box">
          <VoiceCapsule
            name={name}
            readiness={model.phase === "not_ready" ? model.readiness : { ...model.readiness, ready: true }}
            keys={keyCaps(model.keyText)}
            onListen={act("talk")}
            onOpenSettings={() => track("open settings", invoke("voice_open_settings", { setting: model.readiness.setting }))}
          />
          <button type="button" className="voice-widget-close" data-no-drag aria-label="Hide the voice widget" title="Hide the widget (Settings shows it again)" onClick={hide}>
            <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true"><path d="M2 2l6 6M8 2l-6 6" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" /></svg>
          </button>
        </div>
      )}
      {themeError && <p className="voice-ui rounded-xl p-3" style={{ background: "var(--voice-surface)" }} role="alert">Could not load widget theme: {themeError}</p>}
      {problemLines(problems).map((line) => (
        <p key={line} className="voice-ui rounded-xl p-3" style={{ background: "var(--voice-surface)" }} role="alert">{line}</p>
      ))}
      <Feed track={track} />
    </div>
  )
}
