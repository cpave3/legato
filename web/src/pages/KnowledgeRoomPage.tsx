import { Bot, Mic, MicOff, X } from "lucide-react"
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react"
import { useNavigate, useParams, useSearchParams } from "react-router-dom"
import { RoomRail } from "../components/knowledge/RoomRail"
import { ItemHeading } from "../components/shell/ItemHeading"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { Chip } from "../components/ui/Chip"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { cn } from "../lib/utils"
import { closeKnowledgeRoom, latencyWords, openKnowledgeRoom, pairKnowledgeRoom, saveWords, voiceWords, type KnowledgeRoom, type KnowledgeRoomState, type RoomConnection, type RoomVoice } from "../lib/knowledgeRooms"

const RoomEditor = lazy(() => import("../components/knowledge/RoomEditor"))

// outsideRecently is whether a change made outside the room was taken in
// within the last minute.
function outsideRecently(state: KnowledgeRoomState, now: number): boolean {
  return Boolean(state.outside_at) && now - Date.parse(state.outside_at!) < 60_000
}

// KnowledgeRoomPage is a knowledge page open in a room (LEG-1048): the
// page's Markdown in a live editor that every viewer and the room's agent
// edit together, saved to the vault a few seconds after the edits stop.
export function KnowledgeRoomPage() {
  const path = useParams()["*"] ?? ""
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const now = useNow(5_000)
  const [room, setRoom] = useState<KnowledgeRoom | null>(null)
  const [error, setError] = useState("")
  const [state, setState] = useState<KnowledgeRoomState | null>(null)
  const [connection, setConnection] = useState<RoomConnection>("connecting")
  const [closeError, setCloseError] = useState("")
  const [railOpen, setRailOpen] = useState(false)
  // The open microphone: what it heard last, and the time from the end of
  // the last spoken turn to the agent's first edit after it.
  const [micOn, setMicOn] = useState(false)
  const [voice, setVoice] = useState<RoomVoice | null>(null)
  const [latency, setLatency] = useState<number | null>(null)
  const heardAt = useRef<{ at: number; toText: number } | null>(null)
  const onVoice = useCallback((next: RoomVoice) => {
    if (next.kind === "off") return
    setVoice(next)
    if (next.kind === "mic_failed") setMicOn(false)
    if (next.kind === "heard") heardAt.current = { at: Date.now(), toText: next.to_text_ms ?? 0 }
  }, [])
  const onRemote = useCallback((kind: string) => {
    const heard = heardAt.current
    if (kind !== "agent" || !heard) return
    heardAt.current = null
    setLatency(heard.toText + Date.now() - heard.at)
  }, [])
  const [params, setParams] = useSearchParams()
  // agent is the agent whose page card opened the room: the room pairs with
  // it, asking first when it is paired with another that still runs.
  const agent = params.get("agent") ?? ""
  const [asking, setAsking] = useState(false)
  const [pairError, setPairError] = useState("")
  const dropAgent = useCallback(() => {
    setAsking(false)
    setParams(current => { const next = new URLSearchParams(current); next.delete("agent"); return next }, { replace: true })
  }, [setParams])
  const pairWith = useCallback((roomId: string, taskId: string) => {
    setPairError("")
    pairKnowledgeRoom(baseUrl, roomId, taskId)
      .then(paired => { setState(paired); dropAgent() })
      .catch((err: Error) => { setPairError(err.message); dropAgent() })
  }, [baseUrl, dropAgent])

  useEffect(() => {
    let live = true
    setRoom(null)
    setError("")
    openKnowledgeRoom(baseUrl, path)
      .then(opened => { if (live) { setRoom(opened); setState(opened) } })
      .catch((err: Error) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [baseUrl, path])

  const roomId = room?.id
  const pairedTask = state?.paired_task
  const pairedRunning = state?.paired_running
  useEffect(() => {
    if (!roomId || !agent || state === null) return
    if (pairedTask === agent) { dropAgent(); return }
    if (pairedTask && pairedRunning) { setAsking(true); return }
    pairWith(roomId, agent)
  }, [roomId, agent, pairedTask, pairedRunning, state === null, dropAgent, pairWith]) // eslint-disable-line react-hooks/exhaustive-deps

  const onState = useCallback((next: KnowledgeRoomState) => setState(next), [])
  const close = async () => {
    if (!room) return
    setCloseError("")
    try {
      await closeKnowledgeRoom(baseUrl, room.id)
      navigate("/knowledge")
    } catch (err) {
      setCloseError((err as Error).message)
    }
  }

  const words = state ? saveWords(state, connection, now) : null
  const header = <PageHeader title="Knowledge" width="full"
    tabs={<ItemHeading back={{ to: "/knowledge", label: "All pages" }} title={room?.title ?? path.replace(/\.md$/i, "").split("/").pop()}
      meta={<>
        <span className="font-lw-mono">{room?.path ?? path}</span>
        {words && <span role="status" aria-live="polite"><Chip tone={words.tone}>{words.text}</Chip></span>}
        {state && outsideRecently(state, now) && <Chip tone="notice">Obsidian changed this page · merged</Chip>}
      </>} />}
    actions={room && <>
      <Button variant={micOn ? "primary" : "outline"} size="sm" aria-pressed={micOn} onClick={() => { setMicOn(on => !on); setVoice(null) }}
        title={micOn ? "Stop talking to the agent" : "Talk to the agent: each pause sends what you said"}>
        {micOn ? <MicOff size={14} aria-hidden="true" /> : <Mic size={14} aria-hidden="true" />}{micOn ? "Stop talking" : "Talk"}
      </Button>
      {room.url && <Button asChild variant="outline" size="sm"><a href={room.url}>Open in Obsidian</a></Button>}
      <Button variant="outline" size="sm" className="lg:hidden" onClick={() => setRailOpen(true)} aria-expanded={railOpen}><Bot size={14} aria-hidden="true" />Agent</Button>
      <Button variant="outline" size="sm" onClick={() => void close()} disabled={Boolean(state?.closing)}>Close room</Button>
    </>} />

  if (error) {
    return <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
      {header}
      <div className="p-4 sm:p-6"><InlineNotice variant="error">Could not open the page: {error}</InlineNotice></div>
    </div>
  }
  return <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
    {header}
    {closeError && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6">Could not close the room: {closeError}</InlineNotice>}
    {state?.save_error && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6">The page could not be saved: {state.save_error}. Your edits are kept in the room; it tries again.</InlineNotice>}
    {connection === "closed" && <InlineNotice variant="info" className="rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6">This room was closed. Open the page again to edit it.</InlineNotice>}
    {pairError && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6">Could not pair the agent: {pairError}</InlineNotice>}
    {asking && room && state && <InlineNotice variant="warning" className="rounded-none border-x-0 border-t-0 px-4 py-2 text-xs sm:px-6">
      <span>This room is paired with {state.paired_title || state.paired_task}. Move it to the agent whose card you opened (<span className="font-lw-mono">{agent}</span>)?</span>
      <span className="ml-2 inline-flex gap-2">
        <Button size="sm" onClick={() => pairWith(room.id, agent)}>Move it</Button>
        <Button size="sm" variant="outline" onClick={dropAgent}>Keep {state.paired_title || "it"}</Button>
      </span>
    </InlineNotice>}
    {(micOn || voice?.kind === "failed" || voice?.kind === "mic_failed") && <div role="status" aria-live="polite" className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-lw-line bg-lw-surface px-4 py-2 text-xs sm:px-6">
      <span className={voice?.kind === "failed" || voice?.kind === "mic_failed" ? "text-lw-error" : "text-lw-text"}>{voiceWords(voice, micOn)}</span>
      {latency !== null && <span className="text-lw-text-2 tabular-nums">{latencyWords(latency)}</span>}
    </div>}
    {!room && <LoadingState label="Opening the page…" />}
    {room && <div className="flex min-h-0 flex-1">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <Properties room={room} />
        <div className="min-h-0 flex-1 px-4 sm:px-6">
          <Suspense fallback={<LoadingState label="Loading the editor…" />}>
            <RoomEditor baseUrl={baseUrl} room={room} label={`${room.title}, Markdown`} onState={onState} onConnection={setConnection}
              micOn={micOn} onVoice={onVoice} onRemote={onRemote} />
          </Suspense>
        </div>
      </div>
      {state && <div className={cn("min-h-0 w-[25rem] max-w-[calc(100vw-1rem)] shrink-0 flex-col border-l border-lw-line",
        railOpen ? "fixed inset-y-2 right-2 z-40 flex overflow-hidden rounded-xl border shadow-[var(--shadow-lw-overlay)] lg:static lg:rounded-none lg:border-y-0 lg:border-r-0 lg:shadow-none" : "hidden lg:flex")}>
        <div className="flex justify-end border-b border-lw-line bg-lw-surface px-2 py-1 lg:hidden">
          <button type="button" aria-label="Close the agent's panel" onClick={() => setRailOpen(false)} className="flex size-9 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><X size={16} aria-hidden="true" /></button>
        </div>
        <RoomRail baseUrl={baseUrl} room={room} state={state} />
      </div>}
    </div>}
  </div>
}

// Properties is the page's frontmatter, read only: Legato writes updated
// and updated_by itself, and the rest is edited in Obsidian.
function Properties({ room }: { room: KnowledgeRoom }) {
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
