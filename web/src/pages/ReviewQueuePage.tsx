import { useEffect, useMemo, useRef, useState } from "react"
import { CheckCircle2, ChevronRight, Trash2 } from "lucide-react"
import { Link, useLocation, useNavigate } from "react-router-dom"
import { BriefLegend, Kbd } from "../components/review-brief/parts"
import { useUndoToast } from "../components/review-brief/useUndoToast"
import { useWindowKeys } from "../components/review-brief/useWindowKeys"
import { QueueRow } from "../components/review-queue/QueueRow"
import { RemoveDialog } from "../components/review-queue/RemoveDialog"
import { useQueueActions } from "../components/review-queue/useQueueActions"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewQueue } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { queueGroups, removalPlan, type QueueGroup, type QueueGroups } from "../lib/reviewQueueGroups"
import { reviewQueueKey, type ReviewQueueItem } from "../lib/review"
import { cn } from "../lib/utils"

// The review queue (LEG-778): entries grouped as the brief page groups
// items (needs you, waiting on the agent, nothing needs you, and tours
// still being written, folded), each saying what needs you and naming its
// most severe open item. A brief that needs nothing completes from its
// row; Select (or X) picks entries to remove, and the dialog says what
// removing does to each before you confirm. J/K move, Enter opens.

const groupInfo: Record<Exclude<QueueGroup, "capturing">, { title: string; aside: string }> = {
  needs: { title: "Needs you", aside: "Highest severity first, then oldest" },
  waiting: { title: "Waiting on the agent", aside: "Comes back up when the agent answers" },
  nothing: { title: "Nothing needs you", aside: "Complete takes them out of your queue; the loops go on" },
}

