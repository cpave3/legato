import { Bot, Eye, Mic, MicOff, PenLine, X } from "lucide-react"
import { useRef, type MouseEvent, type ReactNode } from "react"
import { useMediaQuery } from "../../hooks/useMediaQuery"
import { useModalLayer } from "../ui/useModalLayer"
import { MarkdownBody } from "../MarkdownBody"
import { Button } from "../ui/Button"
import { Chip } from "../ui/Chip"
import { InlineNotice } from "../ui/InlineNotice"
import { cn } from "../../lib/utils"
import { latencyWords, voiceWords, type KnowledgeRoom, type KnowledgeRoomState, type RoomVoice } from "../../lib/knowledgeRooms"

const band = "rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6"

// RoomActions are the room header's buttons: Talk, Preview, Open in
// Obsidian, the agent's sheet (below lg) and Close room.
export function RoomActions({ url, micOn, onTalk, talkOff, preview, onPreview, railOpen, onRail, closing, onClose }: {
  url?: string; micOn: boolean; onTalk: () => void; talkOff: boolean; preview: boolean; onPreview: () => void
  railOpen: boolean; onRail: () => void; closing: boolean; onClose: () => void
}) {
  return <>
    <Button variant={micOn ? "primary" : "outline"} size="sm" aria-pressed={micOn} onClick={onTalk} disabled={talkOff}
      title={micOn ? "Stop talking to the agent" : "Talk to the agent: each pause sends what you said"}>
      {micOn ? <MicOff size={14} aria-hidden="true" /> : <Mic size={14} aria-hidden="true" />}{micOn ? "Stop talking" : "Talk"}
    </Button>
    <Button variant="outline" size="sm" aria-pressed={preview} onClick={onPreview}>
      {preview ? <PenLine size={14} aria-hidden="true" /> : <Eye size={14} aria-hidden="true" />}{preview ? "Edit" : "Preview"}
    </Button>
    {url && <Button asChild variant="outline" size="sm"><a href={url}>Open in Obsidian</a></Button>}
    <Button variant="outline" size="sm" className="lg:hidden" onClick={onRail} aria-expanded={railOpen}><Bot size={14} aria-hidden="true" />Agent</Button>
    <Button variant="outline" size="sm" onClick={onClose} disabled={closing}>Close room</Button>
  </>
}

// RoomPreview is a room's page drawn as Markdown, its Mermaid diagrams
// drawn as plans draw them. Images are shown as their alt text: a knowledge
// page has no attachments, and an image an agent or a vault edit names
// must not make the operator's browser fetch an address.
export function RoomPreview({ text }: { text: string }) {
  return <MarkdownBody body={text} skipHtml disableImages renderMermaid />
}

// RoomTable is a table of a room's page drawn in the editor, its cells'
// Markdown included (images as their alt text, as in RoomPreview); a click
// (but not on a link in a cell) edits it.
export function RoomTable({ source, onActivate }: { source: string; onActivate: () => void }) {
  const click = (event: MouseEvent) => {
    if ((event.target as Element).closest("a")) return
    onActivate()
  }
  return <div title="Click to edit the table" onClick={click}>
    <MarkdownBody body={source} skipHtml disableImages />
  </div>
}

// RoomNotice is a notice across the room, under its header.
export function RoomNotice({ variant, children }: { variant: "error" | "info" | "warning"; children: ReactNode }) {
  return <InlineNotice variant={variant} className={band}>{children}</InlineNotice>
}

// MoveRoomQuestion asks before a room paired with a running agent moves to
// the agent whose card the operator opened.
export function MoveRoomQuestion({ state, agent, onMove, onKeep }: { state: KnowledgeRoomState; agent: string; onMove: () => void; onKeep: () => void }) {
  const current = state.paired_title || state.paired_task
  return <RoomNotice variant="warning">
    <span>This room is paired with {current}. Move it to the agent whose card you opened (<span className="font-lw-mono">{agent}</span>)?</span>
    <span className="ml-2 inline-flex gap-2">
      <Button size="sm" onClick={onMove}>Move it</Button>
      <Button size="sm" variant="outline" onClick={onKeep}>Keep {state.paired_title || "it"}</Button>
    </span>
  </RoomNotice>
}

// VoiceLine says what the room's microphone heard, and how long the agent
// took to its first edit after the last spoken turn; why a turn was not
// sent, or the microphone stopped, is an error notice.
export function VoiceLine({ micOn, voice, latency }: { micOn: boolean; voice: RoomVoice | null; latency: number | null }) {
  const failed = voice?.kind === "failed" || voice?.kind === "mic_failed" || voice?.kind === "unavailable"
  if (!micOn && !failed) return null
  if (failed) return <RoomNotice variant="error">{voiceWords(voice, micOn)}</RoomNotice>
  return <div role="status" aria-live="polite" className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-lw-line bg-lw-surface px-4 py-2 text-xs sm:px-6">
    <span className="text-lw-text">{voiceWords(voice, micOn)}</span>
    {latency !== null && <span className="text-lw-text-2 tabular-nums">{latencyWords(latency)}</span>}
  </div>
}

// AgentSide holds the room's rail: at the right from lg, below it a sheet
// that is a dialog (focus held, Escape closes it).
export function AgentSide({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
  const phone = useMediaQuery("(max-width: 1023px)")
  const panel = useRef<HTMLDivElement>(null)
  const modal = phone && open
  useModalLayer({ open: modal, onClose, containerRef: panel })
  return <div ref={panel} role={modal ? "dialog" : undefined} aria-modal={modal || undefined} aria-label="The room's agent" tabIndex={-1}
    className={cn("min-h-0 w-[25rem] max-w-[calc(100vw-1rem)] shrink-0 flex-col border-l border-lw-line",
      open ? "fixed inset-y-2 right-2 z-40 flex overflow-hidden rounded-xl border shadow-[var(--shadow-lw-overlay)] lg:static lg:rounded-none lg:border-y-0 lg:border-r-0 lg:shadow-none" : "hidden lg:flex")}>
    <div className="flex justify-end border-b border-lw-line bg-lw-surface px-2 py-1 lg:hidden">
      <button type="button" aria-label="Close the agent's panel" onClick={onClose} className="flex size-11 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><X size={16} aria-hidden="true" /></button>
    </div>
    {children}
  </div>
}

// Properties is the page's frontmatter, read only: Legato writes updated
// and updated_by itself, and the rest is edited in Obsidian.
export function Properties({ room }: { room: KnowledgeRoom }) {
  const entries = Object.entries(room.frontmatter ?? {}).filter(([key]) => key !== "legato" && key !== "tags")
  if (room.tags.length === 0 && entries.length === 0 && !room.frontmatter_error) return null
  return <section aria-label="Properties" className="flex flex-wrap items-center gap-2 border-b border-lw-line px-4 py-2 text-xs text-lw-text-2 sm:px-6">
    <span className="font-medium">Properties</span>
    {room.tags.map(tag => <Chip key={tag}>#{tag}</Chip>)}
    {entries.slice(0, 6).map(([key, value]) => <span key={key}><span className="text-lw-text-2">{key}:</span> <span className="text-lw-text">{propertyText(value)}</span></span>)}
    {room.frontmatter_error && <Chip tone="error">The properties do not parse</Chip>}
  </section>
}

function propertyText(value: unknown): string {
  if (value === null || value === undefined) return ""
  if (Array.isArray(value)) return value.map(propertyText).join(", ")
  if (typeof value === "object") return JSON.stringify(value)
  return String(value)
}
