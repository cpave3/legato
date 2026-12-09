import { Fragment, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { Puzzle } from "lucide-react"
import { entriesOf, shownBadge, type AgentPlugin } from "../lib/plugins"
import { useMenuLayer } from "./ui/useMenuLayer"

const look = "flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-raised px-3 text-xs text-lw-text transition-colors hover:border-[var(--theme-border,#4a4955)]"

// PluginsButton is the Plugins menu: every entry of every plugin that is
// on, under its plugin's name when there is more than one. An entry opens
// its plugin's page; its badge is what the plugin counts for the task.
export function PluginsButton({ items, onOpen }: { items: AgentPlugin[]; onOpen: (name: string, entry: number) => void }) {
  const [open, setOpen] = useState(false)
  const menu = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  useMenuLayer({ open, onOpen: () => setOpen(true), onClose: () => setOpen(false), containerRef: menu, triggerRef: trigger, align: "right" })
  if (items.length === 0) return null
  const grouped = items.length > 1
  return (
    <div className="relative">
      <button ref={trigger} type="button" aria-label="Plugins" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((value) => !value)} className={look}>
        <Puzzle size={12} aria-hidden="true" /><span className="hidden sm:inline">Plugins</span>
      </button>
      {open && createPortal(
        <div ref={menu} role="menu" aria-label="Plugins" className="absolute right-0 top-full z-30 mt-1 max-h-[60vh] min-w-[220px] max-w-[calc(100vw-2rem)] overflow-y-auto rounded-md border border-lw-line-strong bg-lw-surface py-1 shadow-xl">
          {items.map((plugin, i) => {
            const entries = entriesOf(plugin).map((entry, index) => {
              const badge = shownBadge(entry.badge)
              return (
                <button key={`${entry.label}:${index}`} type="button" role="menuitem" title={plugin.description} aria-label={badge ? `${entry.label} (${badge})` : entry.label}
                  onClick={() => { setOpen(false); onOpen(plugin.name, index) }}
                  className="flex w-full items-center gap-3 px-3 py-1.5 text-left text-xs text-lw-text hover:bg-lw-raised">
                  <span className="min-w-0 flex-1 truncate">{entry.label}</span>
                  {badge && <span aria-hidden="true" className="shrink-0 rounded-sm bg-lw-raised px-1.5 font-lw-mono tabular-nums text-lw-text-2">{badge}</span>}
                </button>
              )
            })
            if (!grouped) return <Fragment key={plugin.name}>{entries}</Fragment>
            return (
              <div key={plugin.name} role="group" aria-label={plugin.name} className={i > 0 ? "mt-1 border-t border-lw-line pt-1" : undefined}>
                <div aria-hidden="true" className="px-3 pb-0.5 pt-1 text-xs text-lw-text-2">{plugin.name}</div>
                {entries}
              </div>
            )
          })}
        </div>, document.body,
      )}
    </div>
  )
}
