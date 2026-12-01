import { useEffect, useId, useRef, useState } from "react"
import { X } from "lucide-react"
import { useAgentChanges } from "../hooks/useAgentChanges"
import { shortCommit, statusMark, type AgentChanges, type ChangedFile, type ChangesFrom, type ChangesList } from "../lib/agentChanges"
import { Button } from "./ui/Button"

interface AgentChangesPanelProps {
  agentId: string
  // The agent's activity: the changes are read again when it stops.
  activity?: string
  onClose: () => void
  // A phone, or a window too narrow for a column beside the chat, gets the
  // panel as a full-screen sheet.
  mobile: boolean
}

function FileRow({ file }: { file: ChangedFile }) {
  return (
    <li className="flex items-baseline gap-2.5 border-b border-[var(--theme-border,#222228)] py-1 font-lw-mono text-xs last:border-b-0">
      <span title={file.status} aria-label={file.status} className="w-3 shrink-0 text-lw-faint">{statusMark[file.status]}</span>
      <span className="min-w-0 flex-1 break-words">{file.old_path ? `${file.old_path} → ${file.path}` : file.path}</span>
      {file.binary
        ? <span className="shrink-0 text-lw-faint">binary</span>
        : <>
            {file.added > 0 && <span className="shrink-0 text-lw-done">+{file.added}</span>}
            {file.removed > 0 && <span className="shrink-0 text-lw-needs">−{file.removed}</span>}
          </>}
    </li>
  )
}

function Files({ title, note, list }: { title: string; note?: string; list: ChangesList }) {
  if (list.files === 0) return null
  return (
    <section aria-label={title}>
      <h3 className="m-0 mb-1 text-xs font-semibold">
        {title} <span className="font-normal text-lw-text-2">{list.files} {list.files === 1 ? "file" : "files"}{note}</span>
      </h3>
      <ul className="m-0 list-none p-0">
        {list.changes.map((file) => <FileRow key={`${file.status}:${file.path}`} file={file} />)}
      </ul>
    </section>
  )
}

function Figure({ value, label, className }: { value: string; label: string; className?: string }) {
  return (
    <div>
      <div className={`font-lw-mono text-xl ${className ?? ""}`}>{value}</div>
      <div className="text-xs text-lw-text-2">{label}</div>
    </div>
  )
}

function comparedWith(changes: AgentChanges): string {
  const range = changes.from === "start"
    ? `From ${shortCommit(changes.base)}, checked out when Legato started the agent`
    : `From ${shortCommit(changes.base)} on ${changes.base_ref} to ${shortCommit(changes.head)}`
  return changes.pull_request ? `${range} · PR #${changes.pull_request.number}` : range
}

function Changes({ changes }: { changes: AgentChanges }) {
  const { totals, committed, uncommitted, commits } = changes
  return (
    <>
      <p className="m-0 text-xs text-lw-text-2">{comparedWith(changes)}</p>
      {totals.files === 0 ? (
        <p className="m-0 text-lw-text-2">No changes.</p>
      ) : (
        <div className="grid grid-cols-3 gap-3 rounded-lg border border-lw-line bg-lw-surface p-3.5">
          <Figure value={String(totals.files)} label={totals.files === 1 ? "file" : "files"} />
          <Figure value={`+${totals.added}`} label="lines added" className="text-lw-done" />
          <Figure value={`−${totals.removed}`} label="lines removed" className="text-lw-needs" />
        </div>
      )}
      {changes.truncated && <p className="m-0 text-xs text-lw-text-2">Too much changed to list it all. The totals count only what is listed.</p>}
      <Files title="Uncommitted" list={uncommitted} />
      <Files title="Committed" note={` in ${commits.length} ${commits.length === 1 ? "commit" : "commits"}`} list={committed} />
      {commits.length > 0 && (
        <details className="text-xs">
          <summary className="min-h-8 cursor-pointer">Commits since</summary>
          <ul className="m-0 list-none p-0">
            {commits.map((commit) => (
              <li key={commit.sha} className="flex gap-2.5 py-1">
                <span className="shrink-0 font-lw-mono text-lw-text-2">{shortCommit(commit.sha)}</span>
                <span className="min-w-0 flex-1 break-words">{commit.subject}</span>
                <time dateTime={commit.time} className="shrink-0 text-lw-text-2">{new Date(commit.time).toLocaleString([], { dateStyle: "short", timeStyle: "short" })}</time>
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  )
}

// AgentChangesPanel is the column beside an agent's chat that shows what its
// work has changed: the files with their lines, what is not committed yet
// apart from what is, and the commits.
export function AgentChangesPanel({ agentId, activity, onClose, mobile }: AgentChangesPanelProps) {
  const [from, setFrom] = useState<ChangesFrom>("base")
  const { changes, loading, error, refresh } = useAgentChanges(agentId, from, activity)
  const container = useRef<HTMLElement>(null)
  const pickerId = useId()

  useEffect(() => {
    if (mobile) container.current?.focus()
  }, [mobile])

  const noStart = changes !== null && !changes.start
  const body = (
    <>
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-[var(--theme-border,#222228)] py-2.5 pl-4 pr-2.5">
        <h2 className="m-0 text-[13px] font-semibold">Changes</h2>
        <div className="flex items-center gap-1.5">
          <Button type="button" variant="ghost" size="sm" onClick={refresh} disabled={loading}>{loading ? "Reading…" : "Refresh"}</Button>
          <button type="button" onClick={onClose} aria-label="Close changes" className="flex size-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">
            <X size={16} />
          </button>
        </div>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4">
        <div className="flex flex-col gap-1.5">
          <label htmlFor={pickerId} className="text-xs text-lw-text-2">Compared with</label>
          <select id={pickerId} value={from} onChange={(event) => setFrom(event.target.value as ChangesFrom)}
            className="h-9 rounded-md border border-lw-line-strong bg-lw-surface px-2.5 text-[13px] text-lw-text">
            <option value="base">Where the branch left its base</option>
            <option value="start" disabled={noStart}>The commit the agent started on{noStart ? " (not recorded)" : ""}</option>
          </select>
        </div>
        {error && <p role="alert" className="m-0 text-lw-error">Could not read the changes: {error}</p>}
        {!changes && loading && <p className="m-0 text-lw-text-2">Reading…</p>}
        {changes?.unavailable && <p className="m-0 leading-relaxed text-lw-text-2">{changes.unavailable.message}</p>}
        {changes && !changes.unavailable && <Changes changes={changes} />}
      </div>
    </>
  )

  if (mobile) {
    return (
      <section
        ref={container}
        role="dialog"
        aria-label="Changes"
        tabIndex={-1}
        onKeyDown={(event) => { if (event.key === "Escape") onClose() }}
        className="fixed inset-0 z-50 flex flex-col bg-lw-ground font-lw text-[13px] text-lw-text outline-none"
        style={{ maxWidth: "none", maxHeight: "none", paddingTop: "env(safe-area-inset-top)", paddingBottom: "env(safe-area-inset-bottom)" }}
      >
        {body}
      </section>
    )
  }
  return (
    <aside ref={container} aria-label="Changes" className="flex w-[26rem] shrink-0 flex-col border-l border-[var(--theme-border,#222228)] bg-[var(--theme-surface,#141417)] font-lw text-[13px] text-lw-text">
      {body}
    </aside>
  )
}
