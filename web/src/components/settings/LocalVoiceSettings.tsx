import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Download, Mic, Trash2 } from "lucide-react"
import { bytes, fetchLocalVoice, removeLocalVoice, setUpLocalVoice, type LocalVoiceStatus } from "../../lib/localVoice"
import { queryKeys } from "../../lib/query"
import { couldNot } from "../../lib/couldNot"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { useConfirm } from "../ui/useConfirm"
import { SettingsCard } from "./SettingsUI"

// How often the card reads the status: often while a setup downloads,
// rarely otherwise.
const busyMs = 1_000
const idleMs = 15_000

// runtimeLine is how the local runtime stands, in words.
function runtimeLine(s: LocalVoiceStatus): { text: string; variant: "success" | "info" | "warning" | "error" } {
  const r = s.runtime
  const what = [r.model, r.quant, r.accelerator && `on ${r.accelerator}`].filter(Boolean).join(" ")
  if (!s.active) {
    return s.installed
      ? { text: `Set up: ${what}. Set Transcription to local and restart Legato to dictate with it.`, variant: "info" }
      : { text: "Not set up. Dictation uses the Whisper server.", variant: "info" }
  }
  switch (r.state) {
    case "ready": return r.fallback
      ? { text: `Running ${what}, on the CPU because the GPU runtime failed to start.`, variant: "warning" }
      : { text: `Running ${what}.`, variant: "success" }
    case "starting": return { text: `Loading ${what}.`, variant: "info" }
    case "not_set_up": return { text: "Not set up: dictation fails until you set it up.", variant: "warning" }
    default: return { text: `The runtime is ${r.state ?? "unknown"}.`, variant: "error" }
  }
}

// progressOf is a setup's bytes so far, of all its files.
function progressOf(s: LocalVoiceStatus) {
  const files = s.setup.files ?? []
  const done = files.reduce((n, f) => n + f.done, 0)
  const total = files.reduce((n, f) => n + f.total, 0)
  return { done, total, percent: total > 0 ? Math.floor((done * 100) / total) : 0 }
}

// StateNotice is how the runtime stands, with why when it is not running.
function StateNotice({ s }: { s: LocalVoiceStatus }) {
  const line = runtimeLine(s)
  const detail = s.active && s.runtime.state !== "ready" ? s.runtime.detail : undefined
  return (
    <InlineNotice variant={line.variant}><span data-testid="local-voice-state">{line.text}</span>
      {detail && <span className="block text-lw-text-2">{detail}</span>}
    </InlineNotice>
  )
}

// PlanLine says what a setup with the settings now would download.
function PlanLine({ s }: { s: LocalVoiceStatus }) {
  if (s.plan_error) return <InlineNotice variant="error">{`Could not choose what to set up: ${s.plan_error}`}</InlineNotice>
  if (!s.plan || s.installed || s.setup.running) return null
  const slow = s.plan.accelerator === "cpu" && s.plan.model === "transcribe-2"
  return (
    <p className="text-lw-text-2">
      With the settings now: <span className="font-mono">{s.plan.model}</span> ({s.plan.quant}) on {s.plan.accelerator}, {bytes(s.plan.download_bytes)} to download.
      {slow && " The 2B model runs at about real time on a CPU: Nano is better for dictation there."}
    </p>
  )
}

// SetupProgress is a running setup's step and bytes, or how it failed.
function SetupProgress({ s }: { s: LocalVoiceStatus }) {
  if (!s.setup.running) {
    return s.setup.error ? <InlineNotice variant="error">{`Could not set up local transcription: ${s.setup.error}`}</InlineNotice> : null
  }
  const { done, total, percent } = progressOf(s)
  return (
    <div role="status" className="flex flex-col gap-1">
      <span>{s.setup.step}</span>
      <div role="progressbar" aria-label="Download progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}
        className="h-1 max-w-xs overflow-hidden rounded-full bg-lw-raised">
        <div className="h-full rounded-full bg-lw-live transition-[width] duration-300 motion-reduce:transition-none" style={{ width: `${percent}%` }} />
      </div>
      <span className="font-mono tabular-nums text-lw-text-2">{bytes(done)} of {bytes(total)} ({percent}%)</span>
    </div>
  )
}

