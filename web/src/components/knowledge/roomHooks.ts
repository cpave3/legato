import { useCallback, useEffect, useRef, useState, type RefObject } from "react"
import { useSearchParams } from "react-router-dom"
import { voiceAudio } from "../../voice/audio"
import type { RoomSocket } from "./roomSocket"
import { openKnowledgeRoom, pairKnowledgeRoom, type KnowledgeRoom, type KnowledgeRoomState, type RoomVoice } from "../../lib/knowledgeRooms"

// useOpenRoom opens a page's room (or joins it) and keeps how its saving
// stands, which the room's socket updates.
export function useOpenRoom(baseUrl: string, path: string) {
  const [room, setRoom] = useState<KnowledgeRoom | null>(null)
  const [error, setError] = useState("")
  const [state, setState] = useState<KnowledgeRoomState | null>(null)
  useEffect(() => {
    let live = true
    setRoom(null)
    setError("")
    openKnowledgeRoom(baseUrl, path)
      .then(opened => { if (live) { setRoom(opened); setState(opened) } })
      .catch((err: Error) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [baseUrl, path])
  return { room, error, state, setState }
}

// useRoomPairing pairs the room with the agent whose page card opened it
// (?agent=): at once when no running agent holds the room, else after the
// operator says to move it.
export function useRoomPairing(baseUrl: string, room: KnowledgeRoom | null, state: KnowledgeRoomState | null, setState: (state: KnowledgeRoomState) => void) {
  const [params, setParams] = useSearchParams()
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
  }, [baseUrl, dropAgent, setState])
  const roomId = room?.id
  const loaded = state !== null
  const pairedTask = state?.paired_task
  const pairedRunning = state?.paired_running
  useEffect(() => {
    if (!roomId || !agent || !loaded) return
    if (pairedTask === agent) dropAgent()
    else if (pairedTask && pairedRunning) setAsking(true)
    else pairWith(roomId, agent)
  }, [roomId, agent, loaded, pairedTask, pairedRunning, dropAgent, pairWith])
  return { agent, asking, pairError, dropAgent, pairWith }
}

// useRoomVoice is the room's open microphone: whether it is on, what it
// heard last, and the time from the end of the last spoken turn to the
// agent's first edit after it.
export function useRoomVoice() {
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
  const toggle = useCallback(() => { setMicOn(on => !on); setVoice(null) }, [])
  return { micOn, voice, latency, onVoice, onRemote, toggle }
}

// useRoomMic streams the microphone to the room while micOn, as 16 kHz PCM
// frames over its socket; a microphone that cannot start, or stops, is
// told to onVoice as mic_failed.
export function useRoomMic(baseUrl: string, micOn: boolean, socket: RefObject<RoomSocket | null>, onVoice: RefObject<((voice: RoomVoice) => void) | undefined>) {
  const micWanted = useRef(micOn)
  useEffect(() => {
    micWanted.current = micOn
    socket.current?.send({ type: "voice", on: micOn })
    if (!micOn) return
    const failed = (text: string) => onVoice.current?.({ kind: "mic_failed", text })
    const audio = voiceAudio(baseUrl)
    if (!audio) {
      failed("this page cannot use the microphone (it needs HTTPS or the app)")
      return
    }
    let stopped = false
    audio.startCapture(pcm => { if (!stopped) socket.current?.sendAudio(pcm) }, () => failed("the microphone stopped"))
      .catch((err: Error) => failed(`the microphone could not start: ${err.message}`))
    return () => {
      stopped = true
      audio.stopCapture()
    }
  }, [micOn, baseUrl, socket, onVoice])
  return micWanted
}
