import { useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Library } from "lucide-react"
import { confirmDesktopApp, fetchKnowledgeHealth, installOb, retryKnowledgeSync, type KnowledgeHealth as Health, type KnowledgeOb, type KnowledgeSyncKnown, type ObInstallFailure } from "../../lib/knowledge"
import { queryKeys } from "../../lib/query"
import { couldNot } from "../../lib/couldNot"
import { agoText } from "../../lib/usage"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { SettingsCard } from "./SettingsUI"

// How often the card reads the health again while it is shown. React
// Query does not poll while the page is hidden.
const pollMs = 30_000

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

// A recent moment as "3m ago", with the absolute time on hover.
function Ago({ at }: { at: string }) {
  return <time dateTime={at} title={new Date(at).toLocaleString()}>{agoText(at, new Date())}</time>
}

// stateLine is what the state means for the operator, and the next step.
function stateLine(h: Health): ReactNode {
  switch (h.state) {
    case "off": return "No knowledge base. Choose a driver to give agents one."
    case "vault_not_set": return "Set the vault's folder."
    case "vault_missing": return <>The vault folder <code>{h.vault}</code> is missing. Is its disk mounted?</>
    case "root_missing": return <>The folder <code>{h.folder}</code> is not in the vault. Check its name, or wait for Obsidian Sync to bring it.</>
    case "not_writable": return <>Legato cannot write to <code>{h.root}</code>.</>
    case "ok": return h.page_count === null || !h.last_scan_at
      ? "Not scanned yet"
      : <>{plural(h.page_count, "page", "pages")} · scanned <Ago at={h.last_scan_at} /></>
    default: return "Legato cannot use the knowledge base."
  }
}

const variantOf = (state: string) => state === "ok" ? "success" : state === "off" ? "info" : "warning"

const thenTryAgain = ", then Try again."

// syncLine is what Obsidian Sync's state means, naming the command to run on
// the host where there is one.
function syncLine(h: Health): ReactNode {
  const sync = h.sync
  switch (sync.state) {
    case "running": return "Obsidian Sync is running."
    case "synced": return sync.last_synced_at ? <>Obsidian Sync: synced <Ago at={sync.last_synced_at} /></> : "Obsidian Sync: synced"
    case "restarting": return "ob stopped; Legato starts it again shortly."
    case "not_logged_in": return <>Not logged in to Obsidian. Run <code>ob login</code> on this host{thenTryAgain}</>
    case "not_set_up": return <>Obsidian Sync is not set up for this vault. Run <code>ob sync-setup --path {h.vault || "<vault>"}</code> on this host{thenTryAgain}</>
    case "another_sync": return anotherSyncLine(h)
    case "needs_confirmation": return "Obsidian Sync waits for you to confirm the Obsidian app on this machine."
    case "auth_failing": return sync.retry_offered
      ? <>Legato stopped ob after 5 minutes of failed sign-in. Run <code>ob login</code> on this host{thenTryAgain}</>
      : "ob cannot sign in to Obsidian. Legato stops it after 5 minutes of this."
    case "not_installed": return <>ob is not installed. Install it with <code>npm install -g obsidian-headless@0.0.14</code>{thenTryAgain}</>
    case "stopped": return sync.detail ? `Obsidian Sync is stopped: ${sync.detail}` : "Obsidian Sync is stopped."
    default: return `Obsidian Sync: ${sync.state}`
  }
}

// anotherSyncLine names the other sync Legato found, or says it has gone:
// Legato never starts ob again by itself.
function anotherSyncLine(h: Health): ReactNode {
  const dup = h.sync.duplicate
  if (!dup) return "The other sync is gone. Press Try again to start."
  if (!dup.path) return `Another sync of this vault was found: ${h.sync.detail}.`
  return <>Another sync of this vault was found: <code>{dup.kind}</code> at <code>{dup.path}</code>. Stop it{thenTryAgain}</>
}

// knownLine names one install of the Obsidian app that knows the vault.
function knownLine(k: KnowledgeSyncKnown): ReactNode {
  if (k.error) return <>Obsidian ({k.kind}): {k.error}</>
  return <>Obsidian ({k.kind}) on this machine knows <code>{k.path}</code>{k.unresolvable ? " (a sandboxed path Legato cannot check)" : ""}</>
}

