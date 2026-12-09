import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// A download's progress, by file.
export interface LocalVoiceFile {
  name: string
  done: number
  total: number
}

// What the settings now would set up: the model, its quantisation and the
// accelerator auto resolved to.
export interface LocalVoicePlan {
  model: string
  quant: string
  accelerator: string
  requested: string
  download_bytes: number
}

export interface LocalVoiceSetup {
  running: boolean
  step?: string
  files?: LocalVoiceFile[]
  plan?: LocalVoicePlan
  error?: string
  done?: boolean
}

// The runtime: ready, starting, restarting, failed, stopped or not_set_up.
export interface LocalVoiceRuntime {
  backend: string
  model?: string
  quant?: string
  accelerator?: string
  fallback?: boolean
  state?: string
  detail?: string
}

// GET /api/voice/local.
export interface LocalVoiceStatus {
  // This Legato transcribes with it (voice.backend was local at its start).
  active: boolean
  plan?: LocalVoicePlan
  plan_error?: string
  installed: boolean
  disk_bytes: number
  setup: LocalVoiceSetup
  runtime: LocalVoiceRuntime
}

export async function fetchLocalVoice(baseUrl: string): Promise<LocalVoiceStatus> {
  return okJSON<LocalVoiceStatus>(await apiFetch(baseUrl, "/api/voice/local"))
}

// setUpLocalVoice starts the download of the pinned runtime and model the
// settings name; the status follows it.
export async function setUpLocalVoice(baseUrl: string): Promise<LocalVoiceStatus> {
  return okJSON<LocalVoiceStatus>(await apiFetch(baseUrl, "/api/voice/local/setup", { method: "POST" }))
}

// removeLocalVoice deletes the runtime and models, answering the bytes freed.
export async function removeLocalVoice(baseUrl: string): Promise<number> {
  const body = await okJSON<{ freed_bytes: number }>(await apiFetch(baseUrl, "/api/voice/local", { method: "DELETE" }))
  return body.freed_bytes
}

// bytes is a size for people: 525 MB, 2.31 GB.
export function bytes(n: number): string {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(2)} GB`
  if (n >= 1 << 20) return `${Math.round(n / (1 << 20))} MB`
  if (n >= 1 << 10) return `${Math.round(n / (1 << 10))} KB`
  return `${n} B`
}
