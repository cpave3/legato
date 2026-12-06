import { useMemo } from "react"
import { ScrollText } from "lucide-react"
import { Link } from "react-router-dom"
import { Button } from "../ui/Button"
import { EmptyState } from "../ui/EmptyState"
import { LoadingState } from "../ui/LoadingState"
import { agentKindLabel } from "../../lib/agentKind"
import { eventTone, foldAuditRows, type AuditRow, type FoldedAuditRow } from "../../lib/audit"
import { clockTime, decisionText, isToday } from "./auditParts"

const COLUMNS = ["When", "Agent", "Credential", "Event", "Operation", "Resource", "Decision"]

// AuditLog is the log's rows, a burst of the same use folded into one:
// loading until the first page is read (unless it failed), or the empty
// state, which offers to clear the filters that emptied it.
export function AuditLog({ rows, error, onClearFilters }: { rows: AuditRow[] | null; error: string; onClearFilters?: () => void }) {
  const folded = useMemo(() => foldAuditRows(rows ?? []), [rows])
  if (rows === null) return !error && <LoadingState label="Loading the audit log…" />
  if (folded.length === 0) {
    return <EmptyState icon={ScrollText} title={onClearFilters ? "Nothing recorded for these filters" : "Nothing recorded yet"}
      action={onClearFilters && <Button variant="outline" size="sm" onClick={onClearFilters}>Clear filters</Button>} />
  }
  return (
    <table aria-label="Audit log" className="w-full border-separate border-spacing-0 text-sm">
      <thead className="hidden md:table-header-group">
        <tr className="text-left text-xs text-lw-text-2">
          {COLUMNS.map((h) => <th key={h} className="border-b border-lw-line px-2 py-2 font-medium">{h}</th>)}
        </tr>
      </thead>
      <tbody>
        {folded.map((row) => <AuditTableRow key={row.first.seq} row={row} />)}
      </tbody>
    </table>
  )
}

// On a phone each row is a card.
function AuditTableRow({ row: { first, last, count } }: { row: FoldedAuditRow }) {
  return (
    <tr className="mb-2 grid grid-cols-2 gap-x-3 gap-y-1 rounded-lg border border-lw-line p-3 md:mb-0 md:table-row md:rounded-none md:border-0 md:p-0">
      <Cell className="text-lw-text-2"><When first={first} last={last} /></Cell>
      <Cell><Agent row={first} /></Cell>
      <Cell className="font-lw-mono text-body-dense">{first.credential ?? "—"}</Cell>
      <Cell>
        <span className={`rounded px-1.5 py-0.5 text-xs font-medium ${eventTone[first.event] ?? "bg-lw-line text-lw-text-2"}`}>{first.event}</span>
        {count > 1 && <span className="ml-1.5 text-xs text-lw-text-2">×{count}</span>}
      </Cell>
      <Cell className="font-lw-mono text-body-dense">{first.operation ?? "—"}</Cell>
      <Cell className="col-span-2 break-all font-lw-mono text-body-dense text-lw-text-2">{first.resource ?? "—"}</Cell>
      <Cell className="col-span-2 text-xs text-lw-text-2">{decisionText(first)}</Cell>
    </tr>
  )
}

function Agent({ row }: { row: AuditRow }) {
  return <>
    {row.task_id ? (
      <Link to={`/agents?task=${encodeURIComponent(row.task_id)}`} className="font-lw-mono text-body-dense text-lw-link hover:underline">{row.task_id}</Link>
    ) : <span className="text-lw-faint">—</span>}
    {row.task_title && <span className="block truncate text-xs text-lw-text-2">{row.task_title}</span>}
    {row.agent_kind && <span className="block text-xs text-lw-text-2">{agentKindLabel(row.agent_kind)}</span>}
  </>
}

function Cell({ children, className = "" }: { children: React.ReactNode; className?: string }) {
  return <td className={`min-w-0 align-top md:border-b md:border-lw-line md:px-2 md:py-2 ${className}`}>{children}</td>
}

// When a row happened: the time, the date when it is not today, and for a
// folded run the span from its oldest to its newest use.
function When({ first, last }: { first: AuditRow; last: AuditRow }) {
  const newest = new Date(first.at)
  const oldest = new Date(last.at)
  const single = first === last
  return (
    <span title={single ? newest.toLocaleString() : `${oldest.toLocaleString()} to ${newest.toLocaleString()}`} className="tabular-nums text-body-dense">
      {!isToday(newest) && <span className="block text-xs">{newest.toLocaleDateString()}</span>}
      {single ? clockTime(newest) : `${clockTime(oldest)}–${clockTime(newest)}`}
    </span>
  )
}
