import { useCallback, useEffect, useRef, useState } from "react"
import { apiFetch } from "../lib/api"
import { microphone, microphoneMessage, type Microphone } from "../lib/microphone"
import type { RecordingState, VoiceRecorder } from "../lib/voiceRecorder"

export interface VoiceRecorderOptions {
  agentId?: string
  agentKind?: string
  baseUrl: string
  // Only return the text; never send it to the agent.
  transcriptionOnly?: boolean
  onTranscription?: (text: string) => void
}

const LEVELS = 24

// The frames of a recording as one run of samples.
function merge(chunks: Int16Array[]): Int16Array {
  const merged = new Int16Array(chunks.reduce((sum, chunk) => sum + chunk.length, 0))
  let offset = 0
  for (const chunk of chunks) {
    merged.set(chunk, offset)
    offset += chunk.length
  }
  return merged
}

// useVoiceRecorder records the microphone as 16 kHz samples and has Legato's
// server transcribe them. The microphone is the shared one (the Legato
// app's, else the browser's; see lib/microphone.ts). Whoever uses it draws
// the recording.
export function useVoiceRecorder({ agentId, agentKind, baseUrl, transcriptionOnly = false, onTranscription }: VoiceRecorderOptions): VoiceRecorder {
  const [state, setState] = useState<RecordingState>("idle")
  const [error, setError] = useState("")
  const [seconds, setSeconds] = useState(0)
  const [levels, setLevels] = useState<number[]>([])
  const micRef = useRef<Microphone | null>(null)
  const chunksRef = useRef<Int16Array[]>([])
  const stateRef = useRef<RecordingState>("idle")
  const timersRef = useRef<number[]>([])
  stateRef.current = state

  const later = useCallback((action: () => void, ms: number) => {
    timersRef.current.push(window.setTimeout(action, ms))
  }, [])

  const fail = useCallback((message: string, ms: number) => {
    setState("error")
    setError(message)
    later(() => setState("idle"), ms)
  }, [later])

  useEffect(() => () => {
    micRef.current?.cancel()
    micRef.current = null
    timersRef.current.forEach((timer) => window.clearTimeout(timer))
  }, [])

  // The clock of a recording.
  useEffect(() => {
    if (state !== "recording") return
    const started = Date.now()
    const timer = window.setInterval(() => setSeconds(Math.floor((Date.now() - started) / 1000)), 250)
    return () => window.clearInterval(timer)
  }, [state])

  const addLevel = useCallback((level: number) => {
    setLevels((current) => [...current.slice(-(LEVELS - 1)), level])
  }, [])

  // start asks for the microphone and returns: the state turns to
  // recording once the microphone records (the app may first ask the person
  // for it), or to error.
  const start = useCallback(async () => {
    if (stateRef.current !== "idle" || micRef.current) return
    const mic = microphone()
    micRef.current = mic
    chunksRef.current = []
    mic.start((pcm, level) => {
      chunksRef.current.push(new Int16Array(pcm))
      if (mic.live) addLevel(level)
    }, {
      onLevel: addLevel,
      onStopped: (why) => {
        if (micRef.current !== mic) return
        micRef.current = null
        fail(why || "The microphone stopped.", 5000)
      },
    }).then(() => {
      if (micRef.current !== mic) return
      setSeconds(0)
      setLevels([])
      setError("")
      setState("recording")
    }, (reason: unknown) => {
      if (micRef.current !== mic) return
      micRef.current = null
      fail(microphoneMessage(reason), 5000)
    })
  }, [addLevel, fail])

  // Sends the samples to Legato's server and hands back what it heard.
  const transcribe = useCallback(async (merged: Int16Array) => {
    try {
      const response = await apiFetch(baseUrl, "/api/voice/transcribe", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          agent_id: agentId || "",
          agent_kind: agentKind || "",
          transcription_only: transcriptionOnly,
          pcm: Array.from(new Uint8Array(merged.buffer)),
        }),
      })
      if (!response.ok) throw new Error(`Server returned ${response.status}`)
      const data = await response.json()
      if (data.error) throw new Error(data.error)

      onTranscription?.(data.text)
      setState("sent")
      later(() => setState("idle"), 2000)
    } catch (reason) {
      fail(reason instanceof Error ? reason.message : "Transcription failed", 3000)
    }
  }, [agentId, agentKind, baseUrl, fail, later, onTranscription, transcriptionOnly])

  const stop = useCallback(async () => {
    const mic = micRef.current
    if (stateRef.current !== "recording" || !mic) return
    setState("transcribing")
    try {
      await mic.stop()
    } catch (reason) {
      if (micRef.current === mic) micRef.current = null
      fail(microphoneMessage(reason), 3000)
      return
    }
    if (micRef.current !== mic) return
    micRef.current = null
    const merged = merge(chunksRef.current)
    chunksRef.current = []
    if (merged.length === 0) {
      fail("Nothing was recorded.", 3000)
      return
    }
    await transcribe(merged)
  }, [fail, transcribe])

  const cancel = useCallback(() => {
    micRef.current?.cancel()
    micRef.current = null
    chunksRef.current = []
    setState("idle")
    setError("")
  }, [])

  return { state, error, seconds, levels, start, stop, cancel }
}
