import { useQuery } from "@tanstack/react-query"
import { X } from "lucide-react"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { LoadingState } from "../ui/LoadingState"
import { useServer } from "../../hooks/useServer"
import { queryKeys } from "../../lib/query"
import { fetchSession, type SessionDetail } from "../../lib/sessionHistory"
import { SessionActions } from "./SessionActions"
import { SessionFacts, SessionMessages, SessionRuns } from "./SessionDetailParts"

// SessionDetailPanel is one session in full, with what can be done with it.
export function SessionDetailPanel({ id, onClose }: { id: number; onClose: () => void }) {
  const { baseUrl } = useServer()
  const detail = useQuery({ queryKey: queryKeys.session(baseUrl, id), queryFn: () => fetchSession(baseUrl, id) })

  // On a phone the panel comes first, above the list it was picked from.
  return <aside aria-label="Session" className="order-first flex min-w-0 flex-col gap-3 rounded-xl border border-lw-line bg-lw-surface p-4 md:order-none md:sticky md:top-4 md:self-start">
    <div className="flex items-start gap-2">
      <h2 className="m-0 min-w-0 flex-1 break-words text-base font-semibold">{detail.data ? (detail.data.task_title || detail.data.task_id) : "Session"}</h2>
      <Button variant="ghost" size="icon-sm" aria-label="Close session" onClick={onClose}><X size={16} /></Button>
    </div>
    {detail.isPending && <LoadingState label="Loading…" size="inline" />}
    {detail.isError && <InlineNotice variant="error">{detail.error.message}</InlineNotice>}
    {detail.data && <SessionBody entry={detail.data} onClose={onClose} />}
  </aside>
}

function SessionBody({ entry, onClose }: { entry: SessionDetail; onClose: () => void }) {
  return <>
    <SessionFacts entry={entry} />
    <SessionMessages entry={entry} />
    <SessionRuns runs={entry.runs} />
    {entry.away_history_url && <a href={entry.away_history_url} target="_blank" rel="noreferrer" className="text-xs text-lw-link hover:underline">Open its history on the worker</a>}
    {entry.reason && <p className="m-0 text-xs text-lw-text-2">{entry.restorable ? entry.reason : `Cannot restore: ${entry.reason}`}</p>}
    <SessionActions entry={entry} onClose={onClose} />
  </>
}
