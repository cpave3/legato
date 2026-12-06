// What the Reports page reads from a report: pure, so the cards, the bars and
// the breakdown tables read it the same way.
import { formatDuration } from "../../lib/boardCard"
import type { Report, ReportPeriodKind, ReportSummary, ReportTask, ReportTreeTime } from "../../lib/report"

export type Breakdown = "tasks" | "workspaces" | "projects" | "swarms" | "executions"
export type SortDirection = "asc" | "desc"
export interface Sort { field: string; direction: SortDirection }
/** A sortable column: the row field it sorts on, and its heading. */
export type Column = [field: string, label: string]

/** A report shows no time as a dash. */
export function duration(seconds: number): string {
  return formatDuration(seconds) || "—"
}

/** Marks an aggregate whose sub-agent time is not all recorded. */
export const incompleteMark = "†"

export function incomplete(tree: ReportTreeTime): boolean {
  return tree.subagent_coverage === "partial" || tree.subagent_coverage === "none"
}

export function formatAggregate(tree: ReportTreeTime): string {
  const value = duration(tree.aggregate_working_seconds ?? 0)
  return incomplete(tree) ? `${value} ${incompleteMark}` : value
}

export function formatDate(date: string): string {
  return new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", timeZone: "UTC" }).format(new Date(`${date}T00:00:00Z`))
}

/** The day activity recording began, said where it stops a comparison. */
export function formatEpoch(epoch: string): string {
  return new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" }).format(new Date(epoch))
}

export function formatRange(start: string, end: string): string {
  const options: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", year: "numeric", hour: "numeric", minute: "2-digit", timeZoneName: "short" }
  const formatter = new Intl.DateTimeFormat(undefined, options)
  return `${formatter.format(new Date(start))} – ${formatter.format(new Date(end))}`
}

export const periodLabels: Record<ReportPeriodKind, string> = { day: "Day", week: "Week", month: "Month" }

interface Times { working_seconds: number; waiting_seconds: number; error_seconds: number }

export function totalSeconds(times: Times): number {
  return times.working_seconds + times.waiting_seconds + times.error_seconds
}

function ratio(summary: ReportSummary): number {
  const total = totalSeconds(summary)
  return total === 0 ? 0 : summary.working_seconds / total
}

export function hasActivity(summary: ReportSummary): boolean {
  return summary.working_seconds > 0 || (summary.aggregate_working_seconds ?? 0) > 0 || summary.waiting_seconds > 0 || summary.error_seconds > 0 || summary.tasks_created > 0 || summary.tasks_completed > 0 || summary.agent_sessions > 0 || summary.prs_merged > 0
}

/** A change on the previous period, in percent or (for a ratio) in points. */
export interface Change { value: number; unit: string }

/** The change, or null when there is none to show. */
export function change(current: number, previous: number, ratioPoints: boolean): Change | null {
  if (ratioPoints) {
    const points = (current - previous) * 100
    return points === 0 ? null : { value: points, unit: " pts" }
  }
  if (previous === 0) return null
  const percent = ((current - previous) / previous) * 100
  return percent === 0 ? null : { value: percent, unit: "%" }
}

export interface Metric {
  label: string
  value: string
  secondary?: string
  current: number
  previous: number
  /** False hides a change whose previous period predates the activity epoch. */
  available: boolean
  ratioPoints?: boolean
}

/** The summary cards, in order. The sub-agent cards come only from a server that sends sub-agent time. */
export function summaryMetrics(current: ReportSummary, previous: ReportSummary, comparisonAvailable: boolean): Metric[] {
  const activity = (label: string, field: "working_seconds" | "waiting_seconds" | "error_seconds"): Metric =>
    ({ label, value: duration(current[field]), current: current[field], previous: previous[field], available: comparisonAvailable })
  const metrics: Metric[] = [
    { ...activity("Agent active time", "working_seconds"), secondary: "Added across parallel agents" },
    activity("Waiting time", "waiting_seconds"),
    activity("Error time", "error_seconds"),
    { label: "Active ratio", value: `${(ratio(current) * 100).toFixed(0)}%`, current: ratio(current), previous: ratio(previous), available: comparisonAvailable, ratioPoints: true },
  ]
  if (current.aggregate_working_seconds !== undefined) metrics.push(...treeMetrics(current, previous, comparisonAvailable))
  metrics.push(
    { label: "Tasks completed", value: String(current.tasks_completed), secondary: `${current.tasks_created} created`, current: current.tasks_completed, previous: previous.tasks_completed, available: true },
    { label: "Agent sessions", value: String(current.agent_sessions), current: current.agent_sessions, previous: previous.agent_sessions, available: true },
    { label: "PRs merged", value: String(current.prs_merged), current: current.prs_merged, previous: previous.prs_merged, available: true },
  )
  return metrics
}

