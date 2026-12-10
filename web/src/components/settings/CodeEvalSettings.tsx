import { useCallback, useEffect, useState } from "react"
import { Gauge } from "lucide-react"
import { SettingsCard } from "./SettingsUI"
import { Button } from "../ui/Button"
import {
  checkCodeEval, getCodeEval, installCodeEval, manageCodeEval, rollbackCodeEval, unpinCodeEval, type CodeEvalPart, type CodeEvalStatus,
} from "../../lib/codeeval"

// How often the status is read again, and more often while installing.
const refreshEvery = 30_000
const refreshInstalling = 2_000

const message = (reason: unknown) => (reason instanceof Error ? reason.message : String(reason))
const when = (iso?: string) => (iso ? new Date(iso).toLocaleString() : "")

const modeWords: Record<CodeEvalStatus["mode"], string> = {
  auto: "auto: installs a new release within the hour",
  ask: "ask: offers a new release in Attention",
  off: "off: never looks",
}

const partWords: Record<CodeEvalPart["state"], string> = {
  linked: "follows current",
  missing: "not linked yet",
  manual: "put there by hand",
  absent: "not in this build",
}

// CodeEvalSettings is CodeEval as this server keeps it: the version in use,
// the latest release, the last check and error, and what can be done. How
// it takes new releases is the codeeval.updates row beside it.
export function CodeEvalSettings({ baseUrl }: { baseUrl: string }) {
  const [status, setStatus] = useState<CodeEvalStatus | null>(null)
  const [loadError, setLoadError] = useState("")
  const [busy, setBusy] = useState("")
  const [error, setError] = useState("")

  const load = useCallback(async () => {
    try {
      setStatus(await getCodeEval(baseUrl))
      setLoadError("")
    } catch (reason) {
      setLoadError(message(reason))
    }
  }, [baseUrl])

  const installing = status?.installing ?? false
  useEffect(() => {
    void load()
    const timer = setInterval(() => { void load() }, installing ? refreshInstalling : refreshEvery)
    return () => clearInterval(timer)
  }, [load, installing])

  const run = async (what: string, action: () => Promise<unknown>) => {
    setBusy(what)
    setError("")
    try {
      await action()
    } catch (reason) {
      setError(message(reason))
    } finally {
      setBusy("")
      await load()
    }
  }

  if (!status) {
    if (!loadError) return null
    return (
      <SettingsCard id="codeeval" icon={Gauge} title="CodeEval">
        <p role="alert" className="text-sm text-lw-error">Could not read CodeEval's state: {loadError}</p>
      </SettingsCard>
    )
  }
  const working = busy !== "" || status.installing

  return (
    <SettingsCard id="codeeval" icon={Gauge} title="CodeEval"
      description={<>CodeEval's releases from GitHub, with its managed hook, plugin and skill, kept in <code className="font-lw-mono text-lw-text">{status.root}</code>. An update switches all of them together; agents already running keep the version they started with.</>}>
      <div className="flex flex-col gap-3">
        <Summary status={status} />
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
          <dt className="text-lw-text-2">Installed</dt>
          <dd data-testid="codeeval-version" className="font-lw-mono text-lw-text">{status.version ?? (status.pinned ? "your own build" : "—")}</dd>
          <dt className="text-lw-text-2">Latest release</dt>
          <dd className="font-lw-mono text-lw-text">
            {status.latest_url ? <a href={status.latest_url} target="_blank" rel="noreferrer" className="text-lw-link underline">{status.latest}</a> : (status.latest ?? "—")}
          </dd>
          <dt className="text-lw-text-2">Updates</dt>
          <dd className="text-lw-text">{modeWords[status.mode]}</dd>
          <dt className="text-lw-text-2">Last check</dt>
          <dd className="text-lw-text">{status.checked_at ? when(status.checked_at) : "not yet"}</dd>
          {status.previous && <>
            <dt className="text-lw-text-2">Previous</dt>
            <dd className="font-lw-mono text-lw-text">{status.previous}{status.held && <span className="ml-2 font-sans text-xs text-lw-faint">{status.held} held back</span>}</dd>
          </>}
        </dl>
        {status.parts.length > 0 && (
          <ul className="flex flex-col gap-0.5 text-xs text-lw-text-2" aria-label="Hook, plugin and skill">
            {status.parts.filter((p) => p.path).map((part) => (
              <li key={part.name}>
                <span className="text-lw-text">{part.name}</span> {partWords[part.state]} · <code className="font-lw-mono">{part.path}</code>
                {part.leads && <> → <code className="font-lw-mono">{part.leads}</code></>}
              </li>
            ))}
          </ul>
        )}
        {status.check_error && <p className="text-xs text-lw-error">The last check failed: {status.check_error}</p>}
        {status.error && <p role="alert" className="text-xs text-lw-error">Installing CodeEval {status.error_version} failed{status.error_at && ` at ${when(status.error_at)}`}: {status.error}</p>}
        {(error || loadError) && <p role="alert" className="text-xs text-lw-error">{error || loadError}</p>}
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" disabled={working} onClick={() => void run("check", () => checkCodeEval(baseUrl))}>
            {busy === "check" ? "Checking…" : "Check now"}
          </Button>
          {status.state === "missing" && (
            <Button size="sm" disabled={working} onClick={() => void run("install", () => installCodeEval(baseUrl))}>
              {status.installing ? "Installing…" : `Install CodeEval${status.latest ? ` ${status.latest}` : ""}`}
            </Button>
          )}
          {status.state === "managed" && (status.available || (status.error && status.error_version)) && (
            <Button size="sm" disabled={working} onClick={() => void run("install", () => installCodeEval(baseUrl))}>
              {status.installing ? "Installing…" : `Update to ${status.latest ?? status.error_version}`}
            </Button>
          )}
          {status.state === "manual" && (
            <Button size="sm" disabled={working} onClick={() => void run("manage", () => manageCodeEval(baseUrl))}>
              {status.installing ? "Installing…" : "Let Legato manage it"}
            </Button>
          )}
          {status.can_rollback && status.previous && (
            <Button variant="outline" size="sm" disabled={working} onClick={() => void run("rollback", () => rollbackCodeEval(baseUrl))}>
              Roll back to {status.previous}
            </Button>
          )}
          {status.state === "pinned" && (
            <Button variant="outline" size="sm" disabled={working} onClick={() => void run("unpin", () => unpinCodeEval(baseUrl))}>
              Unpin
            </Button>
          )}
        </div>
      </div>
    </SettingsCard>
  )
}

// Summary says in one line whose CodeEval this is.
function Summary({ status }: { status: CodeEvalStatus }) {
  switch (status.state) {
    case "manual":
      return (
        <div className="text-sm text-lw-text">
          <p>CodeEval is installed by hand, so Legato leaves it alone:</p>
          <ul className="mt-1 list-disc pl-5 text-xs text-lw-text-2">
            {(status.manual ?? []).map((line) => <li key={line}><code className="font-lw-mono">{line}</code></li>)}
          </ul>
          <p className="mt-1 text-xs text-lw-text-2">Let Legato manage it installs the latest release in its place: links are replaced, and a folder is moved aside beside itself, never deleted.</p>
        </div>
      )
    case "pinned":
      return <p className="text-sm text-lw-text">Pinned to your own build at <code className="font-lw-mono">{status.pinned}</code>. Updates leave it alone until you unpin it.</p>
    case "unsupported":
      return <p className="text-sm text-lw-text">CodeEval publishes no build for {status.platform}. Install it by hand.</p>
    case "missing":
      return <p className="text-sm text-lw-text">CodeEval is not installed on this server.</p>
    default:
      return <p className="text-sm text-lw-text">Kept by Legato.</p>
  }
}
