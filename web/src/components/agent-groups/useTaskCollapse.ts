import { useCallback, useMemo, useState } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import { taskGroupKey } from "../../lib/agentTasks"

// Which tasks with several agents the operator collapsed in the agent list,
// by group key (taskGroupKey). Kept in this browser, shared by the sidebar
// and the phone's picker.
export interface TaskCollapse {
  isCollapsed: (key: string) => boolean
  toggle: (key: string) => void
}

export const TASKS_COLLAPSED_KEY = "legato:agent-tasks:collapsed"

function read(): string[] {
  try {
    const value = JSON.parse(localStorage.getItem(TASKS_COLLAPSED_KEY) ?? "[]")
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : []
  } catch { // codeeval-ignore lost-errors/error-to-success: storage can throw (a private window, blocked site data); the default is used then, as when nothing was kept
    return []
  }
}

function write(list: string[]) {
  try {
    localStorage.setItem(TASKS_COLLAPSED_KEY, JSON.stringify(list))
  } catch { // codeeval-ignore lost-errors/empty-handler: storage can throw (a private window, blocked site data); the choice is then only not remembered
    // Not remembered: a private window or blocked storage.
  }
}

// useTaskCollapse keeps the collapsed tasks. A write forgets the tasks none
// of agents belongs to any more. A task never collapses or opens by itself.
export function useTaskCollapse(agents: AgentInfo[]): TaskCollapse {
  const [collapsed, setCollapsed] = useState(read)
  const present = useMemo(() => new Set(agents.map(taskGroupKey)), [agents])
  const isCollapsed = useCallback((key: string) => collapsed.includes(key), [collapsed])
  const toggle = useCallback((key: string) => {
    setCollapsed((current) => {
      const kept = current.filter((item) => item !== key && present.has(item))
      const next = current.includes(key) ? kept : [...kept, key]
      write(next)
      return next
    })
  }, [present])
  return useMemo(() => ({ isCollapsed, toggle }), [isCollapsed, toggle])
}
