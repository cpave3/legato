import { useRef, type KeyboardEvent } from "react"
import { cn } from "../../lib/utils"
import { Chip } from "../ui/Chip"
import type { Breakdown } from "./reportParts"

const steps: Record<string, (at: number, count: number) => number> = {
  ArrowRight: (at, count) => (at + 1) % count,
  ArrowLeft: (at, count) => (at - 1 + count) % count,
  Home: () => 0,
  End: (_, count) => count - 1,
}

// BreakdownTabs choose the breakdown under them, each with its row count.
// The arrow keys, Home and End move between them, as tabs do.
export function BreakdownTabs({ tabs, active, onActive }: { tabs: { id: Breakdown; label: string; count: number }[]; active: Breakdown; onActive: (tab: Breakdown) => void }) {
  const list = useRef<HTMLDivElement>(null)
  const onKeyDown = (event: KeyboardEvent) => {
    const step = steps[event.key]
    if (!step) return
    event.preventDefault()
    const next = step(tabs.findIndex(tab => tab.id === active), tabs.length)
    onActive(tabs[next].id)
    list.current?.querySelectorAll<HTMLButtonElement>("[role=tab]")[next]?.focus()
  }
  return <div ref={list} role="tablist" aria-label="Report breakdowns" onKeyDown={onKeyDown} className="mb-4 flex gap-1 overflow-x-auto border-b border-lw-line">
    {tabs.map(tab => {
      const selected = active === tab.id
      return <button key={tab.id} type="button" role="tab" id={`report-tab-${tab.id}`} aria-selected={selected} aria-controls="report-breakdown" tabIndex={selected ? 0 : -1}
        onClick={() => onActive(tab.id)}
        className={cn("-mb-px inline-flex min-h-11 items-center gap-1.5 whitespace-nowrap border-b-2 px-3 text-sm", selected ? "border-lw-accent font-medium text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text")}>
        {tab.label} <Chip className="tabular-nums">{tab.count}</Chip>
      </button>
    })}
  </div>
}
