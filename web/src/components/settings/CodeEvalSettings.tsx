import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Gauge } from "lucide-react"
import { SettingsCard } from "./SettingsUI"
import { Button } from "../ui/Button"
import {
  checkCodeEval, getCodeEval, installCodeEval, manageCodeEval, rollbackCodeEval, unpinCodeEval, type CodeEvalPart, type CodeEvalStatus,
} from "../../lib/codeeval"
import { couldNot } from "../../lib/couldNot"
import { queryKeys } from "../../lib/query"

// How often the status is read again, and more often while installing.
const refreshEvery = 30_000
const refreshInstalling = 2_000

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

type Run = (what: string, failed: string, action: () => Promise<CodeEvalStatus>) => Promise<void>

// useCodeEval reads CodeEval's status, again every 30 s (2 s while it
// installs) and whenever the server says it changed (update_changed,
// settings_changed), and runs an action, whose answer is the status.
function useCodeEval(baseUrl: string) {
  const queryClient = useQueryClient()
  const key = queryKeys.codeeval(baseUrl)
  const query = useQuery({
    queryKey: key,
    queryFn: () => getCodeEval(baseUrl),
    refetchInterval: (q) => (q.state.data?.installing ? refreshInstalling : refreshEvery),
  })
  const [busy, setBusy] = useState("")
  const [error, setError] = useState("")

  const run: Run = async (what, failed, action) => {
    setBusy(what)
    setError("")
    try {
      const next = await action()
      // A read already under way would put back the status from before.
      await queryClient.cancelQueries({ queryKey: key })
      queryClient.setQueryData(key, next)
    } catch (reason) {
      setError(couldNot(failed, reason))
      void queryClient.invalidateQueries({ queryKey: key })
    } finally {
      setBusy("")
    }
  }
  const loadError = query.error ? couldNot("read CodeEval's state", query.error) : ""
  return { status: query.data ?? null, busy, error: error || loadError, loadError, run }
}

// CodeEvalSettings is CodeEval as this server keeps it: the version in use,
// the latest release, the last check and error, and what can be done. How
// it takes new releases is the codeeval.updates row beside it.
export function CodeEvalSettings({ baseUrl }: { baseUrl: string }) {
  const { status, busy, error, loadError, run } = useCodeEval(baseUrl)
  if (!status) {
    if (!loadError) return null
    return (
      <SettingsCard id="codeeval" icon={Gauge} title="CodeEval">
        <p role="alert" className="text-sm text-lw-error">{loadError}</p>
      </SettingsCard>
    )
  }
  return (
    <SettingsCard id="codeeval" icon={Gauge} title="CodeEval"
      description={<>CodeEval's releases from GitHub, with its managed hook, plugin and skill, kept in <code className="font-lw-mono text-lw-text">{status.root}</code>. An update switches all of them together; agents already running keep the version they started with.</>}>
      <div className="flex flex-col gap-3">
        <Summary status={status} />
        <Facts status={status} />
        <Parts parts={status.parts} />
        <Problems status={status} error={error} />
        <Actions status={status} busy={busy} baseUrl={baseUrl} run={run} />
      </div>
    </SettingsCard>
  )
}

// Facts are the versions, the update setting and the last check.
function Facts({ status }: { status: CodeEvalStatus }) {
  const installed = status.version ?? (status.pinned ? "your own build" : "—")
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      <dt className="text-lw-text-2">Installed</dt>
      <dd data-testid="codeeval-version" className="font-lw-mono text-lw-text">{installed}</dd>
      <dt className="text-lw-text-2">Latest release</dt>
      <dd className="font-lw-mono text-lw-text"><Latest status={status} /></dd>
      <dt className="text-lw-text-2">Updates</dt>
      <dd className="text-lw-text">{modeWords[status.mode]}</dd>
      <dt className="text-lw-text-2">Last check</dt>
      <dd className="text-lw-text">{when(status.checked_at) || "not yet"}</dd>
      {status.previous && <>
        <dt className="text-lw-text-2">Previous</dt>
        <dd className="font-lw-mono text-lw-text">{status.previous}{status.held && <span className="ml-2 font-lw text-xs text-lw-faint">{status.held} held back</span>}</dd>
      </>}
    </dl>
  )
}

