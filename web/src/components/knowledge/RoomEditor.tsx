import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { EditorState, StateEffect, StateField } from "@codemirror/state"
import { Decoration, EditorView, WidgetType, drawSelection, keymap, type DecorationSet } from "@codemirror/view"
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands"
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language"
import { markdown } from "@codemirror/lang-markdown"
import { tags } from "@lezer/highlight"
import { collab, getSyncedVersion } from "@codemirror/collab"
import { roomSocketUrlFor, type KnowledgeRoom, type KnowledgeRoomState, type RoomConnection, type RoomOut, type RoomVoice } from "../../lib/knowledgeRooms"
import { voiceAudio } from "../../voice/audio"
import { LastEdit, RoomSync } from "./roomSync"

// How long another writer's change stays marked.
const MARK_FOR = 4000
// How long to wait before connecting again after the socket drops.
const RECONNECT_AFTER = 1000

const markLabels: Record<string, string> = {
  agent: "Changed by the agent",
  outside: "Changed outside Legato, in Obsidian",
  operator: "Changed in another editor",
}

type Mark = { from: number; to: number; kind: string; until: number }

// AgentCaret is where the agent's last edit ended, named.
class AgentCaret extends WidgetType {
  eq() { return true }
  toDOM() {
    const caret = document.createElement("span")
    caret.className = "cm-room-caret"
    caret.setAttribute("aria-hidden", "true")
    const name = document.createElement("span")
    name.className = "cm-room-caret-name"
    name.textContent = "Agent"
    caret.appendChild(name)
    return caret
  }
}
const addMarks = StateEffect.define<Mark[]>()
const dropMarks = StateEffect.define<number>()

// marks are the ranges other writers changed lately, kept in place as the
// text changes, and dropped when their time is up.
const marks = StateField.define<{ list: Mark[]; deco: DecorationSet }>({
  create: () => ({ list: [], deco: Decoration.none }),
  update(value, tr) {
    let list = value.list
    if (tr.docChanged) list = list.map(m => ({ ...m, from: tr.changes.mapPos(m.from, 1), to: tr.changes.mapPos(m.to, -1) })).filter(m => m.to > m.from)
    for (const effect of tr.effects) {
      if (effect.is(addMarks)) list = [...list, ...effect.value.filter(m => m.to > m.from)]
      if (effect.is(dropMarks)) list = list.filter(m => m.until > effect.value)
    }
    if (list === value.list) return value
    const ranges = list.map(m => Decoration.mark({ class: `cm-room-mark cm-room-mark-${m.kind}`, attributes: { title: markLabels[m.kind] ?? "Changed" } }).range(m.from, m.to))
    // The agent's caret sits at the end of its newest edit.
    const newest = list.filter(m => m.kind === "agent").sort((a, b) => b.until - a.until)[0]
    if (newest) {
      // At the end of the text it wrote, not after the line breaks it left.
      let at = newest.to
      while (at > newest.from && tr.state.doc.sliceString(at - 1, at) === "\n") at--
      ranges.push(Decoration.widget({ widget: new AgentCaret(), side: 1 }).range(at))
    }
    const deco = Decoration.set(ranges, true)
    return { list, deco }
  },
  provide: field => EditorView.decorations.from(field, value => value.deco),
})

// Markdown is styled in the source, as Obsidian's live preview styles it:
// headings larger and bold, emphasis in place, code in the mono face.
const markdownStyle = HighlightStyle.define([
  { tag: tags.heading1, fontSize: "1.6em", fontWeight: "600" },
  { tag: tags.heading2, fontSize: "1.35em", fontWeight: "600" },
  { tag: tags.heading3, fontSize: "1.15em", fontWeight: "600" },
  { tag: [tags.heading4, tags.heading5, tags.heading6], fontWeight: "600" },
  { tag: tags.strong, fontWeight: "600" },
  { tag: tags.emphasis, fontStyle: "italic" },
  { tag: tags.strikethrough, textDecoration: "line-through" },
  { tag: tags.link, color: "var(--color-lw-link)" },
  { tag: tags.url, color: "var(--color-lw-text-2)" },
  { tag: tags.monospace, fontFamily: "var(--font-lw-mono, ui-monospace, monospace)" },
  { tag: [tags.processingInstruction, tags.meta, tags.contentSeparator], color: "var(--color-lw-text-2)" },
  { tag: tags.quote, color: "var(--color-lw-text-2)" },
])

