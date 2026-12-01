import { useEffect, useLayoutEffect, useState } from "react"
import { Link, useLocation } from "react-router-dom"
import { ChevronLeft, ChevronRight, CircleHelp, ShieldCheck, SlidersHorizontal } from "lucide-react"
import type { Approval } from "../../lib/approvals"
import type { AttentionItem } from "../../lib/attention"
import { itemAgent, needsYouKind, needsYouKinds, counted, railLeavesOut, railPage, streamRows } from "../../lib/needsYou"
import { RAIL_FOLDED, RAIL_OPEN, setRailFolded, setRailPage, setRailPresent, useRailState } from "../../lib/railState"
import { useAgentInView, useStream } from "../../hooks/useNeedsYou"
import { kindIcons, toneClass } from "../../lib/needsYouIcons"
import { approvalQuestions } from "../../lib/questionDrafts"
import { FocusButton } from "../approvals/ApprovalTray"
import { Empty, Stream } from "./Stream"

const iconButton = "inline-flex h-7 w-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"

// RailFooter says what the rail leaves out, with the page that has it.
export function RailFooter({ hidden, fyi }: { hidden: number; fyi: number }) {
  const left = railLeavesOut(hidden, fyi)
  if (!left) return null
  return (
    <div className="flex flex-wrap gap-x-1.5 border-t border-lw-line px-4 py-2.5 text-[11.5px] text-lw-text-2">
      <span>{left}</span><span>·</span><Link to="/attention?view=all" className="text-lw-link hover:underline">All in Attention</Link>
    </div>
  )
}

// NeedsYouRail is Attention, the column on the right of every page, from md
// up: what agents ask now, the work's decisions and alerts, by the rail
// settings. Folded, it is a strip with the count and one icon per entry.
export function NeedsYouRail() {
  const { pathname, search } = useLocation()
  const page = railPage(pathname, search)
  useLayoutEffect(() => setRailPage(page), [page])
  const { folded } = useRailState()
  const stream = useStream()
  useEffect(() => {
    setRailPresent(true)
    return () => setRailPresent(false)
  }, [])
  return folded ? <Folded {...stream} /> : <Open {...stream} />
}

function Folded({ list, approvals, count }: ReturnType<typeof useStream>) {
  const inView = useAgentInView()
  return (
    <aside aria-label="Attention, folded" style={{ width: RAIL_FOLDED }} className="hidden shrink-0 flex-col items-center gap-2 border-l border-lw-line bg-lw-rail py-3 md:flex">
      <button type="button" className={iconButton} aria-label="Open the rail" onClick={() => setRailFolded(false)}><ChevronLeft size={16} aria-hidden="true" /></button>
      {count > 0 && <span aria-label={counted(count)} className="mb-1.5 rounded-full bg-lw-needs-soft px-2 py-0.5 text-xs font-semibold text-lw-needs">{count}</span>}
      {streamRows(list.items, approvals.approvals, []).map((row) => {
        if (row.kind === "approval") return <ApprovalIcon key={row.approval.id} approval={row.approval} />
        return row.kind === "item" && <ItemIcon key={row.item.id} item={row.item} here={inView !== null && itemAgent(row.item) === inView} />
      })}
    </aside>
  )
}

function ApprovalIcon({ approval }: { approval: Approval }) {
  const asks = approvalQuestions(approval).length > 0
  const Icon = asks ? CircleHelp : ShieldCheck
  return (
    <button type="button" aria-label={`${asks ? "Question" : "Approval"}: ${approval.title}`} title={approval.title} onClick={() => setRailFolded(false)}
      className={`flex h-8 w-8 items-center justify-center rounded-lg ${toneClass[asks ? "question" : "needs"]}`}>
      <Icon size={16} aria-hidden="true" />
    </button>
  )
}

function ItemIcon({ item, here }: { item: AttentionItem; here: boolean }) {
  const [tip, setTip] = useState(false)
  const kind = needsYouKind(item)
  const Icon = kindIcons[kind]
  const key = item.task_key ?? item.task_id
  return (
    <div className="relative">
      <button type="button" aria-label={`${needsYouKinds[kind].word}: ${item.title}`} aria-describedby={tip ? `rail-tip-${item.id}` : undefined}
        onMouseEnter={() => setTip(true)} onMouseLeave={() => setTip(false)} onFocus={() => setTip(true)} onBlur={() => setTip(false)}
        onClick={() => setRailFolded(false)}
        className={`flex h-8 w-8 items-center justify-center rounded-lg ${toneClass[needsYouKinds[kind].tone]} ${here ? "outline outline-2 outline-offset-2 outline-lw-accent" : ""}`}>
        <Icon size={16} aria-hidden="true" />
      </button>
      {tip && (
        <div id={`rail-tip-${item.id}`} role="tooltip" className="absolute right-11 top-[-4px] z-30 w-60 rounded-lg border border-lw-line-strong/40 bg-lw-raised p-2.5 text-left text-xs leading-snug text-lw-text shadow-xl">
          {key && <div className="mb-1 text-[11px] text-lw-text-2">{key}{here ? " · this agent" : ""}</div>}
          <b className="font-semibold">{item.title}</b>
          {item.reason && <div className="mt-1 text-lw-text-2">{item.reason}</div>}
        </div>
      )}
    </div>
  )
}

function Open({ list, approvals, count }: ReturnType<typeof useStream>) {
  return (
    <aside aria-label="Attention" style={{ width: RAIL_OPEN }} className="hidden shrink-0 flex-col border-l border-lw-line bg-lw-rail md:flex">
      <div className="flex h-14 shrink-0 items-center gap-2 border-b border-lw-line pl-4 pr-2">
        <span className="text-sm font-semibold text-lw-text">Attention</span>
        {count > 0 && <span className="rounded-full bg-lw-needs-soft px-2 py-0.5 text-[11px] font-semibold text-lw-needs">{count}</span>}
        <span className="flex-1" />
        {approvals.asking && <FocusButton />}
        <Link to="/settings#needs-you-rail" className={iconButton} aria-label="What the rail shows"><SlidersHorizontal size={16} aria-hidden="true" /></Link>
        <button type="button" className={iconButton} aria-label="Fold the rail" onClick={() => setRailFolded(true)}><ChevronRight size={16} aria-hidden="true" /></button>
      </div>
      {list.error && <p role="alert" className="mx-3 mt-2 text-xs text-lw-error">{list.error}</p>}
      {list.loaded && count === 0
        ? <div className="flex flex-1 flex-col items-center justify-center gap-3 px-8 text-center">
            <Empty><p className="m-0 text-[12.5px] leading-normal text-lw-text-2">What agents ask, the decisions of your work and alerts appear here when they come.</p></Empty>
          </div>
        : <div className="flex flex-1 flex-col gap-2.5 overflow-y-auto p-3"><Stream list={list} approvals={approvals} /></div>}
      <RailFooter hidden={list.hidden} fyi={list.fyi} />
    </aside>
  )
}
