import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { Compartment, EditorState, StateEffect, StateField } from "@codemirror/state"
import { Decoration, EditorView, WidgetType, drawSelection, keymap, type DecorationSet, type ViewUpdate } from "@codemirror/view"
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands"
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language"
import { tags } from "@lezer/highlight"
import { collab, getSyncedVersion } from "@codemirror/collab"
import { markLabel, roomExists, roomSocketUrlFor, type KnowledgeRoom, type KnowledgeRoomState, type RoomConnection, type RoomVoice } from "../../lib/knowledgeRooms"
import { Button } from "../ui/Button"
import { useRoomMic } from "./roomHooks"
import { RoomSocket } from "./roomSocket"
import { roomBlocks } from "./roomBlocks"
import { LastEdit, RoomSync } from "./roomSync"

// How long another writer's change stays marked.
const MARK_FOR = 4000

type Mark = { from: number; to: number; kind: string; until: number; label: string; name: string }

// AgentCaret is where the agent's last edit ended, with its name.
class AgentCaret extends WidgetType {
  private readonly name: string
  constructor(name: string) {
    super()
    this.name = name
  }
  eq(other: AgentCaret) { return other.name === this.name }
  toDOM() {
    const caret = document.createElement("span")
    caret.className = "cm-room-caret"
    caret.setAttribute("aria-hidden", "true")
    const name = document.createElement("span")
    name.className = "cm-room-caret-name"
    name.textContent = this.name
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
    const ranges = list.map(m => Decoration.mark({ class: `cm-room-mark cm-room-mark-${m.kind}`, attributes: { title: m.label } }).range(m.from, m.to))
    // The agent's caret sits at the end of its newest edit.
    const newest = list.filter(m => m.kind === "agent").sort((a, b) => b.until - a.until)[0]
    if (newest) {
      // At the end of the text it wrote, not after the line breaks it left.
      let at = newest.to
      while (at > newest.from && tr.state.doc.sliceString(at - 1, at) === "\n") at--
      ranges.push(Decoration.widget({ widget: new AgentCaret(newest.name), side: 1 }).range(at))
    }
    const deco = Decoration.set(ranges, true)
    return { list, deco }
  },
  provide: field => EditorView.decorations.from(field, value => value.deco),
})

// Markdown is styled in the source, as Obsidian's live preview styles it:
// headings larger and bold, emphasis in place, code in the mono face; and
// tables and mermaid diagrams are drawn while the cursor is outside them
// (roomBlocks).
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
  ".cm-room-caret-name": { position: "absolute", bottom: "100%", left: "-2px", padding: "0 4px", borderRadius: "4px", fontSize: "12px", lineHeight: "16px", whiteSpace: "nowrap", backgroundColor: "var(--color-lw-live)", color: "var(--color-lw-ground)" },
  ".cm-room-mark-outside": { backgroundColor: "var(--color-lw-notice-soft)" },
  ".cm-room-mark-operator": { backgroundColor: "var(--color-lw-accent-soft)" },
  // A block never sizes the editor: a wide table or diagram scrolls inside
  // it, rather than widening the text past the pane. Its text is set as
  // Markdown is, not by the editor's line-wrapping rules.
  ".cm-room-block": { padding: "4px 0", contain: "inline-size", whiteSpace: "normal", wordBreak: "normal", overflowWrap: "normal" },
  ".cm-room-block-table": { cursor: "text" },
  // MarkdownBody's tables are sized for side panels; a room's text is 16px.
  // A room's table keeps its own width, scrolling sideways when wider than
  // the column, rather than squeezing short columns until words break.
  ".cm-room-block-table table": { fontSize: "14px", lineHeight: "1.5", width: "max-content", minWidth: "100%" },
  ".cm-room-block-table th, .cm-room-block-table td": { maxWidth: "40ch", overflowWrap: "normal", wordBreak: "normal" },
})


interface RoomEditorProps {
  baseUrl: string
  room: KnowledgeRoom
  label: string
  // readOnly holds the text still: a room that is closing, or closed.
  readOnly: boolean
  // agentName names the paired agent's edits and caret.
  agentName: string
  onState: (state: KnowledgeRoomState) => void
  onConnection: (state: RoomConnection) => void
  onRemote?: (kind: string) => void
  // micOn streams the microphone to the room, which sends what it hears
  // to the paired agent; onVoice is told what the room heard.
  micOn?: boolean
  onVoice?: (voice: RoomVoice) => void
  // onText is told the text as it changes (for the preview).
  onText?: (text: string) => void
  // onRefused is told why the room refused an edit, and "" once it takes
  // one again.
  onRefused?: (error: string) => void
}

// SELECTION_EVERY is how often, at most, the operator's selection is sent.
const SELECTION_EVERY = 400

