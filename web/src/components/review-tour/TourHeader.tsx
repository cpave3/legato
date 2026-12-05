import { ArrowLeft, Check, List, MessageSquare, RefreshCw, RotateCcw, Trash2 } from "lucide-react"
import { Link } from "react-router-dom"
import { completeReview, syncReviewTour, type ReviewTourView } from "../../lib/review"
import { GoToAgentButton } from "../GoToAgentButton"
import { PageHeader } from "../shell/PageHeader"
import { Button } from "../ui/Button"
import type { TourActions } from "./useTourActions"
import type { TourView } from "./useTourLayout"

type HeaderProps = {
  data: ReviewTourView
  actions: TourActions
  progress: { reviewed: number; reviewable: number }
  view: TourView
  onShow: (view: TourView) => void
  onSteps: () => void
  onNotes: () => void
  onRegenerate: () => void
  onDelete: () => void
}

// TourHeader is the page's header: the title the rail gives the page, what
// is done to the whole tour at the right, and under it the tour's name and
// its views.
export function TourHeader({ data, actions, progress, view, onShow, onSteps, onNotes, onRegenerate, onDelete }: HeaderProps) {
  const { baseUrl, tourId, busy } = actions
  const buttons = <div data-review-actions className="flex flex-wrap items-center gap-2">
    <span className="text-xs tabular-nums text-lw-text-2">{progress.reviewed}/{progress.reviewable} reviewed</span>
    <GoToAgentButton taskId={data.tour.task_id} />
    <Button variant="outline" size="sm" disabled={busy} onClick={() => void actions.run(() => syncReviewTour(baseUrl, tourId))} title="Reconcile this review with its Git repository">
      <RefreshCw aria-hidden size={14} /> Sync changes
    </Button>
    <Button variant="outline" size="sm" onClick={onSteps} className="min-h-11 lg:hidden"><List aria-hidden size={14} /> Steps</Button>
    <Button variant="outline" size="sm" onClick={onNotes} className="min-h-11 lg:hidden"><MessageSquare aria-hidden size={14} /> Notes</Button>
    <Button variant="outline" size="sm" disabled={busy} onClick={onRegenerate} className="hidden sm:inline-flex">
      <RotateCcw aria-hidden size={14} /> Regenerate review
    </Button>
    <Button variant="danger-outline" size="sm" disabled={busy} onClick={onDelete} className="hidden md:inline-flex">
      <Trash2 aria-hidden size={14} /> Delete review
    </Button>
    <Button size="sm" disabled={busy || progress.reviewable === 0} onClick={() => void actions.leave(() => completeReview(baseUrl, tourId))} className="min-h-11 md:min-h-9">
      <Check aria-hidden size={14} /> Complete review
    </Button>
  </div>
  // The Brief view is a document on the list column; the other views are
  // workspaces that use the whole window (DESIGN.md § Page archetypes).
  return <PageHeader title="Review" width={view === "brief" ? "list" : "full"} actions={buttons} tabs={<>
    <div className="min-w-0">
      <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-xs text-lw-text-2">
        <Link to="/review" className="inline-flex items-center gap-1 hover:text-lw-text"><ArrowLeft aria-hidden size={14} /> All reviews</Link>
        <span aria-hidden>/</span><span className="truncate font-lw-mono">{tourId}</span>
      </nav>
      <h2 className="mt-1 truncate text-base font-semibold text-lw-text">{data.tour.name || data.tour.summary || tourId}</h2>
    </div>
    <TourViewNav data={data} view={view} onShow={onShow} />
  </>} />
}

// TourViewNav switches between the brief, the diff and the handoff.
function TourViewNav({ data, view, onShow }: { data: ReviewTourView; view: TourView; onShow: (view: TourView) => void }) {
  const pressed = "aria-pressed:border-lw-accent aria-pressed:bg-lw-selected"
  return <nav aria-label="Review view" className="mt-3 flex flex-wrap gap-2 pb-3">
    {data.brief && <Button size="sm" variant="outline" className={pressed} aria-pressed={view === "brief"} onClick={() => onShow("brief")}>
      Brief{data.brief.count > 0 ? ` (${data.brief.count})` : ""}
    </Button>}
    <Button size="sm" variant="outline" className={pressed} aria-pressed={view === "diff"} onClick={() => onShow("diff")}>{data.brief ? "Remaining changes" : "Diff review"}</Button>
    <Button size="sm" variant="outline" className={pressed} aria-pressed={view === "handoff"} onClick={() => onShow("handoff")}>Handoff</Button>
  </nav>
}