// useSelection is the entries picked for removal, kept to those still in
// the queue.
function useSelection(items: ReviewQueueItem[]) {
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  useEffect(() => {
    const visible = new Set(items.map(reviewQueueKey))
    setSelected((current) => {
      const next = new Set([...current].filter((key) => visible.has(key)))
      return next.size === current.size ? current : next
    })
  }, [items])
  const toggle = (key: string) => {
    setSelected((was) => {
      const next = new Set(was)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
    setSelecting(true)
  }
  const stop = () => {
    setSelecting(false)
    setSelected(new Set())
  }
  return { selecting, setSelecting, selected, setSelected, toggle, stop }
}

type HeaderProps = { selection: ReturnType<typeof useSelection>; shown: ReviewQueueItem[]; any: boolean; busy: boolean; onRemove: () => void }

// QueueHeader is the page's header: Select, or while selecting, what is
// picked and what to do with it.
function QueueHeader({ selection, shown, any, busy, onRemove }: HeaderProps) {
  const { selecting, selected, setSelected, setSelecting, stop } = selection
  const allSelected = shown.length > 0 && shown.every((item) => selected.has(reviewQueueKey(item)))
  const actions = selecting
    ? <>
      <span className="text-sm tabular-nums text-lw-text-2">{selected.size} selected</span>
      <Button variant="ghost" size="sm" onClick={() => setSelected(allSelected ? new Set() : new Set(shown.map(reviewQueueKey)))}>{allSelected ? "Select none" : "Select all"}</Button>
      <Button variant="outline" size="sm" onClick={stop}>Cancel</Button>
      <Button variant="danger-outline" size="sm" disabled={selected.size === 0 || busy} onClick={onRemove}><Trash2 aria-hidden size={14} /> <span className="max-sm:hidden">Remove from the queue</span><span className="sm:hidden">Remove</span></Button>
    </>
    : any ? <Button variant="outline" size="sm" onClick={() => setSelecting(true)}>Select</Button> : null
  return <PageHeader title="Review" actions={actions} />
}

// QueueStatus is what the queue says above its rows: loading, what failed,
// how the queue stands, or that nothing waits.
function QueueStatus({ loaded, loading, errors, groups }: { loaded: boolean; loading: boolean; errors: (string | null | undefined | false)[]; groups: QueueGroups }) {
  const active = groups.needs.length + groups.waiting.length + groups.nothing.length
  return <>
    {loading && !loaded && <LoadingState label="Loading the queue" />}
    {errors.filter(Boolean).map((message) => <InlineNotice key={message as string} variant="error" className="mb-3">{message}</InlineNotice>)}
    {active > 0 && <BriefLegend className="mb-5 px-1" parts={[
      { count: groups.needs.length, label: "need you", tone: "bg-lw-needs" },
      { count: groups.waiting.length, label: "waiting on the agent", tone: "bg-lw-live" },
      { count: groups.nothing.length, label: "ready to complete", tone: "bg-lw-done" },
    ]} />}
    {loaded && active === 0 && (
      <EmptyState icon={CheckCircle2} title="Nothing to review"
        fact="Guided tours and review briefs arrive here when they need you."
        action={<Button asChild variant="outline" size="sm"><Link to="/shipping">Open Shipping</Link></Button>} />
    )}
  </>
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
  const selection = useSelection(items)
  const [focused, setFocused] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const toast = useUndoToast()
  const actions = useQueueActions({ baseUrl, refresh, show: toast.show })
  const listRef = useRef<HTMLDivElement>(null)
  const plan = removalPlan(items.filter((item) => selection.selected.has(reviewQueueKey(item))))
  const current = focused && shown.some((item) => reviewQueueKey(item) === focused) ? focused : null

  // Completed or removed from the brief page: say so here, with Undo, once
  // for that navigation (LEG-797). The router clears the state in a
  // transition, which the toast's render can keep from committing, so
  // the effect must not show it again whatever else changes meanwhile.
  const left = (location.state as { left?: { loopId: string; label: string } } | null)?.left
  const { show } = toast
  const { restore } = actions
  const handledLeft = useRef<string | null>(null)
  useEffect(() => {
    if (!left || handledLeft.current === location.key) return
    handledLeft.current = location.key
    show(`${left.label} left your queue. Its loop goes on.`, () => void restore([left.loopId]))
    navigate(location.pathname, { replace: true, state: null })
  }, [left, show, restore, navigate, location.pathname, location.key])

  useWindowKeys((key) => {
    const at = shown.findIndex((item) => reviewQueueKey(item) === current)
    if ((key === "j" || key === "k") && shown.length > 0) {
      const next = reviewQueueKey(shown[Math.min(shown.length - 1, Math.max(0, at < 0 ? 0 : at + (key === "j" ? 1 : -1)))])
      setFocused(next)
      const row = [...(listRef.current?.querySelectorAll<HTMLElement>("[data-queue-row]") ?? [])].find((el) => el.dataset.queueRow === next)
      row?.scrollIntoView?.({ block: "nearest" })
      row?.querySelector<HTMLElement>("a")?.focus({ preventScroll: true })
      return true
    }
    if (key === "x" && at >= 0) selection.toggle(reviewQueueKey(shown[at]))
    else if (key === "Escape" && selection.selecting) selection.stop()
    else return false
    return true
  })

  async function removeSelected() {
    const ok = await actions.remove(plan)
    setConfirming(false)
    if (ok) selection.stop()
  }

  const row = (group: QueueGroup) => (item: ReviewQueueItem) => {
    const key = reviewQueueKey(item)
    return <QueueRow key={key} item={item} group={group} focused={current === key} selected={selection.selected.has(key)} selecting={selection.selecting} busy={actions.busy}
      onToggle={() => { actions.setError(null); selection.toggle(key) }} onFocus={() => setFocused(key)} onComplete={() => void actions.complete(item)} />
  }

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
      <QueueHeader selection={selection} shown={shown} any={items.length > 0} busy={actions.busy} onRemove={() => setConfirming(true)} />
      <div ref={listRef} className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex min-h-full max-w-[1080px] flex-col px-3 py-4 md:px-6 md:py-5">
          <QueueStatus loaded={Boolean(data)} loading={loading} errors={[error && `Could not load the queue: ${error}`, actions.error]} groups={groups} />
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
            <p className="mt-5 hidden flex-wrap items-center gap-x-4 gap-y-1 text-xs text-lw-text-2 md:flex">
              <span className="inline-flex items-center gap-1"><Kbd>J</Kbd><Kbd>K</Kbd> move</span>
              <span className="inline-flex items-center gap-1"><Kbd>Enter</Kbd> open</span>
              <span className="inline-flex items-center gap-1"><Kbd>X</Kbd> select</span>
            </p>
          )}
        </div>
      </div>
      <RemoveDialog open={confirming} plan={plan} busy={actions.busy} onCancel={() => setConfirming(false)} onConfirm={() => void removeSelected()} />
      {toast.element}
    </div>
  )
}