function treeMetrics(current: ReportSummary, previous: ReportSummary, comparisonAvailable: boolean): Metric[] {
  // An older server's previous period has no sub-agent time to compare with.
  const compared = (field: keyof ReportTreeTime) => comparisonAvailable && previous[field] !== undefined
  return [
    { label: "Sub-agent working", value: duration(current.subagent_working_seconds ?? 0), secondary: `${current.subagent_count ?? 0} sub-agents`, current: current.subagent_working_seconds ?? 0, previous: previous.subagent_working_seconds ?? 0, available: compared("subagent_working_seconds") },
    { label: "Aggregate agent working", value: formatAggregate(current), secondary: "Every agent's working time, added", current: current.aggregate_working_seconds ?? 0, previous: previous.aggregate_working_seconds ?? 0, available: compared("aggregate_working_seconds") },
    { label: "Elapsed (wall clock)", value: duration(current.elapsed_seconds ?? 0), secondary: "Time any agent was active, counted once", current: current.elapsed_seconds ?? 0, previous: previous.elapsed_seconds ?? 0, available: compared("elapsed_seconds") },
  ]
}

/** The parts of a day's bar, in the order they are drawn and read out. */
export const activitySegments = [
  { field: "working_seconds", label: "Working", colour: "bg-lw-live" },
  { field: "waiting_seconds", label: "Waiting", colour: "bg-lw-needs" },
  { field: "error_seconds", label: "Error", colour: "bg-lw-error" },
] as const

export function dayTimes(day: Times): string[] {
  return activitySegments.map(segment => `${duration(day[segment.field])} ${segment.label.toLowerCase()}`)
}

export function breakdownTabs(report: Report): { id: Breakdown; label: string; count: number }[] {
  return [
    { id: "tasks", label: "Tasks", count: report.by_task.length },
    { id: "workspaces", label: "Workspaces", count: report.by_workspace.length },
    { id: "projects", label: "Projects", count: report.by_directory.length },
    { id: "swarms", label: "Swarms", count: report.by_swarm.length },
    { id: "executions", label: "Executions", count: report.by_execution.length },
  ]
}

export function breakdownRows(active: Breakdown, report: Report) {
  switch (active) {
    case "tasks": return report.by_task
    case "workspaces": return report.by_workspace
    case "projects": return report.by_directory
    case "swarms": return report.by_swarm
    default: return report.by_execution
  }
}

/** What a breakdown with no rows says it has none of. */
export const breakdownNouns: Record<Breakdown, string> = { tasks: "task", workspaces: "workspace", projects: "project", swarms: "swarm", executions: "execution" }

export const defaultSort: Sort = { field: "working_seconds", direction: "desc" }

/** A second click on the column sorting descending turns it ascending; any other starts descending. */
export function nextSort(current: Sort, field: string): Sort {
  return { field, direction: current.field === field && current.direction === "desc" ? "asc" : "desc" }
}

const ariaSortNames: Record<SortDirection, "descending" | "ascending"> = { desc: "descending", asc: "ascending" }

export function ariaSort(sort: Sort, field: string): "descending" | "ascending" | "none" {
  return sort.field === field ? ariaSortNames[sort.direction] : "none"
}

/** Rows sorted on a numeric field; "total" is working, waiting and error added. */
export function sortRows<T extends object>(rows: readonly T[], sort: Sort): T[] {
  const value = (row: T) => {
    const record = row as Record<string, unknown>
    if (sort.field !== "total") return Number(record[sort.field] ?? 0)
    return Number(record.working_seconds ?? 0) + Number(record.waiting_seconds ?? 0) + Number(record.error_seconds ?? 0)
  }
  const sign = sort.direction === "asc" ? 1 : -1
  return [...rows].sort((a, b) => (value(a) - value(b)) * sign)
}

export const taskColumns: Record<"tree" | "flat", Column[]> = {
  tree: [["working_seconds", "Own working"], ["subagent_working_seconds", "Sub-agents"], ["aggregate_working_seconds", "Aggregate"], ["elapsed_seconds", "Elapsed"], ["waiting_seconds", "Waiting"], ["error_seconds", "Error"]],
  flat: [["working_seconds", "Working"], ["waiting_seconds", "Waiting"], ["error_seconds", "Error"], ["total", "Total"]],
}

/** A task's times under taskColumns: with sub-agent time when the server sends it. */
export function taskTimes(row: ReportTask, tree: boolean): string[] {
  if (!tree) return [duration(row.working_seconds), duration(row.waiting_seconds), duration(row.error_seconds), duration(totalSeconds(row))]
  return [duration(row.working_seconds), duration(row.subagent_working_seconds ?? 0), formatAggregate(row), duration(row.elapsed_seconds ?? 0), duration(row.waiting_seconds), duration(row.error_seconds)]
}

export const executionColumns: Column[] = [["working_seconds", "Active"], ["subagent_working_seconds", "Sub-agents"], ["waiting_seconds", "Waiting"], ["error_seconds", "Error"], ["wall_clock_seconds", "Wall clock"]]
export const swarmColumns: Column[] = [["working_seconds", "Working"], ["waiting_seconds", "Waiting"], ["error_seconds", "Error"], ["wall_clock_seconds", "Wall clock"], ["parallel_ratio", "Parallel ratio"], ["worker_count", "Workers"], ["subtask_count", "Subtasks"]]
export const namedColumns: Column[] = [["task_count", "Tasks"], ["working_seconds", "Working"], ["waiting_seconds", "Waiting"], ["error_seconds", "Error"], ["total", "Total"]]
