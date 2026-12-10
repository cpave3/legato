import { useCallback, useEffect, useRef, useState, type RefObject } from "react"
import { useSearchParams } from "react-router-dom"
import { microphone, microphoneMessage } from "../../lib/microphone"
import type { RoomSocket } from "./roomSocket"
import { fetchPairableAgents, openKnowledgeRoom, pairKnowledgeRoom, type KnowledgeRoom, type KnowledgeRoomState, type RoomVoice } from "../../lib/knowledgeRooms"

// useOpenRoom opens a page's room (or joins it) and keeps how its saving
// stands, which the room's socket updates. The page renders it keyed by
// the page, so a new page starts with none of the last one's state.
export function useOpenRoom(baseUrl: string, path: string) {
  const [room, setRoom] = useState<KnowledgeRoom | null>(null)
  const [error, setError] = useState("")
  const [state, setState] = useState<KnowledgeRoomState | null>(null)
  useEffect(() => {
    let live = true
    openKnowledgeRoom(baseUrl, path)
      .then(opened => { if (live) { setRoom(opened); setState(opened) } })
      .catch((err: Error) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [baseUrl, path])
  return { room, error, state, setState }
}

// What useRoomPairing decided about the agent whose card opened the room.
type Wanted = "checking" | "ask" | "done"

// useRoomPairing pairs the room with the agent whose page card opened it
// (?agent=), when that agent runs: at once when no running agent holds the
// room, else after the operator says to move it. An agent that does not
// run is passed over with a notice.
export function useRoomPairing(baseUrl: string, room: KnowledgeRoom | null, state: KnowledgeRoomState | null, setState: (state: KnowledgeRoomState) => void) {
  const [params, setParams] = useSearchParams()
  const agent = params.get("agent") ?? ""
  const [wanted, setWanted] = useState<Wanted>("checking")
  const [pairError, setPairError] = useState("")
  const [notice, setNotice] = useState("")
  const dropAgent = useCallback(() => {
    setWanted("done")
    setParams(current => { const next = new URLSearchParams(current); next.delete("agent"); return next }, { replace: true })
  }, [setParams])
  const pairWith = useCallback((roomId: string, taskId: string) => {
    setPairError("")
    pairKnowledgeRoom(baseUrl, roomId, taskId)
      .then(paired => { setState(paired); dropAgent() })
      .catch((err: Error) => { setPairError(err.message); dropAgent() })
  }, [baseUrl, dropAgent, setState])
  const roomId = room?.id
  const loaded = state !== null
  const pairedTask = state?.paired_task
  const pairedRunning = state?.paired_running
  useEffect(() => {
    if (!roomId || !agent || !loaded || wanted !== "checking") return
    if (pairedTask === agent) { dropAgent(); return }
    let live = true
    fetchPairableAgents(baseUrl)
      .then(agents => {
        if (!live) return
        if (!agents.some(a => a.task_id === agent)) {
          setNotice(`The agent of ${agent} is not running, so the room is not paired with it. Start it, or pair another with Pair with….`)
          dropAgent()
        } else if (pairedTask && pairedRunning) {
          setWanted("ask")
        } else {
          pairWith(roomId, agent)
        }
      })
      .catch((err: Error) => { if (live) { setPairError(err.message); dropAgent() } })
    return () => { live = false }
  }, [baseUrl, roomId, agent, loaded, wanted, pairedTask, pairedRunning, dropAgent, pairWith])
  return { agent, asking: wanted === "ask" && Boolean(agent), pairError, notice, dropAgent, pairWith }
}

// useRoomVoice is the room's open microphone: whether it is on, what it
// heard last, and the time from the end of the last spoken turn to the
// agent's first edit after it. What the room says while the microphone is
// off is ignored, but for why it stopped.
export function useRoomVoice() {
  const [micOn, setMicOn] = useState(false)
  const micOnRef = useRef(false)
  useEffect(() => { micOnRef.current = micOn }, [micOn])
  const [voice, setVoice] = useState<RoomVoice | null>(null)
  const [latency, setLatency] = useState<number | null>(null)
  const heardAt = useRef<{ at: number; toText: number } | null>(null)
  const onVoice = useCallback((next: RoomVoice) => {
    const stops = next.kind === "mic_failed" || next.kind === "unavailable"
    if (next.kind === "off" || (!micOnRef.current && !stops && next.kind !== "failed")) return
    setVoice(next)
    if (stops) setMicOn(false)
    if (next.kind === "heard") heardAt.current = { at: Date.now(), toText: next.to_text_ms ?? 0 }
  }, [])
  const onRemote = useCallback((kind: string) => {
    const heard = heardAt.current
    if (kind !== "agent" || !heard) return
    heardAt.current = null
    setLatency(heard.toText + Date.now() - heard.at)
  }, [])
  const toggle = useCallback(() => { setMicOn(on => !on); setVoice(null) }, [])
  return { micOn, voice, latency, onVoice, onRemote, toggle }
}

// useRoomMic streams the microphone to the room while micOn, as 16 kHz PCM
// frames over its socket, through the shared microphone (the app's stream,
// else the browser's; see lib/microphone.ts). It asks the room to listen
// only once the microphone has started; one that cannot start, or stops, is
// told to onVoice as mic_failed, in the microphone's own words, which say
// where to allow it. Turning it off, or a capture superseded, says nothing.
export function useRoomMic(micOn: boolean, socket: RefObject<RoomSocket | null>, onVoice: RefObject<((voice: RoomVoice) => void) | undefined>) {
  const micWanted = useRef(false)
  useEffect(() => {
    if (!micOn) return
    const failed = (text: string) => onVoice.current?.({ kind: "mic_failed", text })
    const mic = microphone({ live: true })
    let stopped = false
    mic.start(pcm => { if (!stopped) socket.current?.sendAudio(pcm) }, {
      onStopped: (why) => { if (!stopped) failed(why ? `the microphone stopped: ${why}` : "the microphone stopped") },
    })
      .then(() => {
        if (stopped) return
        micWanted.current = true
        socket.current?.send({ type: "voice", on: true })
      })
      .catch((err: unknown) => { if (!stopped) failed(microphoneMessage(err)) })
    return () => {
      stopped = true
      micWanted.current = false
      mic.cancel()
      // The room's socket now, not when this began: it may have been made
      // again since, and it is the one to tell.
      // eslint-disable-next-line react-hooks/exhaustive-deps
      socket.current?.send({ type: "voice", on: false })
    }
  }, [micOn, socket, onVoice])
  return micWanted
}
