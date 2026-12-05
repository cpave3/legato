import { useState } from "react"
import { useParams } from "react-router-dom"
import { useDocumentImages } from "../hooks/useDocumentImages"
import { usePlan, usePlanRevisions } from "../hooks/usePlan"
import { PageHeader } from "../components/shell/PageHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { PlanDocument } from "../components/plan/PlanDocument"
import { PlanFeedbackPanel } from "../components/plan/PlanFeedbackPanel"
import { PlanHeader } from "../components/plan/PlanHeader"
import { RevisionDiff } from "../components/plan/PlanRevisions"
import { unansweredCount, type FindingFilter } from "../components/plan/planParts"
import { useBlockSelection } from "../components/plan/useBlockSelection"
import { usePlanFeedback } from "../components/plan/usePlanFeedback"
import { useRevisionParams, type RevisionParam } from "../components/plan/useRevisionParams"

const bannerClass = "rounded-none border-x-0 border-t-0 px-5 py-2 text-xs"

export function PlanPage() {
  const { planId = "" } = useParams()
  const id = decodeURIComponent(planId)
  // ?revision=N shows an earlier revision, read-only; ?compare=M shows the
  // diff from revision M to it.
  const { askedRevision, compareWith, setParam } = useRevisionParams()
  const { data, loading, error, refresh } = usePlan(id, askedRevision)
  const revisions = usePlanRevisions(id, Boolean(compareWith))
  const images = useDocumentImages(data?.images)
  const viewingLatest = !!data && data.revision.revision === data.plan.latest_revision
  const selection = useBlockSelection(data?.revision.markdown ?? "", viewingLatest)
  const feedback = usePlanFeedback({ id, data, refresh, selectedBlock: selection.selectedBlock, clearSelection: selection.clear })
  const [findingFilter, setFindingFilter] = useState<FindingFilter>("all")
  const [feedbackOpen, setFeedbackOpen] = useState(false)

  if (!data) {
    return <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
      <PageHeader title="Plans" />
      {loading && <LoadingState label="Loading the plan…" />}
      {error && <InlineNotice variant="error" className="m-4 sm:m-6">Could not load the plan: {error}</InlineNotice>}
    </div>
  }

  const { revision } = data
  // Another revision is another document: a selection does not carry over.
  const chooseRevision = (name: RevisionParam, value?: number) => {
    selection.clear()
    setParam(name, value)
  }

  return <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
    <PlanHeader view={data} compareWith={compareWith} viewingLatest={viewingLatest} unanswered={unansweredCount(data)} feedback={feedback} onRevision={chooseRevision} onOpenFeedback={() => setFeedbackOpen(true)}/>
    {feedback.error && <InlineNotice variant="error" className={bannerClass}>{feedback.error}</InlineNotice>}
    {feedback.notice && <InlineNotice variant={feedback.notice.variant} className={bannerClass}>{feedback.notice.message}</InlineNotice>}
    {!viewingLatest && <InlineNotice variant="warning" className={bannerClass}>You are reading revision {revision.revision} of {data.plan.latest_revision}. <button type="button" className="underline" onClick={() => chooseRevision("revision")}>Read the latest</button> to comment.</InlineNotice>}
    <div className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[minmax(0,1fr)_25rem]">
      {compareWith
        ? <RevisionDiff shown={revision.revision} markdown={revision.markdown} compareWith={compareWith} revisions={revisions.data} error={revisions.error}/>
        : <PlanDocument markdown={revision.markdown} images={images} revisionID={revision.id} comments={feedback.comments} findingFilter={findingFilter} onFindingFilter={setFindingFilter} selectedBlock={selection.selectedBlock} onUpdateComment={viewingLatest ? feedback.editComment : undefined} events={selection.events}/>}
      <PlanFeedbackPanel view={data} feedback={feedback} viewingLatest={viewingLatest} findingFilter={findingFilter} selectedBlock={selection.selectedBlock} onClearSelection={selection.clear} commentInput={selection.commentInput} open={feedbackOpen} onClose={() => setFeedbackOpen(false)}/>
    </div>
  </div>
}
