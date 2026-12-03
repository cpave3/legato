import { useState, type CSSProperties, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { ChevronRight } from "lucide-react"
import { cn } from "../lib/utils"
import { useNow } from "../hooks/useNow"
import { ago, runSummary } from "../lib/workflowView"
import { toneText } from "../lib/workflowTones"
import { relatedStatusLabel, relatedStatusText } from "../lib/relatedWork"
import { activeLine, needingRun, treeRows, treeRunCount, treeState, type Marker, type RunNode, type TreeRow } from "../lib/relatedRuns"
import { StatePill, StepBar } from "./workflow-status/WorkflowRunStatus"
import { Button } from "./ui/Button"

// A task's workflow runs in Related work (LEG-793): a card for each piece of
// work under way, the runs it started hanging from it as a tree drawn as a
// file tree is, and a row for each finished one under Linked.

// The tree's lines: quiet structure, not a control's boundary.
const line = "border-lw-line-strong/50"

// --c is the height of the middle of a row's first line, where its line
// meets its marker; a phone's rows are taller.
const rowsStyle = (mobile: boolean) => ({ "--c": mobile ? "22px" : "13px" }) as CSSProperties

function Pipe() {
  return <span className={cn("absolute inset-y-0 left-[7.5px] border-l", line)} />
}

// Cells left of a row's own: a pipe where that column's run has children
// still to come.
function Guides({ guides }: { guides: boolean[] }) {
  return guides.map((pipe, i) => <span key={i} aria-hidden="true" className="relative w-4 shrink-0">{pipe && <Pipe />}</span>)
}

// Elbow is a row's own ├ or └, from its caller's line to its marker.
function Elbow({ last }: { last: boolean }) {
  return (
    <span aria-hidden="true" className="relative w-4 shrink-0">
      {last
        ? <span className={cn("absolute -right-1 left-[7.5px] top-0 h-[var(--c)] rounded-bl-md border-b border-l", line)} />
        : <><Pipe /><span className={cn("absolute -right-1 left-2 top-[calc(var(--c)-0.5px)] border-t", line)} /></>}
    </span>
  )
}

const markerLook: Record<Marker, string> = {
  ring: cn("size-[9px] bg-lw-surface group-hover:bg-lw-raised", line),
  live: "border-lw-live bg-lw-surface group-hover:bg-lw-raised",
  needs: "border-lw-needs bg-lw-needs-soft",
  error: "border-lw-error bg-lw-error-soft text-lw-error",
  paused: "border-lw-error bg-lw-error-soft text-lw-error",
  done: "border-lw-done bg-lw-surface text-lw-done group-hover:bg-lw-raised",
  idle: "border-lw-text-2 bg-lw-surface text-lw-text-2 group-hover:bg-lw-raised",
  more: "border-dashed border-lw-line-strong bg-lw-surface text-lw-text-2 group-hover:bg-lw-raised",
}

const markerGlyph: Partial<Record<Marker, ReactNode>> = {
  live: <span className="size-[7px] rounded-full bg-lw-live" />,
  needs: <span className="size-1.5 rotate-45 bg-lw-needs" />,
  error: "✕", paused: "‖", done: "✓", idle: "–", more: "⋯",
}

// MarkerCell is the run's marker, on the line where its row meets it, and the
// line down to the runs it started.
function MarkerCell({ marker, kids }: { marker: Marker; kids: boolean }) {
  return (
    <span aria-hidden="true" className="relative w-4 shrink-0">
      {kids && <span className={cn("absolute bottom-0 left-[7.5px] top-[var(--c)] border-l", line)} />}
      <span className={cn("absolute left-2 top-[var(--c)] z-[1] grid size-[15px] -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border-[1.5px] text-[9px] font-semibold leading-none", markerLook[marker])}>
        {markerGlyph[marker]}
      </span>
    </span>
  )
}

const rowLook = "group flex min-h-[calc(var(--c)*2)] w-full items-stretch px-3 text-left text-[12.5px] no-underline hover:bg-lw-raised"
const nameLook = "min-w-0 flex-1 truncate pl-1.5 leading-[calc(var(--c)*2)]"
const posLook = "shrink-0 pl-2 font-lw-mono text-[11px] leading-[calc(var(--c)*2)] text-lw-faint"

const stateWord: Record<Marker, string> = { ring: "", live: "running", needs: "needs you", error: "failed", paused: "paused", done: "done", idle: "waiting", more: "" }

function Row({ row, onToggle }: { row: TreeRow; onToggle: (key: string) => void }) {
  if (row.kind === "now") {
    return (
      <li className="flex px-3">
        {row.depth > 0 && <><Guides guides={row.guides} /><span aria-hidden="true" className="relative w-4 shrink-0">{row.kids && <Pipe />}</span></>}
        <div className={cn("flex min-w-0 flex-1 flex-col gap-1.5 pb-2", row.depth > 0 ? "pl-1.5" : "pt-0.5")}>
          {row.text && <p className={cn("m-0 text-[12.5px] leading-[17px]", row.tone ? toneText[row.tone] : "text-lw-text")}>{row.text}</p>}
          {row.segments && <span className="flex items-center gap-2">
            <StepBar segments={row.segments} label={`Step ${row.at}`} className="flex-1" />
            <span aria-hidden="true" className="font-lw-mono text-[11px] text-lw-faint">{row.at}</span>
          </span>}
        </div>
      </li>
    )
  }
  const gutter = <><Guides guides={row.guides} /><Elbow last={row.last} /><MarkerCell marker={row.marker} kids={row.kids} /></>
  if (row.kind === "fold") {
    return (
      <li>
        <button type="button" aria-expanded={false} onClick={() => onToggle(row.key)} className={cn(rowLook, "cursor-pointer bg-transparent")}>
          {gutter}
          <span className={cn(nameLook, "text-lw-text-2")}>{row.label}</span>
          <span className={posLook}><ChevronRight size={12} aria-hidden="true" className="inline" /></span>
        </button>
      </li>
    )
  }
  const { run } = row.node
  const word = stateWord[row.marker]
  const leaf = !row.waits && row.marker !== "done"
  return (
    <li>
      <Link to={row.node.item.href} title={run.title} aria-label={row.waits || !word ? run.workflow : `${run.workflow}, ${word}`} className={rowLook}>
        {gutter}
        <span className={cn(nameLook, leaf ? "font-medium text-lw-text" : "text-lw-text-2")}>{run.workflow}</span>
        <span className={posLook}>{row.position}</span>
      </Link>
    </li>
  )
}

export function RunTreeRows({ root, mobile, finished = false }: { root: RunNode; mobile: boolean; finished?: boolean }) {
  const [opened, setOpened] = useState<Set<string>>(() => new Set())
  const open = (key: string) => setOpened((was) => new Set(was).add(key))
  return (
    <ul style={rowsStyle(mobile)} className="m-0 list-none p-0 pb-1.5">
      {treeRows(root, opened, { finished }).map((row) => (
        <Row key={row.kind === "fold" ? row.key : `${row.kind}:${row.node.run.id}`} row={row} onToggle={open} />
      ))}
    </ul>
  )
}

function startedText(root: RunNode, now: number): string {
  const when = ago(root.run.started_at || root.run.created_at, now)
  return when === "now" ? "Started just now" : `Started ${when} ago`
}

// WorkCard is a piece of work under way: its top run, with one state for all
// of it, the runs it started, and what a run inside asks of the operator.
export function WorkCard({ root, mobile }: { root: RunNode; mobile: boolean }) {
  const now = useNow(30_000)
  const state = treeState(root)
  const count = treeRunCount(root)
  const nested = root.children.length > 0
  const asks = needingRun(root)
  const path = activeLine(root)
  // The run at the end of the line already says what it asks.
  const askText = asks && asks !== path[path.length - 1] ? runSummary(asks.run).text : ""
  return (
    <article aria-label={root.run.title} className={cn("overflow-hidden rounded-lg border bg-lw-surface shadow-[var(--shadow-lw-panel)]", state.tone === "needs" ? "border-lw-needs/40" : "border-lw-line")}>
      <Link to={root.item.href} className={cn("group relative flex flex-col gap-0.5 px-3 pb-2 pt-2.5 text-lw-text no-underline hover:bg-lw-raised", nested && "pl-[34px]")}>
        {nested && <>
          <span aria-hidden="true" className={cn("absolute bottom-0 left-[19.5px] top-[19px] border-l", line)} />
          <span aria-hidden="true" className="absolute left-5 top-[19px] z-[1] size-[9px] -translate-x-1/2 -translate-y-1/2 rounded-full border-[1.5px] border-lw-line-strong/50 bg-lw-surface group-hover:bg-lw-raised" />
        </>}
        <span className="flex items-start justify-between gap-2">
          <span title={root.run.title} className="line-clamp-2 min-w-0 font-medium">{root.run.title}</span>
          <StatePill tone={state.tone} label={state.label} />
        </span>
        <span className="text-xs text-lw-text-2">{startedText(root, now)}{count > 1 && ` · ${count} runs`}</span>
      </Link>
      <RunTreeRows root={root} mobile={mobile} />
      {asks && <div className="flex flex-col items-start gap-2 px-3 pb-3 pt-0.5">
        {askText && <p className="m-0 text-[12.5px] leading-[17px] text-lw-needs">{askText}</p>}
        <Button asChild size="sm"><Link to={asks.item.href}>Open run</Link></Button>
      </div>}
    </article>
  )
}

// FinishedWorkRow is a finished piece of work under Linked: one row, its runs
// inside on request.
export function FinishedWorkRow({ root, mobile, className }: { root: RunNode; mobile: boolean; className: string }) {
  const [open, setOpen] = useState(false)
  const count = treeRunCount(root)
  const head = (
    <>
      <span className="flex items-center justify-between gap-2 text-xs text-lw-text-2">
        <span>Workflow{count > 1 && ` · ${count} runs`}</span>
        <span className={relatedStatusText(root.run.status)}>{relatedStatusLabel(root.run.status)}</span>
      </span>
      <span className="truncate">{root.run.title}</span>
    </>
  )
  if (count === 1) return <Link to={root.item.href} className={className}>{head}</Link>
  return (
    <div className={cn(className, "p-0 hover:bg-transparent")}>
      <Link to={root.item.href} className="flex flex-col gap-0.5 px-3 pb-1 pt-2.5 text-lw-text no-underline hover:bg-lw-raised">{head}</Link>
      <button type="button" aria-expanded={open} onClick={() => setOpen((was) => !was)}
        className="relative flex min-h-8 w-full cursor-pointer items-center bg-transparent px-3 text-left text-xs text-lw-text-2 hover:bg-lw-raised hover:text-lw-text max-md:min-h-11">
        <span aria-hidden="true" className="w-4 shrink-0 text-center"><ChevronRight size={12} className={cn("inline transition-transform motion-reduce:transition-none", open && "rotate-90")} /></span>
        <span className="pl-1.5">Runs inside</span>
        {open && <span aria-hidden="true" className="absolute bottom-0 left-[19.5px] top-[calc(50%+7px)] border-l border-lw-line-strong/50" />}
      </button>
      {open && <RunTreeRows root={root} mobile={mobile} finished />}
    </div>
  )
}
