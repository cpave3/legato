import { Link } from "react-router-dom"
import { ArrowLeft, PanelRight } from "lucide-react"
import { designActions, type Design, type DesignAction, type DesignView } from "../../lib/design"
import { missionPath } from "../../lib/mission"
import { PageHeader } from "../shell/PageHeader"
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

// DesignHeader is the page's band (DESIGN.md § Layout, an item's page): the
// h1 is the rail word, Designs; under it a link back to the list, the
// design's title as an h2, its task, name, status and revision. The verdicts
// are the band's actions.
export function DesignHeader({ data, busy, phone, onPick, onDecide, onToggleComments }: {
  data: DesignView
  busy: boolean
  phone: boolean
  onPick: (revision: number) => void
  onDecide: (action: DesignAction) => void
  onToggleComments: () => void
}) {
  const { design } = data
  const actions = <div className="flex flex-wrap items-center gap-2">
    <GoToAgentButton taskId={design.task_id} />
    {!phone && <Button variant="outline" size="sm" onClick={onToggleComments} className="min-h-11 lg:hidden"><PanelRight size={14} aria-hidden="true" />Comments</Button>}
    <DecisionBar design={design} busy={busy} onDecide={onDecide} />
  </div>
  return <PageHeader title="Designs" actions={actions} tabs={<div className="min-w-0 pb-3">
    <Link to="/designs" className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-text-2 hover:text-lw-text"><ArrowLeft size={14} aria-hidden="true" />All designs</Link>
    <h2 className="m-0 mt-1 break-words text-base font-semibold text-lw-text">{design.title || design.name}</h2>
    <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
      <Link to={missionPath(design.task_id)} className="font-lw-mono hover:text-lw-link">{design.task_id}</Link>
      <span className="font-lw-mono">{design.name}</span>
      <DesignStatusBadge status={design.status} />
      <RevisionPicker data={data} onPick={onPick} />
      {data.revision.revision !== design.latest_revision && <span className="text-lw-needs">An earlier revision</span>}
    </div>
    {design.summary && <p className="m-0 mt-2 max-w-[65ch] text-sm text-lw-text-2">{design.summary}</p>}
  </div>} />
}