const theme = EditorView.theme({
  "&": { height: "100%", fontSize: "16px", backgroundColor: "var(--color-lw-ground)", color: "var(--color-lw-text)" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "var(--font-lw)", lineHeight: "1.6" },
  ".cm-content": { maxWidth: "72ch", margin: "0 auto", padding: "24px 0 40vh", caretColor: "var(--color-lw-text)" },
  "&.cm-focused .cm-selectionBackground, .cm-selectionBackground": { backgroundColor: "var(--color-lw-accent-soft)" },
  ".cm-room-mark": { borderRadius: "2px", transition: "background-color 600ms" },
  ".cm-room-mark-agent": { backgroundColor: "var(--color-lw-live-soft)", animation: "cm-room-reveal 250ms ease-out" },
  "@keyframes cm-room-reveal": { from: { clipPath: "inset(0 100% 0 0)" }, to: { clipPath: "inset(0 0 0 0)" } },
  "@media (prefers-reduced-motion: reduce)": { ".cm-room-mark-agent": { animation: "none" } },
  ".cm-room-caret": { position: "relative", display: "inline-block", width: "0", height: "1.2em", verticalAlign: "text-bottom", borderLeft: "2px solid var(--color-lw-live)" },
  ".cm-room-caret-name": { position: "absolute", bottom: "100%", left: "-2px", padding: "0 4px", borderRadius: "3px", fontSize: "11px", lineHeight: "16px", whiteSpace: "nowrap", backgroundColor: "var(--color-lw-live)", color: "var(--color-lw-ground)" },
  ".cm-room-mark-outside": { backgroundColor: "var(--color-lw-notice-soft)" },
  ".cm-room-mark-operator": { backgroundColor: "var(--color-lw-accent-soft)" },
})


interface RoomEditorProps {
  baseUrl: string
  room: KnowledgeRoom
  label: string
  onState: (state: KnowledgeRoomState) => void
  onConnection: (state: RoomConnection) => void
  onRemote?: (kind: string) => void
  // micOn streams the microphone to the room, which sends what it hears
  // to the paired agent; onVoice is told what the room heard.
  micOn?: boolean
  onVoice?: (voice: RoomVoice) => void
}

