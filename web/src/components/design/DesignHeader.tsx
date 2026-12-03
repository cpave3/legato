import { Link } from "react-router-dom"
import { ArrowLeft, PanelRight } from "lucide-react"
import { designActions, type Design, type DesignAction, type DesignView } from "../../lib/design"
import { Button } from "../ui/Button"
import { GoToAgentButton } from "../GoToAgentButton"
import { DesignStatusBadge } from "./DesignStatusBadge"

const ACTION_LABEL: Record<DesignAction, string> = { "reject": "Reject", "request-changes": "Request changes", "approve": "Approve", "reopen": "Reopen" }
const ACTION_VARIANT = { "reject": "destructive", "request-changes": "warning", "approve": "success", "reopen": "primary" } as const
function RevisionPicker({ data, onPick }: { data: DesignView; onPick: (revision: number) => void }) {
  const latest = data.design.latest_revision
  const revisions = [...data.revisions].sort((a, b) => b.revision - a.revision)
  return (
    <label className="flex items-center gap-1">
      <span>Revision</span>
      <select aria-label="Revision" value={data.revision.revision} onChange={event => onPick(Number(event.target.value))} className="rounded border border-lw-line-strong bg-lw-surface px-1 py-0.5 text-xs text-lw-text">
        {revisions.map(item => <option key={item.id} value={item.revision}>{item.revision}{item.revision === latest ? " (latest)" : ""}</option>)}
      </select>
    </label>
  )
}

function DecisionBar({ design, busy, onDecide }: { design: Design; busy: boolean; onDecide: (action: DesignAction) => void }) {
  return <>{designActions(design.status).map(action => (
    <Button key={action} variant={ACTION_VARIANT[action]} size="sm" disabled={busy} onClick={() => onDecide(action)} className="min-h-11 md:min-h-9">{ACTION_LABEL[action]}</Button>
  ))}</>
}

export function DesignHeader({ data, busy, phone, onPick, onDecide, onToggleComments }: {
  data: DesignView
  busy: boolean
  phone: boolean
  onPick: (revision: number) => void
  onDecide: (action: DesignAction) => void
  onToggleComments: () => void
}) {
  const { design } = data
  return (
    <header className="flex flex-wrap items-center justify-between gap-2 border-b border-lw-line px-3 py-2 md:px-5 md:py-3">
      <div className="min-w-0">
        <Link to={`/board?highlight_task=${encodeURIComponent(design.task_id)}`} className="flex items-center gap-1 text-xs text-lw-text-2"><ArrowLeft size={13} /> Task {design.task_id}</Link>
        <h1 className="mt-1 truncate text-lg font-semibold">{design.title || design.name}</h1>
        <div className="flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
          <span className="font-lw-mono">{design.name}</span>
          <DesignStatusBadge status={design.status} />
          <RevisionPicker data={data} onPick={onPick} />
          {data.revision.revision !== design.latest_revision && <span className="text-lw-needs">an earlier revision</span>}
        </div>
        {design.summary && <p className="mt-1 max-w-3xl text-xs text-lw-text-2">{design.summary}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {!phone && <Button variant="outline" size="sm" onClick={onToggleComments} className="min-h-11 lg:hidden" aria-label="Comments"><PanelRight size={15} /> Comments</Button>}
        <GoToAgentButton taskId={design.task_id} />
        <DecisionBar design={design} busy={busy} onDecide={onDecide} />
      </div>
    </header>
  )
}
