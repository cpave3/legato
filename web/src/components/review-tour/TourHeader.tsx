import { ArrowLeft, List, MessageSquare, RefreshCw } from "lucide-react"
import { Link } from "react-router-dom"
import { completeReview, syncReviewTour, type ReviewTourView } from "../../lib/review"
import { GoToAgentButton } from "../GoToAgentButton"
import { Button } from "../ui/Button"
import type { TourActions } from "./useTourActions"
import type { TourView } from "./useTourLayout"

type HeaderProps = {
  data: ReviewTourView
  actions: TourActions
  progress: { reviewed: number; reviewable: number }
  onSteps: () => void
  onNotes: () => void
  onRegenerate: () => void
  onDelete: () => void
}

// TourHeader names the tour and holds what is done to the whole of it.
export function TourHeader({ data, actions, progress, onSteps, onNotes, onRegenerate, onDelete }: HeaderProps) {
  const { baseUrl, tourId, busy } = actions
  return <header className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 px-3 py-2 md:px-5 md:py-3">
    <div className="min-w-0">
      <div className="flex items-center gap-2 text-xs text-zinc-500">
        <Link to="/review" className="flex items-center gap-1 hover:text-zinc-200"><ArrowLeft size={13} /> Queue</Link>
        <span>·</span><span className="font-mono">{tourId}</span>
      </div>
      <h1 className="mt-1 truncate text-lg font-semibold">{data.tour.name || data.tour.summary || tourId}</h1>
    </div>
    <div data-review-actions className="flex w-full flex-wrap items-center gap-2 md:w-auto md:flex-nowrap md:gap-3">
      <GoToAgentButton taskId={data.tour.task_id} />
      <Button variant="outline" size="sm" disabled={busy} onClick={() => void actions.run(() => syncReviewTour(baseUrl, tourId))} title="Reconcile this review with its Git repository">
        <RefreshCw size={13} /> Sync changes
      </Button>
      <Button variant="outline" size="sm" onClick={onSteps} className="min-h-11 lg:hidden"><List size={15}/> Steps</Button>
      <Button variant="outline" size="sm" onClick={onNotes} className="min-h-11 lg:hidden"><MessageSquare size={15}/> Notes</Button>
      <span className="text-xs text-zinc-400">{progress.reviewed}/{progress.reviewable} reviewed</span>
      <Button variant="warning" size="sm" disabled={busy} onClick={onRegenerate} className="hidden sm:inline-flex">
        <RefreshCw size={13} /> Regenerate review
      </Button>
      <Button variant="destructive" size="sm" disabled={busy} onClick={onDelete} className="hidden md:inline-flex">
        Delete review
      </Button>
      <Button size="sm" disabled={busy || progress.reviewable === 0} onClick={() => void actions.leave(() => completeReview(baseUrl, tourId))} className="min-h-11 md:min-h-9">
        Complete review
      </Button>
    </div>
  </header>
}

// TourViewNav switches between the brief, the diff and the handoff.
export function TourViewNav({ data, view, onShow }: { data: ReviewTourView; view: TourView; onShow: (view: TourView) => void }) {
  return <nav aria-label="Review view" className="flex gap-2 border-b border-zinc-800 p-2">
    {data.brief && <Button size="sm" variant="outline" aria-pressed={view === "brief"} onClick={() => onShow("brief")}>
      Brief{data.brief.count > 0 ? ` (${data.brief.count})` : ""}
    </Button>}
    <Button size="sm" variant="outline" aria-pressed={view === "diff"} onClick={() => onShow("diff")}>{data.brief ? "Remaining changes" : "Diff review"}</Button>
    <Button size="sm" variant="outline" aria-pressed={view === "handoff"} onClick={() => onShow("handoff")}>Handoff</Button>
  </nav>
}
