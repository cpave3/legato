import type { FormEvent } from "react"
import type { Learning } from "../../lib/learning"
import { Button } from "../ui/Button"
import { fieldFocus } from "../ui/fieldFocus"
import type { LearningDraft } from "./learningParts"

const inputClass = `w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 py-2 text-sm text-lw-text placeholder:text-lw-faint ${fieldFocus}`

interface LearningCurateFormProps {
  learning: Learning
  draft: LearningDraft
  draftRevision: number
  // busy locks the fields; blocked also holds back the decisions.
  busy: boolean
  blocked: boolean
  onEdit: (fields: Partial<LearningDraft>) => void
  onTouch: () => void
  onSave: () => void
  onDecide: (action: "accept" | "reject") => void
}

// LearningCurateForm edits a learning's draft and decides it. Accept and
// Reject are offered only for a candidate.
export function LearningCurateForm({ learning, draft, draftRevision, busy, blocked, onEdit, onTouch, onSave, onDecide }: LearningCurateFormProps) {
  function save(event: FormEvent) {
    event.preventDefault()
    onSave()
  }
  return <form onChange={onTouch} onSubmit={save} className="space-y-3 rounded-xl border border-lw-line bg-lw-surface p-4">
    <fieldset disabled={busy} className="space-y-3">
      <legend className="text-base font-semibold text-lw-text">Curate</legend>
      <label className="block text-xs font-medium text-lw-text-2">Claim<textarea aria-label="Claim" className={`${inputClass} mt-1 min-h-24`} value={draft.claim} onChange={e => onEdit({ claim: e.target.value })} required /></label>
      <label className="block text-xs font-medium text-lw-text-2">Rationale<textarea aria-label="Rationale" className={`${inputClass} mt-1 min-h-16`} value={draft.rationale} onChange={e => onEdit({ rationale: e.target.value })} /></label>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="text-xs font-medium text-lw-text-2">Scope<select aria-label="Edit scope" className={`${inputClass} mt-1`} value={draft.scope} onChange={e => onEdit({ scope: e.target.value })}><option value="user">user</option><option value="project">project</option></select></label>
        {draft.scope === "project" && <label className="text-xs font-medium text-lw-text-2">Project key<input aria-label="Project key" className={`${inputClass} mt-1`} value={draft.projectKey} onChange={e => onEdit({ projectKey: e.target.value })} required /></label>}
        <label className="text-xs font-medium text-lw-text-2">Category<input aria-label="Category" className={`${inputClass} mt-1`} value={draft.category} onChange={e => onEdit({ category: e.target.value })} /></label>
        <label className="text-xs font-medium text-lw-text-2">Tags<input aria-label="Tags" className={`${inputClass} mt-1`} value={draft.tags} onChange={e => onEdit({ tags: e.target.value })} placeholder="agents, callbacks" /></label>
      </div>
      <p className="text-xs text-lw-text-2">Edits will submit revision {draftRevision}.</p>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" type="submit" disabled={blocked || learning.status === "rejected"}>Save edit</Button>
        {learning.status === "candidate" && <>
          <Button variant="primary" type="button" disabled={blocked} onClick={() => onDecide("accept")}>Accept</Button>
          <Button variant="danger-outline" type="button" disabled={blocked} onClick={() => onDecide("reject")}>Reject</Button>
        </>}
      </div>
    </fieldset>
  </form>
}
