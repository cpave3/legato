import { ArrowLeft, PanelRight } from "lucide-react"
import { Link } from "react-router-dom"
import type { PlanView } from "../../lib/plan"
import { GoToAgentButton } from "../GoToAgentButton"
import { Button } from "../ui/Button"
import { RevisionControls } from "./PlanRevisions"
import type { PlanFeedback } from "./usePlanFeedback"
import type { RevisionParam } from "./useRevisionParams"

function PlanTitle({ title, kind }: { title: string; kind?: string }) {
  return <h1 className="mt-1 text-lg font-semibold">{title}{kind && kind !== "plan" && <span data-plan-kind className="ml-2 rounded bg-zinc-800 px-1.5 py-0.5 align-middle text-[10px] font-semibold uppercase tracking-wide text-zinc-300">{kind}</span>}</h1>
}

// ProposedVerdicts are the verdicts on a proposed plan's latest revision.
// Approve waits for every required choice.
function ProposedVerdicts({ feedback, unanswered }: { feedback: PlanFeedback; unanswered: number }) {
  const { busy, verdict } = feedback
  return <>
    <label className="mr-2 flex min-h-11 w-full items-center gap-2 text-xs text-zinc-400 md:w-auto md:max-w-52" title="Remove the editable plan bundle after successful implementation; collaboration history is retained"><input type="checkbox" checked={feedback.cleanupAfterImplementation} disabled={busy} onChange={event => feedback.setCleanupAfterImplementation(event.target.checked)} className="accent-indigo-500"/>Clean up plan files after implementation</label>
    <Button variant="destructive" size="sm" disabled={busy} onClick={() => void verdict("reject")} className="min-h-11 md:min-h-9">Reject</Button>
    <Button variant="warning" size="sm" disabled={busy} onClick={() => void verdict("request-changes")} className="min-h-11 md:min-h-9">Request changes</Button>
    <Button variant="success" size="sm" title={unanswered ? "Answer required choices first" : "Approve plan"} disabled={busy || unanswered > 0} onClick={() => void verdict("approve", { cleanup_after_implementation: feedback.cleanupAfterImplementation })} className="min-h-11 md:min-h-9">Approve</Button>
  </>
}

function Verdicts({ view, viewingLatest, feedback, unanswered }: { view: PlanView; viewingLatest: boolean; feedback: PlanFeedback; unanswered: number }) {
  switch (view.plan.status) {
    case "proposed": return viewingLatest ? <ProposedVerdicts feedback={feedback} unanswered={unanswered}/> : null
    case "rejected": return <Button size="sm" onClick={() => void feedback.verdict("reopen")}>Reopen</Button>
    default: return null
  }
}

// PlanHeader is the plan's title, the revision read, and what can be done
// with it.
export function PlanHeader({ view, compareWith, viewingLatest, unanswered, feedback, onRevision, onOpenFeedback }: {
  view: PlanView
  compareWith?: number
  viewingLatest: boolean
  unanswered: number
  feedback: PlanFeedback
  onRevision: (name: RevisionParam, value?: number) => void
  onOpenFeedback: () => void
}) {
  return <header data-plan-header className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 px-3 py-2 md:px-5 md:py-3">
    <div><Link to="/plans" className="flex items-center gap-1 text-xs text-zinc-500"><ArrowLeft size={13}/> Plan queue</Link><PlanTitle title={view.plan.title} kind={view.plan.kind}/>
      <RevisionControls latest={view.plan.latest_revision} shown={view.revision.revision} compareWith={compareWith} status={view.plan.status} onChange={onRevision}/></div>
    <div data-plan-actions className="flex w-full flex-wrap items-center gap-2 md:w-auto md:flex-nowrap">
      <Button variant="outline" size="sm" onClick={onOpenFeedback} className="min-h-11 lg:hidden"><PanelRight size={15}/> Feedback</Button>
      <GoToAgentButton taskId={view.plan.task_id} />
      <Verdicts view={view} viewingLatest={viewingLatest} feedback={feedback} unanswered={unanswered}/>
    </div>
  </header>
}
