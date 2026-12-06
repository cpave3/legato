import { useState, type ReactNode } from "react"
import { ArrowDown, ArrowUp } from "lucide-react"
import { EmptyState } from "../ui/EmptyState"
import type { ReportDirectory, ReportEnvelope, ReportExecution, ReportSwarm, ReportTask, ReportWorkspace } from "../../lib/report"
import {
  ariaSort, breakdownNouns, breakdownRows, defaultSort, duration, executionColumns, namedColumns, nextSort, sortRows, swarmColumns,
  taskColumns, taskTimes, totalSeconds, type Breakdown, type Column, type Sort,
} from "./reportParts"

const th = "whitespace-nowrap px-3 py-2 text-left text-xs font-medium text-lw-text-2"
const td = "whitespace-nowrap px-3 py-2 text-sm tabular-nums text-lw-text"
const tr = "border-t border-lw-line"

const sortIcons = { desc: ArrowDown, asc: ArrowUp }

interface Sorting { sort: Sort; onSort: (field: string) => void }

function SortButton({ label, field, sort, onSort }: Sorting & { label: string; field: string }) {
  const Icon = sortIcons[sort.direction]
  return <button type="button" onClick={() => onSort(field)} className="inline-flex min-h-6 items-center gap-1 hover:text-lw-text" aria-label={`Sort by ${label}`}>
    {label}{sort.field === field && <Icon aria-hidden="true" size={12} />}
  </button>
}

/** A breakdown's table: its plain headings, then its sortable ones. */
function Frame({ label, headings, columns, sorting, children }: { label: string; headings: string[]; columns: Column[]; sorting: Sorting; children: ReactNode }) {
  return <div className="overflow-x-auto"><table aria-label={label} className="w-full">
    <thead><tr>
      {headings.map(heading => <th key={heading} className={th}>{heading}</th>)}
      {columns.map(([field, heading]) => <th key={field} className={th} aria-sort={ariaSort(sorting.sort, field)}><SortButton label={heading} field={field} {...sorting} /></th>)}
    </tr></thead>
    <tbody>{children}</tbody>
  </table></div>
}

function Cells({ values }: { values: ReactNode[] }) {
  return <>{values.map((value, index) => <td key={index} className={td}>{value}</td>)}</>
}

function TasksTable({ rows, sorting }: { rows: ReportTask[]; sorting: Sorting }) {
  // Sub-agent columns only when the server sends sub-agent time.
  const tree = rows.some(row => row.aggregate_working_seconds !== undefined)
  return <Frame label="Tasks breakdown" headings={["ID", "Title", "Workspace", "Provider"]} columns={taskColumns[tree ? "tree" : "flat"]} sorting={sorting}>
    {rows.map(row => <tr key={row.task_id} className={tr}><Cells values={[row.display_id, row.title, row.workspace_name || "—", row.provider || "Local", ...taskTimes(row, tree)]} /></tr>)}
  </Frame>
}

function ExecutionsTable({ rows, sorting }: { rows: ReportExecution[]; sorting: Sorting }) {
  return <Frame label="Executions breakdown" headings={["Execution", "Kind", "Status", "Task", "Engram"]} columns={executionColumns} sorting={sorting}>
    {rows.map(row => <tr key={row.id} className={tr}><Cells values={[
      row.id, row.kind.replaceAll("_", " "), row.status, row.task_title || row.task_id || "Project execution", row.engram || "",
      duration(row.working_seconds), row.subagent_coverage === "none" ? "Not reported" : duration(row.subagent_working_seconds ?? 0),
      duration(row.waiting_seconds), duration(row.error_seconds), duration(row.wall_clock_seconds),
    ]} /></tr>)}
  </Frame>
}

function SwarmsTable({ rows, sorting }: { rows: ReportSwarm[]; sorting: Sorting }) {
  return <Frame label="Swarms breakdown" headings={["Title"]} columns={swarmColumns} sorting={sorting}>
    {rows.map(row => <tr key={row.parent_task_id} className={tr}><Cells values={[
      row.title || row.parent_task_id, duration(row.working_seconds), duration(row.waiting_seconds), duration(row.error_seconds), duration(row.wall_clock_seconds),
      row.parallel_ratio ? `${row.parallel_ratio.toFixed(1)}x` : "—", row.worker_count, row.subtask_count,
    ]} /></tr>)}
  </Frame>
}

/** Workspaces and projects: time by the name the tasks share. */
function NamedTable({ rows, projects, sorting }: { rows: (ReportWorkspace | ReportDirectory)[]; projects: boolean; sorting: Sorting }) {
  return <Frame label={`${projects ? "Projects" : "Workspaces"} breakdown`} headings={[projects ? "Project path" : "Workspace"]} columns={namedColumns} sorting={sorting}>
    {rows.map(row => {
      const name = "directory" in row ? row.directory : row.workspace_name
      const key = "directory" in row ? row.directory : String(row.workspace_id ?? row.workspace_name)
      return <tr key={key} className={tr}>
        <td className={`${td} max-w-80 truncate`} title={name}>{name || "Unassigned"}</td>
        <Cells values={[row.task_count, duration(row.working_seconds), duration(row.waiting_seconds), duration(row.error_seconds), duration(totalSeconds(row))]} />
      </tr>
    })}
  </Frame>
}

export function BreakdownTable({ active, envelope }: { active: Breakdown; envelope: ReportEnvelope }) {
  // Each tab mounts its own table (keyed on the tab), so it starts on the
  // default sort. An effect that reset the sort ran after mount and could
  // overwrite a sort clicked before it ran.
  const [sort, setSort] = useState(defaultSort)
  const sorting: Sorting = { sort, onSort: field => setSort(current => nextSort(current, field)) }
  const rows = sortRows<object>(breakdownRows(active, envelope.report), sort)
  if (rows.length === 0) return <EmptyState level={3} title={`No ${breakdownNouns[active]} activity in this period`} />
  switch (active) {
    case "tasks": return <TasksTable rows={rows as ReportTask[]} sorting={sorting} />
    case "executions": return <ExecutionsTable rows={rows as ReportExecution[]} sorting={sorting} />
    case "swarms": return <SwarmsTable rows={rows as ReportSwarm[]} sorting={sorting} />
    default: return <NamedTable rows={rows as (ReportWorkspace | ReportDirectory)[]} projects={active === "projects"} sorting={sorting} />
  }
}
