import { Link, useParams } from "react-router-dom"
import { ArrowLeft, BookOpen } from "lucide-react"
import { useServer } from "../hooks/useServer"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { DraftConflict } from "../components/learning/DraftConflict"
import { LearningCurateForm } from "../components/learning/LearningCurateForm"
import { LearningProvenance } from "../components/learning/LearningProvenance"
import { LearningSummary } from "../components/learning/LearningSummary"
import { PromptActivation } from "../components/learning/PromptActivation"
import { offersPrompt, refreshLabel } from "../components/learning/learningParts"
import { useLearningDetail } from "../components/learning/useLearningDetail"

export function LearningDetailPage() {
  const { learningId = "" } = useParams()
  const { baseUrl } = useServer()
  return <LearningDetail key={JSON.stringify([baseUrl, learningId])} baseUrl={baseUrl} learningId={learningId} />
}

function LearningDetail({ baseUrl, learningId }: { baseUrl: string; learningId: string }) {
  const detail = useLearningDetail(baseUrl, learningId)
  const { view, loading, pending, error, needsRefresh, load, draftRevision } = detail

  if (loading && !view) return <LoadingState label="Loading the learning…" />
  if (!view) return <div className="p-8">
    <Link to="/learning" className="text-indigo-300">Back to Learning</Link>
    {error && <p role="alert" className="mt-3 text-red-400">{error}</p>}
    <Button variant="outline" type="button" onClick={() => void load()} className="mt-3">Retry</Button>
  </div>

  const { learning, evidence, incorporations = [] } = view
  const conflict = draftRevision !== learning.revision
  const busy = pending || loading
  const blocked = busy || needsRefresh || conflict

  return <div className="flex-1 overflow-y-auto">
    <header className="border-b border-zinc-800 px-4 py-4 sm:px-6">
      <Link to="/learning" className="flex items-center gap-1 text-sm text-zinc-400 hover:text-zinc-200"><ArrowLeft size={16} />Learning</Link>
      <h1 className="mt-3 flex items-center gap-2 text-lg font-semibold"><BookOpen size={20} className="text-indigo-400" />Learning detail</h1>
      <Button variant="outline" type="button" onClick={() => void load()} disabled={busy} className="mt-3">{refreshLabel(loading, needsRefresh)}</Button>
    </header>
    <div className="mx-auto max-w-4xl space-y-5 p-4 sm:p-6">
      {error && <p role="alert" className="rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-400">{error}{needsRefresh && " Refresh latest before trying again."}</p>}
      <LearningSummary learning={learning} />
      {conflict && <DraftConflict learning={learning} draftRevision={draftRevision} busy={busy} onKeep={() => detail.keepDraft(learning.revision)} onDiscard={() => detail.resetDraft(view)} />}
      <LearningCurateForm learning={learning} draft={detail.draft} draftRevision={draftRevision} busy={busy} blocked={blocked} onEdit={detail.editDraft} onTouch={detail.markDirty} onSave={() => void detail.saveEdit()} onDecide={action => void detail.decide(action)} />
      {offersPrompt(learning.status) && <PromptActivation learning={learning} disabled={blocked} onToggle={enabled => void detail.togglePrompt(enabled)} />}
      <LearningProvenance evidence={evidence} incorporations={incorporations} />
    </div>
  </div>
}
