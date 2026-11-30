import { useEffect, useMemo, useRef, useState } from "react"
import { useModalLayer } from "../components/ui/useModalLayer"
import { ArrowRight, CheckCircle2, ClipboardList, RefreshCw, Trash2 } from "lucide-react"
import { Link } from "react-router-dom"
import { useReviewQueue } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { bulkDeleteReviews, bulkRemoveReviewBriefs, reviewQueueHref, reviewQueueKey, type ReviewQueueItem } from "../lib/review"
import { LoadingState } from "../components/ui/LoadingState"

function formatRelativeTime(iso: string): string {
  const date = new Date(iso)
  const now = new Date()
  const diffMs = now.getTime() - date.getTime()
  const diffMins = Math.floor(diffMs / 60000)
  if (diffMins < 1) return "just now"
  if (diffMins < 60) return `${diffMins}m ago`
  const diffHours = Math.floor(diffMins / 60)
  if (diffHours < 24) return `${diffHours}h ago`
  const day = date.getDate().toString().padStart(2, "0")
  const month = (date.getMonth() + 1).toString().padStart(2, "0")
  const year = date.getFullYear()
  return `${day}/${month}/${year}`
}

function formatAbsoluteTime(iso: string): string {
  const date = new Date(iso)
  return date.toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  })
}

function reviewLabel(item: ReviewQueueItem): string {
  return item.name || item.title
}

