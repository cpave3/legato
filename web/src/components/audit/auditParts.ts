// What the audit page reads from a row: pure, so the table and its tests
// read it the same way.
import type { AuditFilter, AuditRow } from "../../lib/audit"

// decisionText is who decided, under which approval, how much and why, in
// one line; "—" when the row says none of it.
export function decisionText(row: AuditRow): string {
  return [row.decided_by && `by ${row.decided_by}`, row.approval_id, row.amount, row.detail].filter(Boolean).join(" · ") || "—"
}

// filtered says the operator narrowed the log, so an empty page means
// nothing matched rather than nothing happened.
export function filtered(filter: AuditFilter): boolean {
  return Boolean(filter.credential || filter.event || filter.task)
}

export function clockTime(date: Date): string {
  return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" })
}

export function isToday(date: Date): boolean {
  return date.toDateString() === new Date().toDateString()
}
