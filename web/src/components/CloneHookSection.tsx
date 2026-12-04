import { useEffect, useId, useState, type ReactNode } from "react"
import { useServer } from "../hooks/useServer"
import { fetchCloneHook, fetchCloneHookLog, runCloneHook, type CloneHookRecord, type CloneHookView } from "../lib/cloneHook"
import { Button } from "./ui/Button"

function Row({ label, children }: { label: string; children: ReactNode }) {
  const id = useId()
  return (
    <div className="grid gap-1 sm:grid-cols-[8.5rem_minmax(0,1fr)] sm:gap-3">
      <dt id={id} className="pt-1 text-xs text-lw-faint">{label}</dt>
      <dd aria-labelledby={id} className="m-0 min-w-0 pt-0.5 text-[13px] text-lw-text">{children}</dd>
    </div>
  )
}

function Files({ label, names }: { label: string; names: string[] }) {
  if (names.length === 0) return null
  return (
    <Row label={label}>
      <span className="flex flex-wrap gap-1">
        {names.map((name) => <span key={name} className="break-all rounded bg-lw-raised px-1.5 font-lw-mono text-xs">{name}</span>)}
      </span>
    </Row>
  )
}

const seconds = (ms: number) => `${(ms / 1000).toFixed(1)} s`

function outcome(r: CloneHookRecord): { text: string; bad: boolean } {
  switch (r.state) {
    case "ok": return { text: `Worked in ${seconds(r.duration_ms)}`, bad: false }
    case "failed": return { text: `Failed with exit ${r.exit_code} after ${seconds(r.duration_ms)}. Its files were not placed.`, bad: true }
    case "timed_out": return { text: `Ran too long and was stopped after ${seconds(r.duration_ms)}`, bad: true }
    case "files_skipped": return { text: "Some files could not go into the clone", bad: true }
    default: return { text: `Could not run: ${r.problem ?? "unknown"}`, bad: true }
  }
}

function LastRun({ record }: { record: CloneHookRecord }) {
  const { text, bad } = outcome(record)
  const when = new Date(record.started_at).toLocaleString()
  return (
    <dl className="m-0 space-y-2">
      <Row label="Last run">
        <span className={bad ? "text-lw-needs" : undefined}>{text}</span>
        <span className="block text-xs text-lw-faint">{record.event === "again" ? "Run again" : "On the clone's creation"} · {when}</span>
      </Row>
      <Files label="Placed" names={record.placed} />
      {record.skipped.length > 0 && (
        <Row label="Not placed">
          <ul className="m-0 list-none space-y-0.5 p-0 text-lw-needs">
            {record.skipped.map((skip) => <li key={skip.name} className="break-words">{skip.name}: {skip.why}</li>)}
          </ul>
        </Row>
      )}
    </dl>
  )
}

const message = (err: unknown) => err instanceof Error ? err.message : String(err)

// A clone's hook, read on opening and replaced by again().
function useCloneHook(baseUrl: string, cloneId: number) {
  const [view, setView] = useState<CloneHookView | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [output, setOutput] = useState<string | null>(null)

  useEffect(() => {
    let live = true
    fetchCloneHook(baseUrl, cloneId)
      .then((got) => { if (live) setView(got) })
      .catch((err: unknown) => { if (live) setError(message(err)) })
    return () => { live = false }
  }, [baseUrl, cloneId])

  const act = async (work: () => Promise<void>) => {
    setBusy(true)
    setError("")
    try {
      await work()
    } catch (err) {
      setError(message(err))
    } finally {
      setBusy(false)
    }
  }
  const again = () => act(async () => {
    setOutput(null)
    setView(await runCloneHook(baseUrl, cloneId))
  })
  const show = () => act(async () => setOutput(await fetchCloneHookLog(baseUrl, cloneId)))
  return { view, error, busy, output, again, show }
}

// CloneHookSection is how the operator's clone hook ran on an agent's clone,
// in its Agent info and on the Job clones page: file names only, its output
// on request. Nothing for an agent in no clone, or for a repository with no
// hook that never ran one.
export function CloneHookSection({ clone }: { clone?: { id?: number } }) {
  return clone?.id ? <Hooked cloneId={clone.id} /> : null
}

// CloneHookDetails is the same for a list of clones: read only once opened,
// so a list does not ask for every clone's hook.
export function CloneHookDetails({ clone }: { clone: { id: number } }) {
  const [open, setOpen] = useState(false)
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary className="cursor-pointer text-sm text-lw-text-2">Clone hook</summary>
      {open && <div className="mt-2"><Hooked cloneId={clone.id} titled={false} none="No clone hook is set for this repository, and none has run here." /></div>}
    </details>
  )
}

function Actions({ view, busy, outputShown, onAgain, onShow }: {
  view: CloneHookView; busy: boolean; outputShown: boolean; onAgain: () => void; onShow: () => void
}) {
  const again = view.record ? "Run hook again" : "Run hook"
  return (
    <>
      <div className="mt-2 flex flex-wrap gap-2">
        {view.configured && <Button size="sm" variant="outline" disabled={busy} onClick={onAgain}>{busy ? "Running…" : again}</Button>}
        {view.has_log && !outputShown && <Button size="sm" variant="ghost" disabled={busy} onClick={onShow}>Show output</Button>}
      </div>
      {view.configured && <p className="mb-0 mt-1 text-xs text-lw-faint">Runs on this machine as you, outside the sandbox.</p>}
    </>
  )
}

function Output({ text }: { text: string }) {
  return (
    <pre aria-label="Hook output" className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded bg-lw-raised p-2 font-lw-mono text-xs text-lw-text">
      {text || "(no output)"}
    </pre>
  )
}

function Hooked({ cloneId, none, titled = true }: { cloneId: number; none?: string; titled?: boolean }) {
  const { baseUrl } = useServer()
  const { view, error, busy, output, again, show } = useCloneHook(baseUrl, cloneId)
  const shown = view !== null && (view.configured || view.record !== undefined)
  if (!shown) {
    if (error) return <p role="alert" className="m-0 text-xs text-lw-error">{error}</p>
    return none && view !== null ? <p className="m-0 text-[13px] text-lw-text-2">{none}</p> : null
  }
  return (
    <section aria-label="Clone hook">
      {titled && <h3 className="mb-2 text-[11px] font-semibold uppercase tracking-[1px] text-lw-faint">Clone hook</h3>}
      {view.record ? <LastRun record={view.record} /> : <p className="m-0 text-[13px] text-lw-text-2">The hook has not run on this clone.</p>}
      <Actions view={view} busy={busy} outputShown={output !== null} onAgain={() => void again()} onShow={() => void show()} />
      {output !== null && <Output text={output} />}
      {view.told.length > 0 && <p role="status" className="mb-0 mt-1 text-xs text-lw-text-2">Told {view.told.join(", ")} which files changed.</p>}
      {error && <p role="alert" className="mb-0 mt-1 text-xs text-lw-error">{error}</p>}
    </section>
  )
}
