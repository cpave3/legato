import { ArrowLeft, PanelRight } from "lucide-react"
import { Link } from "react-router-dom"
import type { PlanView } from "../../lib/plan"
import { GoToAgentButton } from "../GoToAgentButton"
import { Button } from "../ui/Button"
import { KindChip, StatusChip } from "./DocumentChips"
import { RevisionControls } from "./PlanRevisions"
import type { PlanFeedback } from "./usePlanFeedback"
import type { RevisionParam } from "./useRevisionParams"

// The verdict bar (DESIGN.md § Components): Reject, Request changes, Approve.
const verdictSize = "min-h-11 md:min-h-9"

// ProposedVerdicts are the verdicts on a proposed plan's latest revision.
// Approve waits for every required choice.
function ProposedVerdicts({ feedback, unanswered }: { feedback: PlanFeedback; unanswered: number }) {
  const { busy, verdict } = feedback
  return <>
    <Button variant="danger-outline" size="sm" disabled={busy} onClick={() => void verdict("reject")} className={verdictSize}>Reject</Button>
    <Button variant="outline" size="sm" disabled={busy} onClick={() => void verdict("request-changes")} className={verdictSize}>Request changes</Button>
    <Button variant="primary" size="sm" title={unanswered ? "Answer required choices first" : "Approve plan"} disabled={busy || unanswered > 0} onClick={() => void verdict("approve", { cleanup_after_implementation: feedback.cleanupAfterImplementation })} className={verdictSize}>Approve</Button>
    <label className="flex min-h-11 basis-full items-center gap-2 text-xs text-lw-text-2 md:min-h-6 md:justify-end" title="Remove the editable plan bundle after successful implementation; collaboration history is retained"><input type="checkbox" checked={feedback.cleanupAfterImplementation} disabled={busy} onChange={event => feedback.setCleanupAfterImplementation(event.target.checked)} className="accent-lw-accent"/>Clean up plan files after implementation</label>
  </>
}

function Verdicts({ view, viewingLatest, feedback, unanswered }: { view: PlanView; viewingLatest: boolean; feedback: PlanFeedback; unanswered: number }) {
  switch (view.plan.status) {
    case "proposed": return viewingLatest ? <ProposedVerdicts feedback={feedback} unanswered={unanswered}/> : null
    case "rejected": return <Button size="sm" onClick={() => void feedback.verdict("reopen")} className={verdictSize}>Reopen</Button>
    default: return null
  }
}

// PlanHeader is the plan's title, the revision read, and what can be done
// with it. The title is the page's one h1.
export function PlanHeader({ view, compareWith, viewingLatest, unanswered, feedback, onRevision, onOpenFeedback }: {
  view: PlanView
  compareWith?: number
  viewingLatest: boolean
  unanswered: number
  feedback: PlanFeedback
  onRevision: (name: RevisionParam, value?: number) => void
  onOpenFeedback: () => void
}) {
  const { plan } = view
  return <header data-plan-header className="flex shrink-0 flex-wrap items-start justify-between gap-x-4 gap-y-3 border-b border-lw-line bg-lw-ground px-4 py-3 sm:px-6 sm:py-4">
    <div className="min-w-0">
      <Link to="/plans" className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-link hover:underline"><ArrowLeft size={14} aria-hidden="true"/>Plans</Link>
      <h1 className="m-0 mt-1 break-words text-xl font-semibold leading-7">{plan.title}</h1>
      <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
        <span className="font-lw-mono">{plan.task_id}</span>
        {plan.kind && plan.kind !== "plan" && <span data-plan-kind><KindChip kind={plan.kind}/></span>}
        <StatusChip status={plan.status}/>
        <RevisionControls latest={plan.latest_revision} shown={view.revision.revision} compareWith={compareWith} onChange={onRevision}/>
      </div>
    </div>
    <div data-plan-actions className="flex w-full flex-wrap items-center gap-2 md:w-auto md:max-w-[36rem] md:justify-end">
      <Button variant="outline" size="sm" onClick={onOpenFeedback} className="min-h-11 lg:hidden"><PanelRight size={14} aria-hidden="true"/>Feedback</Button>
      <GoToAgentButton taskId={plan.task_id} />
      <Verdicts view={view} viewingLatest={viewingLatest} feedback={feedback} unanswered={unanswered}/>
    </div>
  </header>
}
