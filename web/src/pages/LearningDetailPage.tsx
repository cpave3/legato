import { useParams } from "react-router-dom"
import { useServer } from "../hooks/useServer"
import { ItemHeading } from "../components/shell/ItemHeading"
import { DetailPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { Chip } from "../components/ui/Chip"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { DraftConflict } from "../components/learning/DraftConflict"
import { LearningCurateForm } from "../components/learning/LearningCurateForm"
import { LearningProvenance } from "../components/learning/LearningProvenance"
import { LearningSummary } from "../components/learning/LearningSummary"
import { PromptActivation } from "../components/learning/PromptActivation"
import { offersPrompt, refreshLabel } from "../components/learning/learningParts"
import { statusTone } from "../components/learning/learningStyles"
import { useLearningDetail } from "../components/learning/useLearningDetail"

export function LearningDetailPage() {
  const { learningId = "" } = useParams()
  const { baseUrl } = useServer()
  return <LearningDetail key={JSON.stringify([baseUrl, learningId])} baseUrl={baseUrl} learningId={learningId} />
}

function LearningDetail({ baseUrl, learningId }: { baseUrl: string; learningId: string }) {
  const detail = useLearningDetail(baseUrl, learningId)
  const { view, loading, pending, error, needsRefresh, load, draftRevision } = detail

  if (!view) return <DetailPage header={<PageHeader title="Learning" tabs={<ItemHeading back={{ to: "/learning", label: "All learnings" }} title="A learning" />} />}>
    {loading && <LoadingState label="Loading the learning…" />}
    {!loading && <div className="flex flex-col items-start gap-3">
      {error && <InlineNotice variant="error">{error}</InlineNotice>}
      <Button variant="outline" type="button" onClick={() => void load()}>Retry</Button>
    </div>}
  </DetailPage>

  const { learning, evidence, incorporations = [] } = view
  const conflict = draftRevision !== learning.revision
  const busy = pending || loading
  const blocked = busy || needsRefresh || conflict

  return <DetailPage
    header={<PageHeader title="Learning"
      actions={<Button variant="outline" size="sm" type="button" onClick={() => void load()} disabled={busy}>{refreshLabel(loading, needsRefresh)}</Button>}
      tabs={<ItemHeading back={{ to: "/learning", label: "All learnings" }} title={learning.claim} meta={<>
        <Chip tone={statusTone(learning.status)}>{learning.status}</Chip>
        <Chip>{learning.scope}</Chip>
        <Chip>{learning.kind}</Chip>
        <span className="tabular-nums">Revision {learning.revision}</span>
      </>} />} />}
    notices={error && <InlineNotice variant="error">{error}{needsRefresh && " Refresh latest before trying again."}</InlineNotice>}
  >
    <div className="flex flex-col gap-5">
      <LearningSummary learning={learning} />
      {conflict && <DraftConflict learning={learning} draftRevision={draftRevision} busy={busy} onKeep={() => detail.keepDraft(learning.revision)} onDiscard={() => detail.resetDraft(view)} />}
      <LearningCurateForm learning={learning} draft={detail.draft} draftRevision={draftRevision} busy={busy} blocked={blocked} onEdit={detail.editDraft} onTouch={detail.markDirty} onSave={() => void detail.saveEdit()} onDecide={action => void detail.decide(action)} />
      {offersPrompt(learning.status) && <PromptActivation learning={learning} disabled={blocked} onToggle={enabled => void detail.togglePrompt(enabled)} />}
      <LearningProvenance evidence={evidence} incorporations={incorporations} />
    </div>
  </DetailPage>
}