// Actions are Set up (until it is installed) and Remove (while files are
// on disk), with the size on disk.
function Actions({ s, busy, onSetUp, onRemove }: { s: LocalVoiceStatus; busy: { setup: boolean; remove: boolean }; onSetUp: () => void; onRemove: () => void }) {
  const onDisk = s.disk_bytes > 0
  return (
    <div className="flex flex-wrap items-center gap-2">
      {!s.installed && <Button variant="primary" size="sm" disabled={s.setup.running || busy.setup || !s.plan} onClick={onSetUp}>
        <Download className="size-4" aria-hidden />Set up local transcription
      </Button>}
      {onDisk && <Button variant="danger-outline" size="sm" disabled={busy.remove} onClick={onRemove}>
        <Trash2 className="size-4" aria-hidden />Remove
      </Button>}
      {onDisk && <span className="text-lw-text-2">On disk: <span className="font-mono tabular-nums">{bytes(s.disk_bytes)}</span></span>}
    </div>
  )
}

// LocalVoiceSettings sets up, shows and removes local transcription:
// Cohere Transcribe 2 in a runtime Legato downloads, checks against the
// hashes pinned in its source, and runs itself.
export function LocalVoiceSettings({ baseUrl }: { baseUrl: string }) {
  const queryClient = useQueryClient()
  const { confirm, dialog } = useConfirm()
  const [freed, setFreed] = useState<number | null>(null)
  const status = useQuery({
    queryKey: queryKeys.localVoice(baseUrl),
    queryFn: () => fetchLocalVoice(baseUrl),
    refetchInterval: (q) => (q.state.data?.setup.running ? busyMs : idleMs),
  })
  const setup = useMutation({
    mutationFn: () => setUpLocalVoice(baseUrl),
    onSuccess: (next) => { setFreed(null); queryClient.setQueryData(queryKeys.localVoice(baseUrl), next) },
  })
  const remove = useMutation({
    mutationFn: () => removeLocalVoice(baseUrl),
    onSuccess: (n) => { setFreed(n); void queryClient.invalidateQueries({ queryKey: queryKeys.localVoice(baseUrl) }) },
  })
  const s = status.data

  const onRemove = async (size: number) => {
    const yes = await confirm({
      title: "Remove local transcription",
      message: `This deletes the runtime and the models (${bytes(size)}). Dictation with the local backend stops until you set it up again.`,
      confirmLabel: "Remove local transcription",
      destructive: true,
    })
    if (yes) remove.mutate()
  }

  return (
    <SettingsCard id="local-voice" icon={Mic} title="Local transcription"
      description="Cohere Transcribe 2, run on this machine with no other server. Legato downloads a pinned runtime and model and checks each against its SHA-256.">
      <div className="flex flex-col gap-3 text-sm">
        {status.isError && <InlineNotice variant="error">{couldNot("read local transcription", status.error)}</InlineNotice>}
        {s && <StateNotice s={s} />}
        {s && <PlanLine s={s} />}
        {s && <SetupProgress s={s} />}
        {setup.isError && <InlineNotice variant="error">{couldNot("start the setup", setup.error)}</InlineNotice>}
        {remove.isError && <InlineNotice variant="error">{couldNot("remove local transcription", remove.error)}</InlineNotice>}
        {freed !== null && <p role="status" className="text-lw-text-2">Removed, freeing {bytes(freed)}.</p>}
        {s && <Actions s={s} busy={{ setup: setup.isPending, remove: remove.isPending }} onSetUp={() => setup.mutate()} onRemove={() => void onRemove(s.disk_bytes)} />}
      </div>
      {dialog}
    </SettingsCard>
  )
}
