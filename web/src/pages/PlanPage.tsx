import { useState } from "react"
import { useParams } from "react-router-dom"
import { useDocumentImages } from "../hooks/useDocumentImages"
import { usePlan, usePlanRevisions } from "../hooks/usePlan"
import { DetailPage } from "../components/shell/PageFrame"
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
    return <DetailPage header={<PageHeader title="Plans" />}>
      {loading && <LoadingState label="Loading the plan…" />}
      {error && <InlineNotice variant="error">Could not load the plan: {error}</InlineNotice>}
    </DetailPage>
  }

  const { revision } = data
  // Another revision is another document: a selection does not carry over.
  const chooseRevision = (name: RevisionParam, value?: number) => {
    selection.clear()
    setParam(name, value)
  }

  return <DetailPage
    header={<PlanHeader view={data} compareWith={compareWith} viewingLatest={viewingLatest} unanswered={unansweredCount(data)} feedback={feedback} onRevision={chooseRevision} onOpenFeedback={() => setFeedbackOpen(true)}/>}
    notices={<>
      {feedback.error && <InlineNotice variant="error">{feedback.error}</InlineNotice>}
      {feedback.notice && <InlineNotice variant={feedback.notice.variant}>{feedback.notice.message}</InlineNotice>}
      {!viewingLatest && <InlineNotice variant="warning">You are reading revision {revision.revision} of {data.plan.latest_revision}. <button type="button" className="underline" onClick={() => chooseRevision("revision")}>Read the latest</button> to comment.</InlineNotice>}
    </>}
    aside={<PlanFeedbackPanel view={data} feedback={feedback} viewingLatest={viewingLatest} findingFilter={findingFilter} selectedBlock={selection.selectedBlock} onClearSelection={selection.clear} commentInput={selection.commentInput} open={feedbackOpen} onClose={() => setFeedbackOpen(false)}/>}
  >
    {compareWith
      ? <RevisionDiff shown={revision.revision} markdown={revision.markdown} compareWith={compareWith} revisions={revisions.data} error={revisions.error}/>
      : <PlanDocument markdown={revision.markdown} images={images} designs={data.designs} designOrigin={data.content_origin} revisionID={revision.id} comments={feedback.comments} findingFilter={findingFilter} onFindingFilter={setFindingFilter} selectedBlock={selection.selectedBlock} onUpdateComment={viewingLatest ? feedback.editComment : undefined} events={selection.events}/>}
  </DetailPage>
}
