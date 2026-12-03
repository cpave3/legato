import { useState, type ReactNode } from "react"
import { ArrowLeft, Check, ExternalLink, FileDown, Loader2, MoreHorizontal, Send, Trash2 } from "lucide-react"
import { Link } from "react-router-dom"
import { Button } from "../ui/Button"
import { Dropdown } from "../ui/Dropdown"
import { BriefProgress } from "./parts"
import type { BriefModel } from "../../lib/briefItems"
import { pullText, pullToneClass } from "../../lib/pullStatus"
import type { ReviewBriefEntry } from "../../lib/review"
import { cn } from "../../lib/utils"

// The brief page's header (LEG-778): where you are, the pull requests and
// where each stands, how far the brief has got, Complete review with what
// it will do, the ⋯ menu, and the Brief and Changes tabs.

export type BriefView = "brief" | "diff"

type Props = {
  data: ReviewBriefEntry
  model: BriefModel
  view: BriefView
  onView: (view: BriefView) => void
  size: { add: number; del: number } | null
  busy: boolean
  onComplete: () => void
  onExport: () => void
  onPost: () => void
  onRemove: () => void
}

function plural(n: number, one: string, many: string) {
  return n === 1 ? one : many
}

function Crumb({ data }: { data: ReviewBriefEntry }) {
  return (
    <nav aria-label="Breadcrumb" className="flex flex-wrap items-center gap-1.5 text-xs text-lw-text-2">
      <Link to="/review" className="inline-flex items-center gap-1 hover:text-lw-text"><ArrowLeft size={13} /> <span className="hidden sm:inline">Review queue</span><span className="sm:hidden">Queue</span></Link>
      {data.task_id && <><span aria-hidden>/</span><span className="font-mono">{data.task_id}</span></>}
      <span aria-hidden>/</span>
      <span><span className="hidden sm:inline">Brief, revision</span><span className="sm:hidden">Rev</span> {data.brief.revision}</span>
      {data.loop_state !== "open" && <span className="rounded bg-lw-raised px-1.5 py-0.5 text-[10px] uppercase">loop {data.loop_state}</span>}
      {data.queue_done && <span className="rounded bg-lw-raised px-1.5 py-0.5 text-[10px] uppercase">out of the queue</span>}
    </nav>
  )
}

function PullChips({ data }: { data: ReviewBriefEntry }) {
  if (data.prs.length === 0) return null
  const chip = "inline-flex max-w-full items-center gap-1.5 rounded-md border border-lw-line bg-lw-surface px-2 py-1 text-xs"
  return (
    <ul aria-label="Pull requests" className="mt-2 flex flex-wrap gap-2">
      {data.prs.map((pr) => {
        const status = data.brief.pull_requests?.[String(pr.number)]
        const inner = <>
          <span className="font-mono text-lw-link">#{pr.number}</span>
          {pr.title && <span className="hidden max-w-[260px] truncate text-lw-text md:inline">{pr.title}</span>}
          {status && <span className={pullToneClass(status.tone)}>{pullText(status)}</span>}
          {pr.url && <ExternalLink size={11} className="shrink-0 text-lw-text-2" />}
        </>
        return <li key={pr.number}>{pr.url ? <a href={pr.url} target="_blank" rel="noreferrer" className={cn(chip, "hover:border-lw-line-strong")}>{inner}</a> : <span className={chip}>{inner}</span>}</li>
      })}
    </ul>
  )
}

function MenuItem({ icon, label, detail, onClick, danger }: { icon: ReactNode; label: string; detail: string; onClick: () => void; danger?: boolean }) {
  return (
    <button type="button" role="menuitem" onClick={onClick} className="flex w-full items-start gap-2.5 px-3 py-2 text-left hover:bg-lw-raised">
      <span className={cn("mt-0.5", danger ? "text-lw-danger" : "text-lw-text-2")}>{icon}</span>
      <span className="min-w-0">
        <span className={cn("block text-sm", danger ? "text-lw-danger" : "text-lw-text")}>{label}</span>
        <span className="block text-xs text-lw-text-2">{detail}</span>
      </span>
    </button>
  )
}

function Actions({ data, model, busy, onComplete, onExport, onPost, onRemove }: Props) {
  const [menuOpen, setMenuOpen] = useState(false)
  const ready = data.brief.state === "ready"
  const open = ready ? model.open.length : 0
  const pick = (act: () => void) => () => { setMenuOpen(false); act() }
  return (
    <div className="flex shrink-0 items-start gap-1">
      <Dropdown open={menuOpen} onOpenChange={setMenuOpen} minWidth={260}
        trigger={<Button variant="ghost" size="icon-sm" aria-label="More actions" onClick={() => setMenuOpen(!menuOpen)}><MoreHorizontal size={16} /></Button>}>
        {ready && <MenuItem icon={<FileDown size={14} />} label="Export as Markdown" detail="Downloads the brief as a .md file" onClick={pick(onExport)} />}
        {ready && <MenuItem icon={<Send size={14} />} label="Post to the pull requests" detail="Comments the brief on GitHub as the reviewer App" onClick={pick(onPost)} />}
        <MenuItem danger icon={<Trash2 size={14} />} label="Remove from the queue" detail="The brief and its review loop stay" onClick={pick(onRemove)} />
      </Dropdown>
      <div className="flex flex-col items-end">
        <Button size="sm" disabled={busy || data.queue_done || !ready} onClick={onComplete}>
          {busy ? <Loader2 size={13} className="animate-spin" /> : <Check size={13} />} <span className="hidden sm:inline">Complete review</span><span className="sm:hidden">Complete</span>
        </Button>
        {ready && !data.queue_done && <p className="mt-1 hidden text-[11px] text-lw-text-2 md:block">
          {open > 0 ? `${open} open ${plural(open, "item is", "items are")} acknowledged` : "Takes the brief out of your queue"}
        </p>}
      </div>
    </div>
  )
}

function Tab({ selected, onClick, children }: { selected: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" role="tab" aria-selected={selected} onClick={onClick}
      className={cn("-mb-px inline-flex items-center gap-1.5 border-b-2 px-3 pb-2.5 pt-1 text-sm", selected ? "border-lw-accent font-medium text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text")}>
      {children}
    </button>
  )
}

export function BriefPageHeader(props: Props) {
  const { data, model, view, onView, size } = props
  return (
    <header className="border-b border-lw-line px-4 pt-3 md:px-6 md:pt-4">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <Crumb data={data} />
          <h1 className="mt-1.5 text-lg font-semibold leading-snug md:text-xl">{data.title}</h1>
        </div>
        <Actions {...props} />
      </div>
      <PullChips data={data} />
      {data.brief.state === "ready" && data.brief.items.length > 0 && <BriefProgress counts={model.counts} className="mt-3" />}
      <div role="tablist" aria-label="Review view" className="mt-3 flex gap-1">
        <Tab selected={view === "brief"} onClick={() => onView("brief")}>
          Brief
          {model.counts.need > 0 && <span className="ml-0.5 rounded bg-lw-needs-soft px-1.5 py-px text-[11px] text-lw-needs">{model.counts.need} need you</span>}
        </Tab>
        <Tab selected={view === "diff"} onClick={() => onView("diff")}>
          Changes
          <span className="text-[11px] text-lw-text-2">{data.prs.length} {plural(data.prs.length, "PR", "PRs")}</span>
          {size && <span className="font-mono text-[11px]"><span className="text-lw-live">+{size.add}</span> <span className="text-lw-error">−{size.del}</span></span>}
        </Tab>
      </div>
    </header>
  )
}
