import { useState } from "react"
import { ArrowLeft, Check, ExternalLink, Loader2, Trash2 } from "lucide-react"
import { Link, useNavigate, useParams } from "react-router-dom"
import { DiffView } from "../components/DiffView"
import { ReviewBriefPanel } from "../components/ReviewBriefPanel"
import { Button } from "../components/ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../components/ui/Dialog"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewBriefDiff, useReviewBriefEntry } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { bulkRemoveReviewBriefs, completeReviewBrief, type ReviewBriefLayerDiff } from "../lib/review"

// A review loop's brief opened from the review queue (sn1xq0e4): with
// agents.reviews off there is no tour, so the brief is the review. It
// opens on the Brief (acknowledge, ask, flag, post, export); Remaining
// changes is the loop's pull requests at the heads the brief was written
// for. Complete or Remove takes it out of the queue; the brief stays.

function shortSHA(sha?: string): string {
  return sha ? sha.slice(0, 12) : ""
}

function LayerChanges({ layer }: { layer: ReviewBriefLayerDiff }) {
  return (
    <section aria-label={`PR #${layer.pr} changes`} className="space-y-2">
      <h3 className="text-sm font-semibold text-zinc-100">
        PR #{layer.pr}{layer.title ? ` · ${layer.title}` : ""}
        {layer.head && <span className="ml-2 font-mono text-[11px] font-normal text-zinc-500">{shortSHA(layer.head)}</span>}
      </h3>
      {layer.error ? (
        <InlineNotice variant="warning" className="text-xs">{layer.error}</InlineNotice>
      ) : layer.files.length === 0 ? (
        <p className="text-xs text-zinc-500">No changes.</p>
      ) : (
        <DiffView files={layer.files} />
      )}
    </section>
  )
}

