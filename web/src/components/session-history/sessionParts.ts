// What the session history reads from an entry: pure, so the list, the
// panel and its actions read it the same way.
import type { SessionEntry, SessionFilters, SessionRun } from "../../lib/sessionHistory"

export function when(iso?: string): string {
  return iso ? new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : ""
}

// where a session ran: its repository and branch, else its folder.
export function where(entry: SessionEntry): string {
  return entry.repo ? `${entry.repo}${entry.branch ? ` · ${entry.branch}` : ""}` : entry.cwd
}

export function hasFilters(filters: SessionFilters): boolean {
  return Boolean(filters.q || filters.agent_kind || filters.state || filters.task || filters.repo)
}

// restoreOffers says which restores a session offers. A new task is offered
// whenever it can be restored, so also when its own task is busy; a Reeve
// conversation is resumed as the Reeve's, never in a new task.
export function restoreOffers(entry: SessionEntry): { task: boolean; newTask: boolean } {
  return { task: entry.restorable && !entry.new_task_only, newTask: entry.restorable && !entry.reeve }
}

// freshTarget is where Start fresh starts: in the session's task when that
// task can take it, else in a new one.
export function freshTarget(entry: SessionEntry): "task" | "new_task" {
  return entry.task_exists && !entry.task_archived && entry.slot === "main" ? "task" : "new_task"
}

// forgetBlocked says the session's agent still holds it: it is stopped or
// dismissed before the session can be forgotten.
export function forgetBlocked(entry: SessionEntry): boolean {
  return entry.state === "running" || entry.state === "interrupted"
}

export function runEnd(run: SessionRun): string {
  return run.ended_at ? `${run.end_reason ?? "ended"} ${when(run.ended_at)}` : "running"
}
