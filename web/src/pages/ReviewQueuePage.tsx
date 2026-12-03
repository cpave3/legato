import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { Check, CheckCircle2, ChevronRight, ClipboardList, Loader2, Map as MapIcon, Trash2, Undo2 } from "lucide-react"
import { Link, useLocation, useNavigate } from "react-router-dom"
import { BriefBar, BriefLegend, Kbd, Severity } from "../components/review-brief/parts"
import { useUndoToast } from "../components/review-brief/useUndoToast"
import { Button } from "../components/ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../components/ui/Dialog"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewQueue } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { clock } from "../lib/briefItems"
import { queueGroups, type QueueGroup } from "../lib/reviewQueueGroups"
import {
  bulkDeleteReviews, bulkRemoveReviewBriefs, completeReviewBrief, restoreReviewBriefs, reviewQueueHref, reviewQueueKey,
  type ReviewQueueItem,
} from "../lib/review"
import { cn } from "../lib/utils"

// The review queue (LEG-778): entries grouped as the brief page groups
// items (needs you, waiting on the agent, nothing needs you, and tours
// still being written, folded), each saying what needs you and naming its
// most severe open item. A brief that needs nothing completes from its
// row; Select (or X) picks entries to remove, and the dialog says what
// removing does to each before you confirm. J/K move, Enter opens.

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

function ago(iso: string, now = Date.now()): string {
  const at = new Date(iso.includes("T") ? iso : `${iso.replace(" ", "T")}Z`).getTime()
  if (Number.isNaN(at)) return ""
  const mins = Math.floor((now - at) / 60000)
  if (mins < 1) return "just now"
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.floor(hours / 24)
  return days === 1 ? "yesterday" : `${days} days ago`
}

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`
}

const isBrief = (item: ReviewQueueItem) => item.kind === "brief"
const label = (item: ReviewQueueItem) => item.name || item.title || item.task_id

// Chip is one thing an entry asks of you, in the brief page's colours.
function Chip({ tone, children }: { tone: "needs" | "answer" | "wait" | "quiet"; children: ReactNode }) {
  const tones = { needs: "bg-lw-needs-soft text-lw-needs", answer: "bg-lw-accent-soft text-lw-accent-text", wait: "bg-lw-live-soft text-lw-live", quiet: "bg-lw-idle-soft text-lw-text-2" }
  return <span className={cn("inline-flex h-[22px] items-center whitespace-nowrap rounded-md px-2 text-xs font-medium", tones[tone])}>{children}</span>
}

function Status({ item }: { item: ReviewQueueItem }) {
  const need = item.brief_need ?? item.brief_count ?? 0
  const answered = item.brief_answered ?? 0
  const waiting = item.brief_waiting ?? 0
  const chips: ReactNode[] = []
  if (!isBrief(item) && item.status !== "capturing") {
    if (item.unreviewed > 0) chips.push(<Chip key="steps" tone="needs">{plural(item.unreviewed, "step", "steps")} to review</Chip>)
    if (item.brief_id) chips.push(need + answered > 0 ? <Chip key="brief" tone="needs">Brief: {need + answered} {need + answered === 1 ? "needs" : "need"} you</Chip> : <Chip key="brief" tone="quiet">Brief: nothing needs you</Chip>)
    return <>{chips}</>
  }
  if (need > 0) chips.push(<Chip key="need" tone="needs">{need} {need === 1 ? "needs" : "need"} you</Chip>)
  if (answered > 0) chips.push(<Chip key="answer" tone="answer">{plural(answered, "new answer", "new answers")}</Chip>)
  if (waiting > 0) chips.push(<Chip key="wait" tone="wait">{waiting} waiting on the agent</Chip>)
  if (chips.length === 0 && item.status !== "capturing") chips.push(<Chip key="none" tone="quiet">Nothing needs you</Chip>)
  return <>{chips}</>
}

// TopLine is the entry's third line: its most severe item that needs you,
// the question it waits on, or why nothing needs you.
function TopLine({ item, group }: { item: ReviewQueueItem; group: QueueGroup }) {
  if (item.brief_top) {
    return <p className="mt-1.5 flex min-w-0 items-center gap-1.5 text-xs text-lw-text-2">
      <Severity severity={item.brief_top.severity} /><span aria-hidden>·</span><span className="truncate text-lw-text">{item.brief_top.title.replace(/`/g, "")}</span>
    </p>
  }
  if (group === "waiting") {
    const asked = item.brief_asked_at ? `Asked ${clock(item.brief_asked_at)}` : "Asked"
    return <p className="mt-1.5 flex items-center gap-1.5 text-xs text-lw-text-2"><span aria-hidden className="size-1.5 rounded-full bg-lw-live" />{asked}{item.agent_state === "working" ? " · the agent is working on it" : ""}</p>
  }
  if (isBrief(item) && group === "nothing") {
    return <p className="mt-1.5 text-xs text-lw-text-2">{item.nothing_needed ? `The briefer found nothing for you${item.revision ? ` in revision ${item.revision}` : ""}` : "Every item is settled"}</p>
  }
  return item.summary ? <p className="mt-1.5 truncate text-xs text-lw-text-2">{item.summary}</p> : null
}

