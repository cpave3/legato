import { createContext, useEffect, useMemo, useRef, useState } from "react"
import { FolderInput } from "lucide-react"
import type { AgentInfo } from "../../lib/agentWire"
import type { AgentMenuHandler } from "../../lib/agentRows"
import { AgentContextMenu } from "../AgentContextMenu"

export interface BulkMove {
  listOrder: (agents: AgentInfo[]) => AgentInfo[]
  openMove: (agents: AgentInfo[], done: () => void) => void
}

interface Selection {
  ids: Set<string>
  choose: (id: string, action: "open" | "toggle" | "range") => void
  contextMenu: AgentMenuHandler
}

export const SidebarSelection = createContext<Selection | null>(null)

export function useSidebarSelection(agents: AgentInfo[], bulk?: BulkMove, singleMenu?: AgentMenuHandler) {
  const [ids, setIds] = useState(new Set<string>())
  const [menu, setMenu] = useState<{ agent: AgentInfo; position: { x: number; y: number } } | null>(null)
  const anchor = useRef<string | null>(null)
  const clear = () => {
    anchor.current = null
    setIds(new Set())
  }
  const choose: Selection["choose"] = (id, action) => {
    const previous = anchor.current
    anchor.current = id
    if (action === "open") return setIds(new Set())
    if (action === "range" && bulk) {
      const order = bulk.listOrder(agents).map((agent) => agent.task_id)
      const start = previous ? order.indexOf(previous) : -1
      const end = order.indexOf(id)
      const range = start < 0 || end < 0 ? [id] : order.slice(Math.min(start, end), Math.max(start, end) + 1)
      setIds(new Set(range))
      return
    }
    const next = new Set(ids)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setIds(next)
  }
  const selected = useMemo(() => ids.size && bulk
    ? bulk.listOrder(agents).filter((agent) => ids.has(agent.task_id))
    : [], [agents, bulk, ids])
  // A row hidden by a fold, a filter or a live update leaves the selection.
  useEffect(() => {
    if (selected.length !== ids.size) setIds(new Set(selected.map((agent) => agent.task_id)))
    if (menu && !selected.some((agent) => agent.task_id === menu.agent.task_id)) setMenu(null)
  }, [ids, selected, menu])

  useEffect(() => {
    if (!ids.size || menu) return
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented && !document.querySelector('[role="dialog"], [role="menu"]')) clear()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [ids, menu])
  const contextMenu: AgentMenuHandler = (agent, position) => {
    if (ids.has(agent.task_id)) setMenu({ agent, position })
    else singleMenu?.(agent, position)
  }
  return {
    selection: bulk ? { ids, choose, contextMenu } : null,
    contextMenu: bulk ? contextMenu : singleMenu,
    menu: menu && bulk && selected.length > 0 && (
      <AgentContextMenu
        {...menu}
        selectionCount={selected.length}
        onClose={() => setMenu(null)}
        entries={[{
          label: "Move to group…",
          icon: <FolderInput size={14} aria-hidden="true" />,
          onSelect: () => bulk.openMove(selected, clear),
        }]}
      />
    ),
  }
}
