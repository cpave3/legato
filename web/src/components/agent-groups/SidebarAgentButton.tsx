import { useContext, type ComponentProps } from "react"
import { CheckSquare } from "lucide-react"
import type { AgentInfo } from "../../lib/agentWire"
import { SidebarSelection } from "./SidebarSelection"

export function SidebarAgentButton({ agent, onOpen, children, ...props }: ComponentProps<"button"> & {
  agent: AgentInfo
  onOpen: (id: string) => void
}) {
  const selection = useContext(SidebarSelection)
  const id = agent.task_id
  const marked = selection?.ids.has(id)
  return (
    <>
      {marked && <CheckSquare size={14} aria-hidden="true" className="ml-1 mt-2 shrink-0 text-lw-accent-text" />}
      <button
        {...props}
        aria-pressed={marked}
        onClick={(event) => {
          const action = event.shiftKey ? "range" : event.ctrlKey || event.metaKey ? "toggle" : "open"
          selection?.choose(id, action)
          if (!selection || action === "open") onOpen(id)
        }}
        onKeyDown={(event) => {
          if (!selection) return
          if (event.key === " ") {
            event.preventDefault()
            if (!event.repeat) selection.choose(id, event.shiftKey ? "range" : "toggle")
          } else if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
            event.preventDefault()
            const rect = event.currentTarget.getBoundingClientRect()
            selection.contextMenu(agent, { x: rect.left, y: rect.bottom })
          }
        }}
      >
        {children}
      </button>
    </>
  )
}