// RoomEditor is a room's live Markdown editor: CodeMirror with the collab
// extension, kept in step with the room over its socket, connecting again
// from the version it has when the socket drops. Another writer's change
// is marked for a few seconds.
export default function RoomEditor({ baseUrl, room, label, readOnly, agentName, onState, onConnection, onRemote, micOn = false, onVoice, onText, onRefused }: RoomEditorProps) {
  const host = useRef<HTMLDivElement>(null)
  const callbacks = useRef({ onState, onConnection, onRemote, onText, agentName, onRefused })
  const voiceCallback = useRef(onVoice)
  useLayoutEffect(() => {
    callbacks.current = { onState, onConnection, onRemote, onText, agentName, onRefused }
    voiceCallback.current = onVoice
  })
  const socketRef = useRef<RoomSocket | null>(null)
  const micWanted = useRoomMic(micOn, socketRef, voiceCallback)
  // undo takes back the agent's newest edit: its inverse, kept mapped over
  // every change since, and sent as the operator's own edit.
  const lastEdit = useRef(new LastEdit())
  const viewRef = useRef<EditorView | null>(null)
  const editable = useRef(new Compartment())
  const [undoable, setUndoable] = useState(false)

  useEffect(() => {
    const edits = lastEdit.current
    let selectionTimer: ReturnType<typeof setTimeout> | undefined
    const sendSelection = () => {
      clearTimeout(selectionTimer)
      selectionTimer = setTimeout(() => {
        const main = view.state.selection.main
        socket.send({ type: "selection", from: main.from, to: main.to, version: getSyncedVersion(view.state) })
      }, SELECTION_EVERY)
    }
    const view = roomView(host.current!, room, label, editable.current, update => {
      if (update.docChanged) {
        edits.map(update.changes)
        sync.flush()
        callbacks.current.onText?.(update.state.doc.toString())
      }
      if (update.selectionSet) sendSelection()
    })
    viewRef.current = view
    callbacks.current.onText?.(room.text)
    const sync = new RoomSync({
      send: msg => socket.send(msg),
      getState: () => view.state,
      dispatch: tr => view.dispatch(tr),
      onRefused: error => callbacks.current.onRefused?.(error),
      onRemote: (kind, ranges, author, tr) => {
        const until = Date.now() + MARK_FOR
        const name = callbacks.current.agentName || "Agent"
        const label = markLabel(kind, author, callbacks.current.agentName)
        view.dispatch({ effects: addMarks.of(ranges.map(r => ({ ...r, kind, until, label, name }))) })
        if (kind === "agent" && tr) {
          edits.take(tr)
          setUndoable(true)
        }
        callbacks.current.onRemote?.(kind)
      },
    })
    const sweep = setInterval(() => view.dispatch({ effects: dropMarks.of(Date.now()) }), 1000)
    const socket = new RoomSocket({
      url: () => roomSocketUrlFor(baseUrl, room.id, getSyncedVersion(view.state)),
      onOpen: () => {
        sync.reset()
        sync.flush()
        if (micWanted.current) socket.send({ type: "voice", on: true })
      },
      onMessage: msg => {
        if (msg.type === "state") callbacks.current.onState(msg.state)
        else if (msg.type === "voice") voiceCallback.current?.(msg.voice)
        else sync.handle(msg)
      },
      onConnection: state => callbacks.current.onConnection(state),
      exists: () => roomExists(baseUrl, room.id),
    })
    socketRef.current = socket
    return () => {
      clearTimeout(selectionTimer)
      socket.stop()
      socketRef.current = null
      clearInterval(sweep)
      viewRef.current = null
      edits.forget()
      view.destroy()
    }
  }, [baseUrl, room, label, micWanted])

  // A room that closes holds its text still: an edit could not be sent.
  useEffect(() => {
    viewRef.current?.dispatch({ effects: editable.current.reconfigure(editability(readOnly)) })
  }, [readOnly])

  const undo = () => {
    const inverse = lastEdit.current.undo()
    setUndoable(false)
    if (inverse) viewRef.current?.dispatch({ changes: inverse, userEvent: "undo" })
  }

  return <div className="relative h-full min-h-0">
    <div ref={host} className="h-full min-h-0 overflow-hidden" data-testid="room-editor" />
    {undoable && !readOnly && <div role="status" className="absolute bottom-4 right-4 flex items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-xs text-lw-text shadow-[var(--shadow-lw-overlay)]">
      <span>{agentName || "The agent"} changed the page</span>
      <Button variant="outline" size="sm" onClick={undo}>Undo</Button>
      <Button variant="ghost" size="sm" onClick={() => { lastEdit.current.forget(); setUndoable(false) }}>Keep</Button>
    </div>}
  </div>
}

function editability(readOnly: boolean) {
  return [EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]
}

// roomView is the room's CodeMirror: the room's text at its version, the
// collab extension, Markdown styled in place with its tables and diagrams
// drawn, and the marks of other writers' changes; listen hears each update.
function roomView(parent: HTMLElement, room: KnowledgeRoom, label: string, editable: Compartment, listen: (update: ViewUpdate) => void): EditorView {
  return new EditorView({
    parent,
    state: EditorState.create({
      doc: room.text,
      extensions: [
        collab({ startVersion: room.version }),
        history(), drawSelection(), keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
        roomBlocks, syntaxHighlighting(markdownStyle), EditorView.lineWrapping, theme, marks,
        editable.of(editability(Boolean(room.closing))),
        EditorView.contentAttributes.of({ "aria-label": label }),
        EditorView.updateListener.of(listen),
      ],
    }),
  })
}