// ConfirmDesktop asks the operator to confirm that the Obsidian app, which
// knows the vault, will not sync it too; Confirm saves the vault as typed.
function ConfirmDesktop({ baseUrl, h, onConfirmed }: { baseUrl: string; h: Health; onConfirmed: () => Promise<unknown> }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const [pinned, setPinned] = useState(false)
  const confirm = async () => {
    setBusy(true)
    setError("")
    try {
      if (await confirmDesktopApp(baseUrl, h.sync.vault) === "pinned") setPinned(true)
      else await onConfirmed()
    } catch (reason) {
      setError(couldNot("confirm the Obsidian app", reason))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div data-testid="knowledge-sync-confirm" className="flex flex-col items-start gap-2">
      <ul className="flex flex-col gap-1 text-lw-text">
        {h.sync.known.map((k, i) => <li key={i}>{knownLine(k)}</li>)}
      </ul>
      <p className="text-lw-text">Legato will sync <code>{h.sync.vault}</code>; the app must not sync it too. Confirm?</p>
      <Button variant="outline" size="sm" disabled={busy} onClick={() => void confirm()}>Confirm</Button>
      {pinned && <InlineNotice variant="info">Set in config.yaml: change it there</InlineNotice>}
      {error && <InlineNotice variant="error">{error}</InlineNotice>}
    </div>
  )
}

const syncVariantOf = (state: string) =>
  state === "running" || state === "synced" ? "success" : state === "restarting" || state === "stopped" ? "info" : "warning"

// SyncStatus says how Obsidian Sync, run by Legato, stands, with Try again
// for the states that wait for it. Its switch is drawn by the registry.
function SyncStatus({ baseUrl, h, onRetried }: { baseUrl: string; h: Health; onRetried: () => Promise<unknown> }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const retry = async () => {
    setBusy(true)
    setError("")
    try {
      await retryKnowledgeSync(baseUrl)
      await onRetried()
    } catch (reason) {
      setError(couldNot("ask Obsidian Sync to try again", reason))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="flex flex-col items-start gap-2">
      <InlineNotice variant={syncVariantOf(h.sync.state)}>
        <span data-testid="knowledge-sync-state">{syncLine(h)}</span>
        {h.sync.state === "restarting" && h.sync.detail && <span className="block text-lw-text-2">{h.sync.detail}</span>}
      </InlineNotice>
      {h.sync.retry_offered && <Button variant="outline" size="sm" disabled={busy} onClick={() => void retry()}>Try again</Button>}
      {error && <InlineNotice variant="error">{error}</InlineNotice>}
      {h.sync.needs_confirmation && <ConfirmDesktop baseUrl={baseUrl} h={h} onConfirmed={onRetried} />}
    </div>
  )
}

// InstallOb offers to install ob while Legato runs Obsidian Sync without it:
// a button where npm and Node 22 or newer are there, and the command either
// way, to run by hand.
function InstallOb({ baseUrl, ob, onInstalled }: { baseUrl: string; ob: KnowledgeOb; onInstalled: () => Promise<unknown> }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ObInstallFailure | null>(null)
  const [notOnPath, setNotOnPath] = useState("")
  const command = `npm install -g obsidian-headless@${ob.tested}`
  const canInstall = ob.npm_found && ob.node_ok
  const install = async () => {
    setBusy(true)
    setError(null)
    setNotOnPath("")
    try {
      const done = await installOb(baseUrl)
      if (!done.on_path) setNotOnPath(done.message ?? "")
      await onInstalled()
    } catch (reason) {
      setError(reason instanceof Error ? reason : new Error(String(reason)))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div data-testid="knowledge-ob-install" className="flex flex-col items-start gap-2">
      <p className="text-lw-text">
        {canInstall ? "Install ob, Obsidian's headless Sync client: " : "Install ob with "}
        <code>{command}</code>
        {canInstall ? "" : " on this host. It needs Node 22 or newer."}
      </p>
      {canInstall && <Button variant="outline" size="sm" disabled={busy} onClick={() => void install()}>
        {busy ? "Installing ob" : "Install ob"}
      </Button>}
      {notOnPath && <InlineNotice variant="warning">{notOnPath}</InlineNotice>}
      {error && <InlineNotice variant="error">
        {couldNot("install ob", error)}
        {error.command && <span className="block">Run it by hand: <code>{error.command}</code></span>}
      </InlineNotice>}
    </div>
  )
}

// KnowledgeHealth says whether the knowledge base works: the state probed
// now, the last scan's pages and conflicted copies, and since when its
// folder has been unavailable, and how Obsidian Sync stands when Legato
// runs it. It sits beside the driver switch.
export function KnowledgeHealth({ baseUrl }: { baseUrl: string }) {
  const queryClient = useQueryClient()
  const health = useQuery({
    queryKey: queryKeys.knowledgeHealth(baseUrl),
    queryFn: () => fetchKnowledgeHealth(baseUrl),
    refetchInterval: pollMs,
  })
  const h = health.data
  return (
    <SettingsCard id="knowledge-health" icon={Library} title="Knowledge base health">
      <div className="flex flex-col gap-2 text-sm">
        {health.isError && <InlineNotice variant="error">{couldNot("read the knowledge base's health", health.error)}</InlineNotice>}
        {h && <InlineNotice variant={variantOf(h.state)}>
          <span data-testid="knowledge-health-state">{stateLine(h)}</span>
          {h.detail && <span className="block text-lw-text-2">{h.detail}</span>}
        </InlineNotice>}
        {h?.unavailable_since && <p data-testid="knowledge-health-unavailable" className="text-lw-text-2">
          Unavailable since <Ago at={h.unavailable_since} />{h.error ? `: ${h.error}` : ""}
        </p>}
        {h && (h.conflicted ?? 0) > 0 && <p className="text-lw-text">
          {h.conflicted === 1 ? "1 conflicted copy: resolve it in Obsidian" : `${h.conflicted} conflicted copies: resolve them in Obsidian`}
        </p>}
        {h && (h.sync.enabled || h.sync.state !== "stopped") && <SyncStatus baseUrl={baseUrl} h={h}
          onRetried={() => queryClient.invalidateQueries({ queryKey: queryKeys.knowledgeHealth(baseUrl) })} />}
        {h?.sync.enabled && h.ob && !h.ob.found && <InstallOb baseUrl={baseUrl} ob={h.ob}
          onInstalled={() => queryClient.invalidateQueries({ queryKey: queryKeys.knowledgeHealth(baseUrl) })} />}
      </div>
    </SettingsCard>
  )
}