// RoomEditor is a room's live Markdown editor: CodeMirror with the collab
// extension, kept in step with the room over its socket, connecting again
// from the version it has when the socket drops. Another writer's change
// is marked for a few seconds.
export default function RoomEditor({ baseUrl, room, label, onState, onConnection, onRemote, micOn = false, onVoice }: RoomEditorProps) {
  const host = useRef<HTMLDivElement>(null)
  const callbacks = useRef({ onState, onConnection, onRemote, onVoice })
  useLayoutEffect(() => { callbacks.current = { onState, onConnection, onRemote, onVoice } })
  // The socket now, for the microphone's frames; micWanted, whether the
  // microphone is to be on, so a socket that connects again turns it on.
  const socketRef = useRef<WebSocket | null>(null)
  const micWanted = useRef(micOn)
  // undo takes back the agent's newest edit: its inverse, kept mapped over
  // every change since, and sent as the operator's own edit.
  const lastEdit = useRef(new LastEdit())
  const viewRef = useRef<EditorView | null>(null)
  const [undoable, setUndoable] = useState(false)
  const [readOnly] = useState(Boolean(room.closing))

  useEffect(() => {
    let socket: WebSocket | null = null
    let stopped = false
    const edits = lastEdit.current
    let retry: ReturnType<typeof setTimeout> | undefined
    const view = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: room.text,
        extensions: [
          collab({ startVersion: room.version }),
          history(), drawSelection(), keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
          markdown(), syntaxHighlighting(markdownStyle), EditorView.lineWrapping, theme, marks,
          EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly),
          EditorView.contentAttributes.of({ "aria-label": label }),
          EditorView.updateListener.of(update => {
            if (!update.docChanged) return
            lastEdit.current.map(update.changes)
            sync.flush()
          }),
        ],
      }),
    })
    viewRef.current = view
    const sync = new RoomSync({
      send: msg => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(msg)) },
      getState: () => view.state,
      dispatch: tr => view.dispatch(tr),
      onRemote: (kind, ranges, _author, tr) => {
        const until = Date.now() + MARK_FOR
        view.dispatch({ effects: addMarks.of(ranges.map(r => ({ ...r, kind, until }))) })
        if (kind === "agent" && tr) {
          lastEdit.current.take(tr)
          setUndoable(true)
        }
        callbacks.current.onRemote?.(kind)
      },
    })
    const sweep = setInterval(() => view.dispatch({ effects: dropMarks.of(Date.now()) }), 1000)

    const connect = (first: boolean) => {
      callbacks.current.onConnection(first ? "connecting" : "reconnecting")
      socket = new WebSocket(roomSocketUrlFor(baseUrl, room.id, getSyncedVersion(view.state)))
      socket.binaryType = "arraybuffer"
      socketRef.current = socket
      socket.onopen = () => {
        callbacks.current.onConnection("live")
        sync.flush()
        if (micWanted.current) socket?.send(JSON.stringify({ type: "voice", on: true }))
      }
      socket.onmessage = event => {
        let msg: RoomOut
        try { msg = JSON.parse(String(event.data)) } catch { return }
        if (msg.type === "state") callbacks.current.onState(msg.state)
        else if (msg.type === "voice") callbacks.current.onVoice?.(msg.voice)
        else if (msg.type === "closed") { stopped = true; callbacks.current.onConnection("closed") }
        else sync.handle(msg)
      }
      socket.onclose = () => {
        if (stopped) return
        callbacks.current.onConnection("reconnecting")
        retry = setTimeout(() => connect(false), RECONNECT_AFTER)
      }
    }
    connect(true)
    return () => {
      stopped = true
      clearTimeout(retry)
      clearInterval(sweep)
      socket?.close()
      viewRef.current = null
      edits.forget()
      view.destroy()
    }
  }, [baseUrl, room.id, room.text, room.version, label, readOnly])

  // The microphone: 16 kHz PCM frames over the room's socket while on.
  useEffect(() => {
    micWanted.current = micOn
    const socket = socketRef.current
    if (!micOn) {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "voice", on: false }))
      return
    }
    const audio = voiceAudio(baseUrl)
    if (!audio) {
      callbacks.current.onVoice?.({ kind: "mic_failed", text: "this page cannot use the microphone (it needs HTTPS or the app)" })
      return
    }
    if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "voice", on: true }))
    let stopped = false
    audio.startCapture(pcm => {
      const live = socketRef.current
      if (!stopped && live?.readyState === WebSocket.OPEN) live.send(pcm)
    }, () => callbacks.current.onVoice?.({ kind: "mic_failed", text: "the microphone stopped" }))
      .catch((err: Error) => callbacks.current.onVoice?.({ kind: "mic_failed", text: `the microphone could not start: ${err.message}` }))
    return () => {
      stopped = true
      audio.stopCapture()
    }
  }, [micOn, baseUrl])

  const undo = () => {
    const inverse = lastEdit.current.undo()
    setUndoable(false)
    if (inverse) viewRef.current?.dispatch({ changes: inverse, userEvent: "undo" })
  }

  return <div className="relative h-full min-h-0">
    <div ref={host} className="h-full min-h-0 overflow-hidden" data-testid="room-editor" />
    {undoable && <div className="absolute bottom-4 right-4 flex items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-xs text-lw-text shadow-[var(--shadow-lw-overlay)]">
      <span>The agent changed the page</span>
      <button type="button" onClick={undo} className="min-h-8 rounded-md border border-lw-line-strong px-2 font-medium hover:bg-lw-raised">Undo</button>
      <button type="button" onClick={() => { lastEdit.current.forget(); setUndoable(false) }} className="min-h-8 rounded-md px-2 text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">Keep</button>
    </div>}
  </div>
}