export function ReviewBriefPage() {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const { loopId = "" } = useParams()
  const decodedLoopId = decodeURIComponent(loopId)
  const { data, loading, error, refresh } = useReviewBriefEntry(decodedLoopId)
  const [view, setView] = useState<"brief" | "diff">("brief")
  const diff = useReviewBriefDiff(decodedLoopId, data?.brief.id ?? "", view === "diff")
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [confirmingRemove, setConfirmingRemove] = useState(false)
  // The brief the operator is asked about and how many of its items were
  // open then: a newer one may arrive meanwhile, and is unseen.
  const [confirmingComplete, setConfirmingComplete] = useState<{ briefId: string; count: number } | null>(null)

  async function leaveQueue(run: () => Promise<unknown>) {
    setBusy(true)
    setActionError(null)
    try {
      await run()
      navigate("/review")
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause))
      setConfirmingRemove(false)
      setConfirmingComplete(null)
      setBusy(false)
      void refresh()
    }
  }

  const complete = (acknowledgeOpen: string) => leaveQueue(() => completeReviewBrief(baseUrl, decodedLoopId, acknowledgeOpen))
  const remove = () => leaveQueue(async () => {
    if (await bulkRemoveReviewBriefs(baseUrl, [decodedLoopId]) === 0) {
      throw new Error("The review loop waits on this brief's items: acknowledge or flag each one, or complete the brief.")
    }
  })

  if (loading && !data) return <LoadingState label="Loading the review brief…" />
  if (error && !data) return <div role="alert" className="m-6 rounded border border-red-900 bg-red-950/40 p-3 text-red-300">{error}</div>
  if (!data) return null

  const count = data.brief.state === "ready" ? data.brief.items.filter((item) => item.change !== "resolved" && item.outcome !== "acknowledged" && item.outcome !== "flagged").length : 0

  return (
    <div className="flex h-full min-h-0 flex-col bg-[var(--theme-canvas,#0a0a0f)] text-zinc-200">
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 px-3 py-2 md:px-5 md:py-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-500">
            <Link to="/review" className="flex items-center gap-1 hover:text-zinc-200"><ArrowLeft size={13} /> Queue</Link>
            {data.task_id && <span className="font-mono">{data.task_id}</span>}
            <span className="rounded bg-sky-950 px-1.5 py-0.5 text-[10px] uppercase text-sky-300">Review brief</span>
            {data.loop_state !== "open" && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-400">loop {data.loop_state}</span>}
            {data.queue_done && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-400">out of the queue</span>}
          </div>
          <h1 className="mt-1 truncate text-base font-semibold text-zinc-100">{data.title}</h1>
          <p className="text-xs text-zinc-400">
            {data.summary}
            {data.prs.map((pr) => pr.url ? (
              <a key={pr.number} href={pr.url} target="_blank" rel="noreferrer" className="ml-2 inline-flex items-center gap-0.5 text-sky-400 hover:underline">#{pr.number}<ExternalLink size={11} /></a>
            ) : <span key={pr.number} className="ml-2">#{pr.number}</span>)}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" disabled={busy || data.queue_done} onClick={() => setConfirmingRemove(true)}>
            <Trash2 size={13} /> Remove
          </Button>
          <Button size="sm" disabled={busy || data.queue_done} onClick={() => count > 0 ? setConfirmingComplete({ briefId: data.brief.id, count }) : void complete("")}>
            {busy ? <Loader2 size={13} className="animate-spin" /> : <Check size={13} />} Complete
          </Button>
        </div>
      </header>

      <nav aria-label="Review view" className="flex gap-2 border-b border-zinc-800 p-2">
        <Button size="sm" variant="outline" aria-pressed={view === "brief"} onClick={() => setView("brief")}>Brief{count > 0 ? ` (${count})` : ""}</Button>
        <Button size="sm" variant="outline" aria-pressed={view === "diff"} onClick={() => setView("diff")}>Remaining changes</Button>
      </nav>

      {actionError && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">{actionError}</InlineNotice>}
      {data.tour_id && (
        <InlineNotice variant="info" className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">
          The task's review tour carries this brief. <Link to={`/review/${encodeURIComponent(data.tour_id)}#brief`} className="text-sky-400 hover:underline">Open the tour</Link>
        </InlineNotice>
      )}

      <Dialog open={confirmingRemove} onClose={() => setConfirmingRemove(false)} dismissible={!busy}>
        <DialogPanel className="max-w-sm">
          <DialogHeader><DialogTitle>Remove the brief from the queue</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
          <DialogBody className="text-sm text-zinc-400">The brief and its review loop stay, and a later brief comes back to the queue. A brief the loop waits on stays until you work through it.</DialogBody>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirmingRemove(false)}>Cancel</Button>
            <Button variant="destructive" size="sm" disabled={busy} onClick={() => void remove()}>Remove</Button>
          </DialogFooter>
        </DialogPanel>
      </Dialog>

      {confirmingComplete && <Dialog open onClose={() => setConfirmingComplete(null)} dismissible={!busy}>
        <DialogPanel className="max-w-sm">
          <DialogHeader><DialogTitle>Complete the brief</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
          <DialogBody className="text-sm text-zinc-400">{`Acknowledge the ${confirmingComplete.count} open ${confirmingComplete.count === 1 ? "item" : "items"} and complete?`}</DialogBody>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirmingComplete(null)}>Cancel</Button>
            <Button size="sm" disabled={busy} onClick={() => void complete(confirmingComplete.briefId)}>Acknowledge and complete</Button>
          </DialogFooter>
        </DialogPanel>
      </Dialog>}

      {view === "brief" && <div className="min-h-0 flex-1 overflow-y-auto">
        <ReviewBriefPanel baseUrl={baseUrl} brief={data.brief} onChanged={() => void refresh()} />
      </div>}
      {view === "diff" && <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-3 md:p-5">
        {diff.loading && !diff.data && <div className="flex justify-center py-10 text-zinc-600"><Loader2 className="animate-spin" size={20} /></div>}
        {diff.error && <InlineNotice variant="warning" className="text-xs">{diff.error}</InlineNotice>}
        {diff.data?.map((layer) => <LayerChanges key={layer.pr} layer={layer} />)}
      </div>}
    </div>
  )
}