// What a brief asks of you, beside its entry: how many of its items need
// you, or that nothing does.
function BriefBadge({ item }: { item: ReviewQueueItem }) {
  const count = item.brief_count ?? 0
  if (count > 0) return <span className="text-xs font-medium text-amber-300">{count === 1 ? "1 thing needs you" : `${count} things need you`}</span>
  return <span className="text-xs text-emerald-400">Nothing needs you</span>
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

export function ReviewQueuePage() {
  const { baseUrl } = useServer()
  const [showCapturing, setShowCapturing] = useState(false)
  const { data, loading, error, refresh } = useReviewQueue(showCapturing)
  const items = useMemo(() => data ?? [], [data])
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [confirming, setConfirming] = useState(false)
  const [removing, setRemoving] = useState(false)
  const [removeError, setRemoveError] = useState<string | null>(null)
  const confirmRef = useRef<HTMLDivElement>(null)
  useModalLayer({ open: confirming, onClose: () => setConfirming(false), containerRef: confirmRef, dismissible: !removing })
  const selectedItems = items.filter((item) => selected.has(reviewQueueKey(item)))
  const allSelected = items.length > 0 && selectedItems.length === items.length

  useEffect(() => {
    const visible = new Set(items.map(reviewQueueKey))
    setSelected((current) => {
      const next = new Set([...current].filter((id) => visible.has(id)))
      return next.size === current.size ? current : next
    })
  }, [items])

  function toggleReview(tourId: string) {
    setRemoveError(null)
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(tourId)) next.delete(tourId)
      else next.add(tourId)
      return next
    })
  }

  function toggleAll() {
    setRemoveError(null)
    setSelected(allSelected ? new Set() : new Set(items.map(reviewQueueKey)))
  }

  async function removeSelected() {
    setRemoving(true)
    setRemoveError(null)
    try {
      const tours = selectedItems.filter((item) => item.kind !== "brief").map((item) => item.tour_id)
      const loops = selectedItems.filter((item) => item.kind === "brief").map((item) => item.loop_id ?? "")
      if (tours.length > 0) await bulkDeleteReviews(baseUrl, tours)
      const held = loops.length > 0 ? loops.length - await bulkRemoveReviewBriefs(baseUrl, loops) : 0
      if (held > 0) setRemoveError(`${held} ${held === 1 ? "brief stays: its review loop waits" : "briefs stay: their review loops wait"} on items you have not acknowledged or flagged.`)
      setSelected(new Set())
      setConfirming(false)
      await refresh()
    } catch (cause) {
      setRemoveError(errorMessage(cause))
      setConfirming(false)
    } finally {
      setRemoving(false)
    }
  }

  const selectedCount = selectedItems.length
  const reviewNoun = selectedCount === 1 ? "review" : "reviews"
  const selectedBriefs = selectedItems.filter((item) => item.kind === "brief").length

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[var(--theme-canvas,#0a0a0f)] text-zinc-200">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-zinc-800 px-4 py-3 md:px-6 md:py-4">
        <h1 className="text-lg font-semibold">Review queue</h1>
        <div className="flex items-center gap-3">
          <label className="flex min-h-10 cursor-pointer items-center gap-2 text-xs text-zinc-400">
            <input type="checkbox" checked={showCapturing} onChange={(event) => {
              setShowCapturing(event.target.checked)
              setSelected(new Set())
              setConfirming(false)
            }} className="size-4 accent-indigo-500" />
            Show incomplete captures
          </label>
          <button aria-label="Refresh review queue" onClick={() => void refresh()} className="flex size-11 shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-900 hover:text-zinc-200" title="Refresh review queue">
            <RefreshCw size={16} />
          </button>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto p-3 md:p-6">
        {loading && !data && <LoadingState label="Loading the review queue…" />}
        {error && <div role="alert" className="rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{error}</div>}
        {removeError && <div role="alert" className="mx-auto mb-3 max-w-4xl rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{removeError}</div>}
        {data?.length === 0 && (
          <div className="flex flex-col items-center gap-2 py-20 text-zinc-500">
            <CheckCircle2 size={28} />
            <p className="text-sm">Nothing needs review.</p>
          </div>
        )}
        {items.length > 0 && (
          <div className="mx-auto mb-3 flex max-w-4xl flex-wrap items-center justify-between gap-3 rounded border border-zinc-800 bg-zinc-950 px-3 py-2">
            <label className="flex min-h-10 cursor-pointer items-center gap-3 text-sm text-zinc-300">
              <input type="checkbox" aria-label="Select all reviews" checked={allSelected} onChange={toggleAll} className="size-4 accent-indigo-500" />
              <span>{selectedCount > 0 ? `${selectedCount} selected` : "Select all"}</span>
            </label>
            <button
              type="button"
              disabled={selectedCount === 0 || removing}
              onClick={() => setConfirming(true)}
              className="flex min-h-10 items-center gap-2 rounded bg-red-600 px-3 text-sm font-medium text-[var(--theme-canvas,#fff)] disabled:cursor-not-allowed disabled:opacity-40"
            >
              <Trash2 size={15} /> Remove selected
            </button>
          </div>
        )}
        <div className="mx-auto grid max-w-4xl gap-3">
          {items.map((item) => {
            const key = reviewQueueKey(item)
            const brief = item.kind === "brief"
            return (
            <article key={key} className={`flex items-start gap-3 rounded border bg-zinc-950 p-3 transition-colors ${selected.has(key) ? "border-indigo-600" : "border-zinc-800"}`}>
              <input
                type="checkbox"
                aria-label={`Select ${reviewLabel(item)}`}
                checked={selected.has(key)}
                onChange={() => toggleReview(key)}
                className="mt-1 size-4 shrink-0 accent-indigo-500"
              />
              <Link to={reviewQueueHref(item)} className="group min-w-0 flex-1 rounded p-1 transition-colors hover:bg-zinc-900">
                <div className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:gap-4">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span className="font-mono text-xs text-zinc-500">{item.task_id}</span>
                      {brief ? (
                        <span className="flex items-center gap-1 rounded bg-sky-950 px-1.5 py-0.5 text-[10px] uppercase text-sky-300">
                          <ClipboardList size={11} /> Review brief
                        </span>
                      ) : (
                        <span className={`rounded px-1.5 py-0.5 text-[10px] uppercase ${item.status === "capturing" ? "bg-violet-950 text-violet-300" : "bg-zinc-800 text-zinc-400"}`}>
                          {item.status === "capturing" ? "Incomplete — not marked ready" : item.status}
                        </span>
                      )}
                      {brief && item.loop_state && item.loop_state !== "open" && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-400">loop {item.loop_state}</span>}
                    </div>
                    <h2 className="mt-1 font-semibold text-zinc-100">{reviewLabel(item)}</h2>
                    {item.summary && <p className="mt-2 text-sm text-zinc-400">{item.summary}</p>}
                    <time dateTime={item.activity_at} title={formatAbsoluteTime(item.activity_at)} className="mt-1 block text-xs text-zinc-500">
                      {formatRelativeTime(item.activity_at)}
                    </time>
                  </div>
                  <div className="flex shrink-0 flex-col items-end gap-1 sm:flex-row sm:items-center sm:gap-3">
                    {brief ? <BriefBadge item={item} /> : (
                      <span className={item.unreviewed > 0 ? "text-xs font-medium text-amber-300" : "text-xs text-emerald-400"}>
                        {item.unreviewed > 0 ? `${item.unreviewed} unreviewed` : "All steps reviewed"}
                      </span>
                    )}
                    {!brief && item.brief_id && <span className="text-xs text-sky-300">Brief: <BriefBadge item={item} /></span>}
                    <ArrowRight size={16} className="text-zinc-600 group-hover:text-indigo-300" />
                  </div>
                </div>
              </Link>
            </article>
            )
          })}
        </div>
      </div>

      {confirming && (
        <div className="fixed inset-0 z-50 flex items-end bg-[var(--theme-canvas,#000)]/70 p-2 sm:items-center sm:justify-center">
          <div ref={confirmRef} tabIndex={-1} role="dialog" aria-modal="true" aria-labelledby="bulk-remove-title" className="w-full rounded-xl border border-zinc-700 bg-zinc-900 p-5 shadow-xl sm:max-w-md">
            <h2 id="bulk-remove-title" className="text-lg font-semibold">Remove {selectedCount} {reviewNoun}?</h2>
            <p className="mt-3 text-sm text-zinc-300">
              {selectedBriefs < selectedCount && "The selected review packets and their comments will be permanently removed. Tasks and code will remain. "}
              {selectedBriefs > 0 && "Selected review briefs only leave the queue: the briefs and their review loops stay, and a later brief comes back. A brief its loop waits on stays until you work through it."}
            </p>
            <div className="mt-5 flex gap-2">
              <button type="button" onClick={() => setConfirming(false)} disabled={removing} className="min-h-11 flex-1 rounded border border-zinc-700 text-sm">Cancel</button>
              <button type="button" onClick={() => void removeSelected()} disabled={removing} className="min-h-11 flex-1 rounded bg-red-600 text-sm font-medium text-[var(--theme-canvas,#fff)] disabled:opacity-60">
                {removing ? "Removing…" : `Remove ${selectedCount} ${reviewNoun}`}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
