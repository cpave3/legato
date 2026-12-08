import { Component, createRef, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { ChevronDown } from "lucide-react"
import { cn } from "../../lib/utils"
import { missionPath } from "../../lib/mission"
import type { WorkItem } from "../../lib/workItems"
import { Chip } from "../ui/Chip"
import { DisclosureIcon } from "../ui/DisclosureIcon"
import { ink, panel, type Tone } from "./look"

// What Mission's lanes are made of.

// LastKnown marks what rests on a source that is behind: it was so when
// that source was last read.
export function LastKnown() {
  return <Chip tone="idle">Last known</Chip>
}

// Section is a lane: a heading the strip leads to, and its rows.
export function Section({ id, title, tone = "plain", aside, children }: { id: string; title: string; tone?: Tone; aside?: ReactNode; children: ReactNode }) {
  return (
    <section id={id} aria-labelledby={`${id}-title`} className="flex min-w-0 scroll-mt-4 flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-2">
        <h2 id={`${id}-title`} className={cn("m-0 text-sm font-semibold", ink(tone))}>{title}</h2>
        {aside && <span className="text-xs text-lw-text-2">{aside}</span>}
      </div>
      {children}
    </section>
  )
}

// ItemTitle is an item's key and title, which open its page.
export function ItemTitle({ item, className }: { item: Pick<WorkItem, "task_id" | "key" | "title" | "worker">; className?: string }) {
  return (
    <div className={cn("flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5", className)}>
      <span className="shrink-0 font-lw-mono text-xs font-medium text-lw-text-2">{item.key}</span>
      <Link data-keep={`title:${item.task_id}`} to={missionPath(item.task_id)} className="min-w-0 break-words font-medium text-lw-text no-underline hover:underline">{item.title || item.key}</Link>
      {item.worker && <span className="shrink-0 text-xs text-lw-text-2">on {item.worker.name}</span>}
    </div>
  )
}

export function Why({ children }: { children: ReactNode }) {
  return <p className="m-0 min-w-0 break-words text-body-dense text-lw-text-2">{children}</p>
}

// EmptyTab is the single quiet line shown when a focused lane tab has no rows.
export function EmptyTab({ message }: { message: string }) {
  return <div className={cn(panel, "px-5 py-6 text-sm text-lw-text-2")}>{message}</div>
}

// RowDisclosure toggles a Mission row's inline inspect drawer: 44px touch
// button below @xl, 28px quiet chevron from @xl.
export function RowDisclosure({ label, open, keep, onToggle, className }: {
  label: string
  open: boolean
  keep?: string
  onToggle: () => void
  className?: string
}) {
  return (
    <button
      type="button"
      aria-expanded={open}
      aria-label={label}
      data-keep={keep}
      onClick={onToggle}
      className={cn(
        "inline-flex size-11 shrink-0 items-center justify-center rounded-md text-lw-text-2 transition-colors hover:bg-lw-selected hover:text-lw-text @max-xl:border @max-xl:border-lw-line-strong @xl:size-7",
        className,
      )}
    >
      <DisclosureIcon open={open} />
    </button>
  )
}

export function More({ fold }: { fold: { id: string; open: boolean; rest: number; toggle: () => void } | null }) {
  if (!fold) return null
  return (
    <div className="border-t border-lw-line">
      <button type="button" aria-controls={fold.id} aria-expanded={fold.open} onClick={fold.toggle}
        className="flex min-h-11 w-full items-center gap-1.5 px-4 text-left text-body-dense text-lw-link hover:underline">
        <ChevronDown size={14} aria-hidden="true" className={cn(fold.open && "rotate-180")} />
        {fold.open ? "Show fewer" : `${fold.rest} more`}
      </button>
    </div>
  )
}

// KeepPlace keeps keyboard focus and the scroll position as rows move: a
// moved node loses its focus, and an item that changes lanes is drawn anew.
// What can be focused in a row says which it is (data-keep); the box has the
// focus of what is gone.
export class KeepPlace extends Component<{ className?: string; children: ReactNode }> {
  private box = createRef<HTMLDivElement>()

  getSnapshotBeforeUpdate() {
    const held = document.activeElement
    const inside = held instanceof HTMLElement && held !== this.box.current && this.box.current?.contains(held)
    return { inside, keep: inside ? held.dataset.keep : undefined, top: this.box.current?.scrollTop ?? 0 }
  }

  componentDidUpdate(_props: unknown, _state: unknown, was: { inside?: boolean; keep?: string; top: number }) {
    const box = this.box.current
    if (!box) return
    if (was.keep && document.activeElement?.getAttribute("data-keep") !== was.keep) {
      const [, id] = was.keep.split(/:(.*)/s)
      const places = [...box.querySelectorAll<HTMLElement>("[data-keep]")]
      const named = (name: string) => places.find((place) => place.dataset.keep === name && !place.matches(":disabled"))
      const again = named(was.keep) ?? named(`title:${id}`)
      // A row past its list's fold is not drawn: the page has the focus then.
      ;(again ?? box).focus({ preventScroll: true })
    } else if (was.inside && document.activeElement === document.body) box.focus({ preventScroll: true })
    if (box.scrollTop !== was.top) box.scrollTop = was.top
  }

  render() {
    return <div ref={this.box} tabIndex={-1} className={cn("outline-none", this.props.className)}>{this.props.children}</div>
  }
}

// RowsSkeleton stands where rows will be.
export function RowsSkeleton() {
  return (
    <div aria-hidden="true" data-testid="mission-skeleton" className={panel}>
      {["w-2/5", "w-1/3", "w-1/2"].map((width) => (
        <div key={width} className="flex flex-col gap-2 border-t border-lw-line px-4 py-3.5 first:border-t-0">
          <div className={cn("h-3 rounded bg-lw-raised", width)} /><div className="h-3 w-2/3 rounded bg-lw-raised" />
        </div>
      ))}
    </div>
  )
}
