import { Bot, Eye, Mic, MicOff, PenLine } from "lucide-react"
import { lazy, Suspense, useState } from "react"
import { useNavigate, useParams } from "react-router-dom"
import { MarkdownBody } from "../components/MarkdownBody"
import { RoomRail } from "../components/knowledge/RoomRail"
import { AgentSide, MoveRoomQuestion, Properties, RoomNotice, VoiceLine } from "../components/knowledge/RoomParts"
import { useOpenRoom, useRoomPairing, useRoomVoice } from "../components/knowledge/roomHooks"
import { ItemHeading } from "../components/shell/ItemHeading"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { Chip } from "../components/ui/Chip"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { closeKnowledgeRoom, saveWords, type KnowledgeRoomState, type RoomConnection } from "../lib/knowledgeRooms"

const RoomEditor = lazy(() => import("../components/knowledge/RoomEditor"))

// outsideRecently is whether a change made outside the room was taken in
// within the last minute.
function outsideRecently(state: KnowledgeRoomState, now: number): boolean {
  return Boolean(state.outside_at) && now - Date.parse(state.outside_at!) < 60_000
}

// KnowledgeRoomPage is a knowledge page open in a room (LEG-1048): the
// page's Markdown in a live editor that every viewer and the room's agent
// edit together, saved to the vault a few seconds after the edits stop.
// Each page gets a room of its own, keyed, so nothing of the last page's
// state carries over when the address changes.
export function KnowledgeRoomPage() {
  const path = useParams()["*"] ?? ""
  const { baseUrl } = useServer()
  return <Room key={`${baseUrl}\0${path}`} baseUrl={baseUrl} path={path} />
}

function Room({ baseUrl, path }: { baseUrl: string; path: string }) {
  const navigate = useNavigate()
  const now = useNow(5_000)
  const { room, error, state, setState } = useOpenRoom(baseUrl, path)
  const pairing = useRoomPairing(baseUrl, room, state, setState)
  const voice = useRoomVoice()
  const [connection, setConnection] = useState<RoomConnection>("connecting")
  const [closeError, setCloseError] = useState("")
  const [railOpen, setRailOpen] = useState(false)
  const [preview, setPreview] = useState(false)
  const [text, setText] = useState("")
  const readOnly = Boolean(state?.closing) || connection === "closed"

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
    tabs={<ItemHeading back={{ to: "/knowledge", label: "All pages" }} title={room?.title ?? path.split("/").pop()}
      meta={<>
        <span className="font-lw-mono">{room?.path ?? path}</span>
        {words && <span role="status" aria-live="polite"><Chip tone={words.tone}>{words.text}</Chip></span>}
        {state && outsideRecently(state, now) && <Chip tone="notice">Changed outside the room · merged</Chip>}
      </>} />}
    actions={room && <>
      <Button variant={voice.micOn ? "primary" : "outline"} size="sm" aria-pressed={voice.micOn} onClick={voice.toggle} disabled={readOnly}
        title={voice.micOn ? "Stop talking to the agent" : "Talk to the agent: each pause sends what you said"}>
        {voice.micOn ? <MicOff size={14} aria-hidden="true" /> : <Mic size={14} aria-hidden="true" />}{voice.micOn ? "Stop talking" : "Talk"}
      </Button>
      <Button variant="outline" size="sm" aria-pressed={preview} onClick={() => setPreview(on => !on)}>
        {preview ? <PenLine size={14} aria-hidden="true" /> : <Eye size={14} aria-hidden="true" />}{preview ? "Edit" : "Preview"}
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
    {closeError && <RoomNotice variant="error">Could not close the room: {closeError}</RoomNotice>}
    {state?.save_error && <RoomNotice variant="error">The page could not be saved: {state.save_error}. Your edits are kept in the room; mend the text and it saves.</RoomNotice>}
    {connection === "closed" && <RoomNotice variant="info">This room was closed. Open the page again to edit it.</RoomNotice>}
    {pairing.pairError && <RoomNotice variant="error">Could not pair the agent: {pairing.pairError}</RoomNotice>}
    {pairing.notice && <RoomNotice variant="info">{pairing.notice}</RoomNotice>}
    {pairing.asking && room && state && <MoveRoomQuestion state={state} agent={pairing.agent} onMove={() => pairing.pairWith(room.id, pairing.agent)} onKeep={pairing.dropAgent} />}
    <VoiceLine micOn={voice.micOn} voice={voice.voice} latency={voice.latency} />
    {!room && <LoadingState label="Opening the page…" />}
    {room && <div className="flex min-h-0 flex-1">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <Properties room={room} />
        {preview && <div className="min-h-0 flex-1 overflow-y-auto px-4 py-6 sm:px-6">
          <div className="mx-auto max-w-[72ch]"><MarkdownBody body={text} skipHtml /></div>
        </div>}
        <div className={preview ? "hidden" : "min-h-0 flex-1 px-4 sm:px-6"}>
          <Suspense fallback={<LoadingState label="Loading the editor…" />}>
            <RoomEditor baseUrl={baseUrl} room={room} label={`${room.title}, Markdown`} readOnly={readOnly} agentName={state?.paired_title ?? ""}
              onState={setState} onConnection={setConnection} micOn={voice.micOn} onVoice={voice.onVoice} onRemote={voice.onRemote} onText={setText} />
          </Suspense>
        </div>
      </div>
      {state && <AgentSide open={railOpen} onClose={() => setRailOpen(false)}><RoomRail baseUrl={baseUrl} room={room} state={state} /></AgentSide>}
    </div>}
  </div>
}
