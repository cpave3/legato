import { Link } from "react-router-dom"
import { ArrowLeft, PanelRight } from "lucide-react"
import { designActions, type Design, type DesignAction, type DesignView } from "../../lib/design"
import { missionPath } from "../../lib/mission"
import { Button } from "../ui/Button"
import { GoToAgentButton } from "../GoToAgentButton"
import { DesignStatusBadge } from "./DesignStatusBadge"

const ACTION_LABEL: Record<DesignAction, string> = { "reject": "Reject", "request-changes": "Request changes", "approve": "Approve", "reopen": "Reopen" }
// The verdict bar (DESIGN.md § Components): Reject, Request changes, Approve.
const ACTION_VARIANT = { "reject": "danger-outline", "request-changes": "outline", "approve": "primary", "reopen": "primary" } as const
function RevisionPicker({ data, onPick }: { data: DesignView; onPick: (revision: number) => void }) {
  const latest = data.design.latest_revision
  const revisions = [...data.revisions].sort((a, b) => b.revision - a.revision)
  return (
    <label className="flex items-center gap-1">
      <span>Revision</span>
      <select aria-label="Revision" value={data.revision.revision} onChange={event => onPick(Number(event.target.value))} className="h-7 rounded-md border border-lw-line-strong bg-lw-ground px-1 text-xs text-lw-text">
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
    <header className="flex shrink-0 flex-wrap items-start justify-between gap-x-4 gap-y-3 border-b border-lw-line bg-lw-ground px-4 py-3 sm:px-6 sm:py-4">
      <div className="min-w-0">
        <Link to="/designs" className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-link hover:underline"><ArrowLeft size={14} aria-hidden="true" />Designs</Link>
        <h1 className="m-0 mt-1 break-words text-xl font-semibold leading-7">{design.title || design.name}</h1>
        <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
          <Link to={missionPath(design.task_id)} className="font-lw-mono hover:text-lw-link">{design.task_id}</Link>
          <span className="font-lw-mono">{design.name}</span>
          <DesignStatusBadge status={design.status} />
          <RevisionPicker data={data} onPick={onPick} />
          {data.revision.revision !== design.latest_revision && <span className="text-lw-needs">An earlier revision</span>}
        </div>
        {design.summary && <p className="m-0 mt-2 max-w-[65ch] text-sm text-lw-text-2">{design.summary}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {!phone && <Button variant="outline" size="sm" onClick={onToggleComments} className="min-h-11 lg:hidden"><PanelRight size={14} aria-hidden="true" />Comments</Button>}
        <GoToAgentButton taskId={design.task_id} />
        <DecisionBar design={design} busy={busy} onDecide={onDecide} />
      </div>
    </header>
  )
}