type RowProps = {
  item: ReviewQueueItem
  group: QueueGroup
  focused: boolean
  selected: boolean
  selecting: boolean
  busy: boolean
  onToggle: () => void
  onFocus: () => void
  onComplete: () => void
}

function Row({ item, group, focused, selected, selecting, busy, onToggle, onFocus, onComplete }: RowProps) {
  const settled = item.brief_settled ?? 0
  const need = (item.brief_need ?? item.brief_count ?? 0) + (item.brief_answered ?? 0)
  const waiting = item.brief_waiting ?? 0
  const hasBar = !!item.brief_id || isBrief(item)
  const completable = isBrief(item) && group === "nothing" && !selecting
  const name = label(item)
  return (
    <li data-queue-row={reviewQueueKey(item)}
      className={cn("group relative border-t border-lw-line first:border-t-0 md:grid md:grid-cols-[36px_minmax(0,1fr)_380px_120px] md:items-center",
        selected ? "bg-lw-accent-soft" : focused ? "bg-lw-selected" : "hover:bg-lw-raised", selecting && "max-md:grid max-md:grid-cols-[40px_minmax(0,1fr)]")}>
      {focused && <span aria-hidden className="pointer-events-none absolute inset-0 rounded-[inherit] ring-1 ring-inset ring-lw-accent-ring" />}
      <label className={cn("relative z-10 flex items-center justify-center self-stretch md:pl-1", !selecting && "max-md:hidden")}>
        <input type="checkbox" aria-label={`Select ${name}`} checked={selected} onChange={onToggle}
          className={cn("size-4 cursor-pointer accent-indigo-500 max-md:size-5", !(selecting || selected || focused) && "opacity-0 focus-visible:opacity-100 group-hover:opacity-100")} />
      </label>
      <Link to={reviewQueueHref(item)} onFocus={onFocus} className="relative flex min-w-0 flex-col px-4 py-3 md:px-0 md:pr-4">
        <p className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-lw-text-2 max-md:mb-0.5 md:order-2 md:mt-0.5">
          <span className="font-mono">{item.task_id}</span>
          <span aria-hidden>·</span>
          {isBrief(item)
            ? <span className="inline-flex items-center gap-1"><ClipboardList size={12} /><span className="max-md:hidden">{item.revision ? `Brief, rev ${item.revision}` : "Brief"}</span><span className="md:hidden">{item.revision ? `Brief rev ${item.revision}` : "Brief"}</span></span>
            : <span className="inline-flex items-center gap-1"><MapIcon size={12} /> {item.status === "capturing" ? "Tour, still being written" : "Guided tour"}</span>}
          {item.prs && item.prs.length > 0 && <span className="hidden items-center gap-1.5 md:inline-flex"><span aria-hidden>·</span>{item.prs.map((n) => <span key={n} className="font-mono text-lw-link">#{n}</span>)}</span>}
          {item.activity_at && <><span aria-hidden>·</span><time dateTime={item.activity_at}><span className="max-md:hidden">Ready </span>{ago(item.activity_at)}</time></>}
        </p>
        <h3 className="text-[15px] font-semibold leading-snug text-lw-text md:order-1 md:truncate md:text-sm">{name}</h3>
        <div className="mt-2 flex flex-wrap gap-1.5 md:hidden"><Status item={item} /></div>
        <div className="min-w-0 md:order-3"><TopLine item={item} group={group} /></div>
      </Link>
      <div className={cn("hidden flex-col items-start gap-2 py-3 pr-4 md:flex", selecting && "md:flex")}>
        <div className="flex flex-wrap gap-1.5"><Status item={item} /></div>
        {hasBar && <BriefBar need={need} waiting={waiting} settled={settled} className="w-full max-w-[220px]" />}
      </div>
      <div className={cn("flex justify-end px-4 pb-3 md:p-0 md:pr-4", !completable && "max-md:hidden")}>
        {completable
          ? <Button variant="outline" size="sm" disabled={busy} onClick={onComplete} className="max-md:absolute max-md:right-3 max-md:top-3 max-md:z-10"><Check size={13} /> Complete</Button>
          : <ChevronRight aria-hidden size={16} className="text-lw-text-2 group-hover:text-lw-text" />}
      </div>
    </li>
  )
}

const groupInfo: Record<Exclude<QueueGroup, "capturing">, { title: string; aside: string }> = {
  needs: { title: "Needs you", aside: "Highest severity first, then oldest" },
  waiting: { title: "Waiting on the agent", aside: "Comes back up when the agent answers" },
  nothing: { title: "Nothing needs you", aside: "Complete takes them out of your queue; the loops go on" },
}

export function ReviewQueuePage() {
  const { baseUrl } = useServer()
  const location = useLocation()
  const navigate = useNavigate()
  const { data, loading, error, refresh } = useReviewQueue(true)
  const items = useMemo(() => data ?? [], [data])
  const groups = useMemo(() => queueGroups(items), [items])
  // The rows in the order shown, for J/K: the folded group only when open.
  const [capOpen, setCapOpen] = useState(false)
  const shown = useMemo(() => [...groups.needs, ...groups.waiting, ...groups.nothing, ...(capOpen ? groups.capturing : [])], [groups, capOpen])
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [focused, setFocused] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const toast = useUndoToast()
  const listRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const visible = new Set(items.map(reviewQueueKey))
    setSelected((current) => {
      const next = new Set([...current].filter((key) => visible.has(key)))
      return next.size === current.size ? current : next
    })
  }, [items])

  const restore = useCallback(async (loopIds: string[]) => {
    try {
      await restoreReviewBriefs(baseUrl, loopIds)
      await refresh()
    } catch (cause) {
      setActionError(errorMessage(cause))
    }
  }, [baseUrl, refresh])

  // Completed or removed from the brief page: say so here, with Undo.
  const left = (location.state as { left?: { loopId: string; label: string } } | null)?.left
  const showToast = toast.show
  useEffect(() => {
    if (!left) return
    showToast(`${left.label} left your queue. Its loop goes on.`, () => restore([left.loopId]))
    navigate(location.pathname, { replace: true, state: null })
  }, [left, showToast, restore, navigate, location.pathname])

  const selectedItems = items.filter((item) => selected.has(reviewQueueKey(item)))
  const current = focused && shown.some((item) => reviewQueueKey(item) === focused) ? focused : null

  function toggle(key: string) {
    setActionError(null)
    setSelected((was) => {
      const next = new Set(was)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
    setSelecting(true)
  }

  function stopSelecting() {
    setSelecting(false)
    setSelected(new Set())
  }

  async function completeRow(item: ReviewQueueItem) {
    setBusy(true)
    setActionError(null)
    try {
      await completeReviewBrief(baseUrl, item.loop_id ?? "")
      await refresh()
      toast.show(`Completed ${item.task_id || label(item)}. Its loop goes on.`, () => restore([item.loop_id ?? ""]))
    } catch (cause) {
      setActionError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  const goingTours = selectedItems.filter((item) => !isBrief(item))
  const goingBriefs = selectedItems.filter((item) => isBrief(item) && !item.held)
  const held = selectedItems.filter((item) => isBrief(item) && item.held)
  const going = goingTours.length + goingBriefs.length

  async function removeSelected() {
    setBusy(true)
    setActionError(null)
    try {
      if (goingTours.length > 0) await bulkDeleteReviews(baseUrl, goingTours.map((item) => item.tour_id))
      const loops = goingBriefs.map((item) => item.loop_id ?? "")
      const removed = loops.length > 0 ? await bulkRemoveReviewBriefs(baseUrl, loops) : 0
      setConfirming(false)
      stopSelecting()
      await refresh()
      const count = goingTours.length + removed
      toast.show(`Removed ${count} from the queue.`, loops.length > 0 ? () => restore(loops) : undefined)
    } catch (cause) {
      setActionError(errorMessage(cause))
      setConfirming(false)
    } finally {
      setBusy(false)
    }
  }

  // The keys: J/K move, X selects, Enter opens, Escape leaves selecting.
  const keys = useRef({ shown, current, selecting, toggle, stopSelecting })
  keys.current = { shown, current, selecting, toggle, stopSelecting }
  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      const target = event.target as HTMLElement | null
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return
      if (target && (target.tagName === "INPUT" && (target as HTMLInputElement).type !== "checkbox" || target.tagName === "TEXTAREA" || target.isContentEditable)) return
      if (document.querySelector('[role="dialog"],[role="menu"]')) return
      const { shown, current, selecting, toggle, stopSelecting } = keys.current
      const at = shown.findIndex((item) => reviewQueueKey(item) === current)
      const key = event.key
      if ((key === "j" || key === "k") && shown.length > 0) {
        event.preventDefault()
        const next = at < 0 ? 0 : Math.min(shown.length - 1, Math.max(0, at + (key === "j" ? 1 : -1)))
        const nextKey = reviewQueueKey(shown[next])
        setFocused(nextKey)
        const row = [...(listRef.current?.querySelectorAll<HTMLElement>("[data-queue-row]") ?? [])].find((el) => el.dataset.queueRow === nextKey)
        row?.scrollIntoView?.({ block: "nearest" })
        row?.querySelector<HTMLElement>("a")?.focus({ preventScroll: true })
      } else if (key === "x" && at >= 0) {
        event.preventDefault()
        toggle(reviewQueueKey(shown[at]))
      } else if (key === "Escape" && selecting) {
        event.preventDefault()
        stopSelecting()
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])

  const row = (group: QueueGroup) => (item: ReviewQueueItem) => {
    const key = reviewQueueKey(item)
    return <Row key={key} item={item} group={group} focused={current === key} selected={selected.has(key)} selecting={selecting} busy={busy}
      onToggle={() => toggle(key)} onFocus={() => setFocused(key)} onComplete={() => void completeRow(item)} />
  }

  const active = groups.needs.length + groups.waiting.length + groups.nothing.length
  const allSelected = shown.length > 0 && shown.every((item) => selected.has(reviewQueueKey(item)))

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
      <header className={cn("border-b border-lw-line px-4 py-3 md:px-6 md:py-4", selecting && "bg-lw-surface")}>
        {selecting ? (
          <div className="flex min-h-[52px] flex-wrap items-center gap-2">
            <h1 className="mr-2 text-base font-semibold">{selected.size} selected</h1>
            <Button variant="ghost" size="sm" onClick={() => setSelected(allSelected ? new Set() : new Set(shown.map(reviewQueueKey)))}>{allSelected ? "Select none" : "Select all"}</Button>
            <div className="ml-auto flex items-center gap-2">
              <Button variant="outline" size="sm" onClick={stopSelecting}>Cancel</Button>
              <Button variant="destructive" size="sm" disabled={selected.size === 0 || busy} onClick={() => setConfirming(true)}><Trash2 size={13} /> <span className="max-sm:hidden">Remove from the queue</span><span className="sm:hidden">Remove</span></Button>
            </div>
          </div>
        ) : (
          <div className="flex items-start justify-between gap-3">
            <div>
              <h1 className="text-lg font-semibold md:text-xl">Review queue</h1>
              {active > 0 && <BriefLegend className="mt-1.5" parts={[
                { count: groups.needs.length, label: "need you", tone: "bg-lw-needs" },
                { count: groups.waiting.length, label: "waiting on the agent", tone: "bg-lw-live" },
                { count: groups.nothing.length, label: "ready to complete", tone: "bg-lw-done" },
              ]} />}
            </div>
            {items.length > 0 && <Button variant="outline" size="sm" onClick={() => setSelecting(true)}>Select</Button>}
          </div>
        )}
      </header>

      <div ref={listRef} className="min-h-0 flex-1 overflow-y-auto">
        <div className={cn("mx-auto max-w-[1080px] px-3 py-4 md:px-6 md:py-5", selecting && "is-selecting")}>
          {loading && !data && <LoadingState label="Loading the review queue…" />}
          {error && <div role="alert" className="mb-3 rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{error}</div>}
          {actionError && <div role="alert" className="mb-3 rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{actionError}</div>}
          {data && active === 0 && (
            <div className="flex flex-col items-center gap-2 py-20 text-lw-text-2">
              <CheckCircle2 size={28} />
              <p className="text-sm">Nothing needs review.</p>
            </div>
          )}
          <div className="space-y-7">
            {(["needs", "waiting", "nothing"] as const).map((group) => groups[group].length > 0 && (
              <section key={group} aria-label={groupInfo[group].title}>
                <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-4 px-1">
                  <h2 className="text-sm font-semibold">{groupInfo[group].title} <span className="ml-1 font-normal text-lw-text-2">{groups[group].length}</span></h2>
                  <span className="hidden text-xs text-lw-text-2 md:inline">{groupInfo[group].aside}</span>
                </div>
                <ul className="overflow-hidden rounded-xl border border-lw-line bg-lw-surface">{groups[group].map(row(group))}</ul>
              </section>
            ))}
            {groups.capturing.length > 0 && (
              <section aria-label="Tours still being written">
                <div className="flex flex-wrap items-baseline justify-between gap-x-4 px-1">
                  <button type="button" aria-expanded={capOpen} onClick={() => setCapOpen(!capOpen)} className="inline-flex items-center gap-1.5 text-sm font-semibold">
                    <ChevronRight aria-hidden size={14} className={cn("transition-transform", capOpen && "rotate-90")} />
                    Tours still being written <span className="ml-1 font-normal text-lw-text-2">{groups.capturing.length}</span>
                  </button>
                  <span className="hidden text-xs text-lw-text-2 md:inline">The agent hasn't marked them ready</span>
                </div>
                {capOpen && <ul className="mt-2 overflow-hidden rounded-xl border border-lw-line bg-lw-surface">{groups.capturing.map(row("capturing"))}</ul>}
              </section>
            )}
          </div>
          {shown.length > 0 && (
            <p className="mt-5 hidden flex-wrap items-center gap-1 text-[11px] text-lw-text-2 md:flex">
              <Kbd>J</Kbd><Kbd>K</Kbd> move · <Kbd>Enter</Kbd> open · <Kbd>X</Kbd> select
            </p>
          )}
        </div>
      </div>

      <Dialog open={confirming} onClose={() => setConfirming(false)} dismissible={!busy}>
        <DialogPanel className="max-w-md">
          <DialogHeader>
            <DialogTitle>{going > 0 ? `Remove ${going} from the queue?` : "Nothing can be removed"}</DialogTitle>
            <DialogClose disabled={busy} />
          </DialogHeader>
          <DialogBody className="space-y-3 text-sm">
            {going > 0 && <ul aria-label="Removed" className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
              {[...goingTours, ...goingBriefs].map((item) => (
                <li key={reviewQueueKey(item)} className="flex gap-2.5 px-3 py-2.5">
                  {isBrief(item) ? <ClipboardList aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-text-2" /> : <MapIcon aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-text-2" />}
                  <div className="min-w-0">
                    <p className="truncate text-lw-text">{label(item)}</p>
                    <p className="text-xs text-lw-text-2">{isBrief(item) ? "Leaves the queue. The brief and its review loop stay." : "The tour and its comments are deleted."}</p>
                  </div>
                </li>
              ))}
            </ul>}
            {held.length > 0 && <div>
              <p className="flex items-center gap-1.5 text-lw-text-2"><Undo2 aria-hidden size={13} /> {held.length === 1 ? "This one stays" : "These stay"}</p>
              <ul aria-label="Stays" className="mt-1.5 space-y-1.5">
                {held.map((item) => (
                  <li key={reviewQueueKey(item)} className="pl-5 text-lw-text-2">
                    <p className="truncate">{label(item)}</p>
                    <p className="text-xs">Its review loop waits on its items: acknowledge or flag them, or complete the brief.</p>
                  </li>
                ))}
              </ul>
            </div>}
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirming(false)}>Cancel</Button>
            {going > 0 && <Button variant="destructive" size="sm" disabled={busy} onClick={() => void removeSelected()}>
              {busy ? <Loader2 size={13} className="animate-spin" /> : <Trash2 size={13} />} Remove {going} from the queue
            </Button>}
          </DialogFooter>
        </DialogPanel>
      </Dialog>
      {toast.element}
    </div>
  )
}
