import { useEffect, useId, useState, type ReactNode } from "react"
import { useServer } from "../hooks/useServer"
import { fetchCloneProvision, provisionClone, type CloneProvisionView } from "../lib/cloneProvision"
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

function Commands({ state }: { state: NonNullable<CloneProvisionView["commands"]> }) {
  if (state === "ok") return <span>Succeeded</span>
  if (state === "running") return <span className="text-lw-text-2">Not finished</span>
  return <span className="text-lw-needs">Failed. The output is in <code className="font-lw-mono text-xs">.git/legato-setup.log</code>.</span>
}

function Given({ given, commands }: { given: NonNullable<CloneProvisionView["provision"]>; commands: CloneProvisionView["commands"] }) {
  return (
    <dl className="m-0 space-y-2">
      {given.file && <Row label="From"><span className="font-lw-mono text-xs">{given.file}</span></Row>}
      <Files label="Copied" names={given.copied} />
      <Files label="Linked" names={given.linked} />
      <Files label="Kept as they were" names={given.kept} />
      {given.skipped.length > 0 && (
        <Row label="Not given">
          <ul className="m-0 list-none space-y-0.5 p-0 text-lw-needs">
            {given.skipped.map((skip) => <li key={skip.name} className="break-words">{skip.name}: {skip.why}</li>)}
          </ul>
        </Row>
      )}
      {given.problem && <Row label="Problem"><span className="break-words text-lw-needs">{given.problem}</span></Row>}
      {commands && <Row label="Commands"><Commands state={commands} /></Row>}
    </dl>
  )
}

const message = (err: unknown) => err instanceof Error ? err.message : String(err)

// A clone's provisioning, read on opening and replaced by again().
function useCloneProvision(baseUrl: string, cloneId: number) {
  const [view, setView] = useState<CloneProvisionView | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let live = true
    fetchCloneProvision(baseUrl, cloneId)
      .then((got) => { if (live) setView(got) })
      .catch((err: unknown) => { if (live) setError(message(err)) })
    return () => { live = false }
  }, [baseUrl, cloneId])

  const again = async () => {
    setBusy(true)
    setError("")
    try {
      setView(await provisionClone(baseUrl, cloneId))
    } catch (err) {
      setError(message(err))
    } finally {
      setBusy(false)
    }
  }
  return { view, error, busy, again }
}

function Again({ given, busy, onClick }: { given: boolean; busy: boolean; onClick: () => void }) {
  const label = given ? "Provision again" : "Provision"
  return (
    <div className="mt-2">
      <Button size="sm" variant="outline" disabled={busy} onClick={onClick}>{busy ? "Provisioning…" : label}</Button>
    </div>
  )
}

// CloneProvisionSection is what an agent's clone was given of the operator's
// local files, in its Agent info: names only. Nothing for an agent in no
// clone, and for a repository whose clones get none.
export function CloneProvisionSection({ clone }: { clone?: { id?: number } }) {
  return clone?.id ? <Provisioned cloneId={clone.id} /> : null
}

function Provisioned({ cloneId }: { cloneId: number }) {
  const { baseUrl } = useServer()
  const { view, error, busy, again } = useCloneProvision(baseUrl, cloneId)
  const shown = view !== null && (view.mode !== "" || view.provision !== undefined)
  if (!shown && !error) return null
  return (
    <section aria-label="Local files">
      <h3 className="mb-2 text-[11px] font-semibold uppercase tracking-[1px] text-lw-faint">Local files</h3>
      {view?.provision && <Given given={view.provision} commands={view.commands} />}
      {view?.mode && <Again given={view.provision !== undefined} busy={busy} onClick={() => void again()} />}
      <Told tasks={view?.told ?? []} />
      {error && <p role="alert" className="mb-0 mt-1 text-xs text-lw-error">{error}</p>}
    </section>
  )
}

function Told({ tasks }: { tasks: string[] }) {
  if (tasks.length === 0) return null
  return <p role="status" className="mb-0 mt-1 text-xs text-lw-text-2">Told {tasks.join(", ")} to run the commands.</p>
}