function Latest({ status }: { status: CodeEvalStatus }) {
  if (!status.latest_url) return <>{status.latest ?? "—"}</>
  return <a href={status.latest_url} target="_blank" rel="noreferrer" className="text-lw-link underline">{status.latest}</a>
}

// Parts are the hook, plugin and skill links.
function Parts({ parts }: { parts: CodeEvalPart[] }) {
  const listed = parts.filter((p) => p.path)
  if (listed.length === 0) return null
  return (
    <ul className="flex flex-col gap-0.5 text-xs text-lw-text-2" aria-label="Hook, plugin and skill">
      {listed.map((part) => (
        <li key={part.name}>
          <span className="text-lw-text">{part.name}</span> {partWords[part.state]} · <code className="font-lw-mono">{part.path}</code>
          {part.leads && <> → <code className="font-lw-mono">{part.leads}</code></>}
        </li>
      ))}
    </ul>
  )
}

// Problems are the last check's and the last install's errors, and an
// action's.
function Problems({ status, error }: { status: CodeEvalStatus; error: string }) {
  const failedAt = status.error_at ? ` at ${when(status.error_at)}` : ""
  return <>
    {status.check_error && <p role="alert" className="text-xs text-lw-error">The last check failed: {status.check_error}</p>}
    {status.error && <p role="alert" className="text-xs text-lw-error">Installing CodeEval{status.error_version ? ` ${status.error_version}` : ""} failed{failedAt}: {status.error}</p>}
    {error && <p role="alert" className="text-xs text-lw-error">{error}</p>}
  </>
}

// installLabel is the install button's words for a state, "" for none.
function installLabel(status: CodeEvalStatus): string {
  if (status.installing) return "Installing…"
  switch (status.state) {
    case "missing":
      return status.latest ? `Install CodeEval ${status.latest}` : "Install CodeEval"
    case "manual":
      return "Let Legato manage it"
    case "managed":
      return status.available || status.error_version ? `Update to ${status.available ? status.latest : status.error_version}` : ""
  }
  return ""
}

// installAction is what the install button does: manage a hand install,
// try again the version that failed when no newer one is out, else install
// the latest.
function installAction(status: CodeEvalStatus, baseUrl: string): () => Promise<CodeEvalStatus> {
  if (status.state === "manual") return () => manageCodeEval(baseUrl)
  if (!status.available && status.error_version) return () => installCodeEval(baseUrl, status.error_version)
  return () => installCodeEval(baseUrl)
}

function Actions({ status, busy, baseUrl, run }: { status: CodeEvalStatus; busy: string; baseUrl: string; run: Run }) {
  const working = busy !== "" || status.installing
  const install = installLabel(status)
  return (
    <div className="flex flex-wrap gap-2">
      <Button variant="outline" size="sm" disabled={working} onClick={() => void run("check", "check for a CodeEval release", () => checkCodeEval(baseUrl))}>
        {busy === "check" ? "Checking…" : "Check now"}
      </Button>
      {install && <Button size="sm" disabled={working} onClick={() => void run("install", "install CodeEval", installAction(status, baseUrl))}>{install}</Button>}
      {status.can_rollback && status.previous && (
        <Button variant="outline" size="sm" disabled={working} onClick={() => void run("rollback", "roll CodeEval back", () => rollbackCodeEval(baseUrl))}>
          Roll back to {status.previous}
        </Button>
      )}
      {status.state === "pinned" && (
        <Button variant="outline" size="sm" disabled={working} onClick={() => void run("unpin", "unpin CodeEval", () => unpinCodeEval(baseUrl))}>Unpin</Button>
      )}
    </div>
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
