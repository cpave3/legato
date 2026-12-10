import { lazy, Suspense, useCallback, useEffect, useState } from "react"
import { useNavigate, useParams } from "react-router-dom"
import { ItemHeading } from "../components/shell/ItemHeading"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { Chip } from "../components/ui/Chip"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { closeKnowledgeRoom, openKnowledgeRoom, saveWords, type KnowledgeRoom, type KnowledgeRoomState, type RoomConnection } from "../lib/knowledgeRooms"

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

  useEffect(() => {
    let live = true
    setRoom(null)
    setError("")
    openKnowledgeRoom(baseUrl, path)
      .then(opened => { if (live) { setRoom(opened); setState(opened) } })
      .catch((err: Error) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [baseUrl, path])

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
    actions={room && <Button variant="outline" size="sm" onClick={() => void close()} disabled={Boolean(state?.closing)}>Close room</Button>} />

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
    {!room && <LoadingState label="Opening the page…" />}
    {room && <>
      <Properties room={room} />
      <div className="min-h-0 flex-1 px-4 sm:px-6">
        <Suspense fallback={<LoadingState label="Loading the editor…" />}>
          <RoomEditor baseUrl={baseUrl} room={room} label={`${room.title}, Markdown`} onState={onState} onConnection={setConnection} />
        </Suspense>
      </div>
    </>}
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
