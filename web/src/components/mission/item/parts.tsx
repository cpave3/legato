import { useId, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { ChevronRight } from "lucide-react"
import { missionPath } from "../../../lib/mission"
import { cn } from "../../../lib/utils"
import { panel, useFold } from "../look"
import { More, Section } from "../parts"

// What the sections of a work item's page are made of.

export const textLink = "text-lw-link underline-offset-2 hover:underline"

export function Row({ className, children }: { className?: string; children: ReactNode }) {
  return <li className={cn("flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1 border-t border-lw-line px-4 py-2.5 first:border-t-0", className)}>{children}</li>
}

// Rows is a section's list, folded past a limit.
export function Rows<T>({ rows, limit, render }: { rows: T[]; limit?: number; render: (row: T, i: number) => ReactNode }) {
  const fold = useFold(rows, limit)
  return (
    <>
      <ul id={fold.id} className="m-0 list-none p-0">{fold.shown.map(render)}</ul>
      <More fold={fold.more} />
    </>
  )
}

export function Panel({ children }: { children: ReactNode }) {
  return <div className={panel}>{children}</div>
}

export function MainSection({ id, title, aside, children }: { id: string; title: string; aside?: ReactNode; children: ReactNode }) {
  return <Section id={`item-${id}`} title={title} aside={aside}><Panel>{children}</Panel></Section>
}

// Secondaries holds the sections that are, on a phone, rows of one panel
// that open.
export function Secondaries({ children }: { children: ReactNode }) {
  return <div className="flex min-w-0 flex-col @max-4xl:overflow-hidden @max-4xl:rounded-xl @max-4xl:border @max-4xl:border-lw-line @max-4xl:bg-lw-surface @4xl:gap-[18px]">{children}</div>
}

// SecondarySection is a section where there is room, else a row that says
// its summary and opens.
export function SecondarySection({ id, title, summary, children }: { id: string; title: string; summary: string; children: ReactNode }) {
  const body = useId()
  const [open, setOpen] = useState(false)
  return (
    <section aria-label={title} className="flex min-w-0 flex-col border-lw-line @max-4xl:border-t @max-4xl:first:border-t-0 @4xl:gap-2">
      <h2 className="m-0 hidden text-sm font-semibold text-lw-text @4xl:block">{title}</h2>
      <button type="button" data-keep={`open:${id}`} aria-expanded={open} aria-controls={body} onClick={() => setOpen((was) => !was)}
        className="flex min-h-12 w-full items-center gap-2 px-4 text-left text-sm text-lw-text @4xl:hidden">
        <span className="font-medium">{title}</span><span className="ml-auto min-w-0 truncate text-lw-text-2">{summary}</span>
        <ChevronRight size={16} aria-hidden="true" className={cn("shrink-0 text-lw-text-2", open && "rotate-90")} />
      </button>
      <div id={body} className={cn("min-w-0 @max-4xl:border-t @max-4xl:border-lw-line @4xl:block @4xl:overflow-hidden @4xl:rounded-xl @4xl:border @4xl:border-lw-line @4xl:bg-lw-surface @4xl:shadow-[var(--shadow-lw-panel)]", !open && "hidden")}>{children}</div>
    </section>
  )
}

// CardLink is another work item's key, which opens its page.
export function CardLink({ taskId, card }: { taskId: string; card?: { key: string; title?: string } }) {
  return <Link to={missionPath(taskId)} className={cn(textLink, "font-lw-mono text-xs")}>{card?.key ?? taskId}</Link>
}
