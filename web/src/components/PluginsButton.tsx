import { useRef, useState } from "react"
import { createPortal } from "react-dom"
import { Puzzle } from "lucide-react"
import type { AgentPlugin } from "../lib/plugins"
import { useMenuLayer } from "./ui/useMenuLayer"

const look = "flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-raised px-3 text-xs text-lw-text transition-colors hover:border-[var(--theme-border,#4a4955)]"

// PluginsButton opens a plugin's page: the one plugin, or a menu of them.
export function PluginsButton({ items, onOpen }: { items: AgentPlugin[]; onOpen: (name: string) => void }) {
  const [open, setOpen] = useState(false)
  const menu = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  useMenuLayer({ open, onOpen: () => setOpen(true), onClose: () => setOpen(false), containerRef: menu, triggerRef: trigger, align: "right" })
  if (items.length === 0) return null
  const [first] = items
  if (items.length === 1) {
    return (
      <button type="button" onClick={() => onOpen(first.name)} title={first.description} className={look}>
        <Puzzle size={12} aria-hidden="true" />{first.label}
      </button>
    )
  }
  return (
    <div className="relative">
      <button ref={trigger} type="button" aria-label={`Plugins (${items.length})`} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((value) => !value)} className={look}>
        <Puzzle size={12} aria-hidden="true" />{first.label}<span className="text-lw-text-2">+{items.length - 1}</span>
      </button>
      {open && createPortal(
        <div ref={menu} role="menu" className="absolute right-0 top-full z-30 mt-1 max-h-[60vh] min-w-[220px] max-w-[calc(100vw-2rem)] overflow-y-auto rounded-md border border-lw-line-strong bg-lw-surface py-1 shadow-xl">
          {items.map((plugin) => (
            <button key={plugin.name} type="button" role="menuitem" onClick={() => { setOpen(false); onOpen(plugin.name) }} className="flex w-full flex-col px-3 py-1.5 text-left text-xs text-lw-text hover:bg-lw-raised">
              <span>{plugin.label}</span>
              <span className="text-lw-text-2">{plugin.description}</span>
            </button>
          ))}
        </div>, document.body,
      )}
    </div>
  )
}
