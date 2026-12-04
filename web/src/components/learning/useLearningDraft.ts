import { useCallback, useRef, useState } from "react"
import type { LearningView } from "../../lib/learning"
import { draftFrom, type LearningDraft } from "./learningParts"

const emptyDraft: LearningDraft = { claim: "", rationale: "", scope: "", projectKey: "", category: "", tags: "" }

// useLearningDraft is the operator's draft of a learning and the revision
// an edit of it submits. A newer view replaces the draft only while the
// operator has not touched it.
export function useLearningDraft() {
  const dirty = useRef(false)
  const [draft, setDraft] = useState<LearningDraft>(emptyDraft)
  const [draftRevision, setDraftRevision] = useState(0)

  const resetDraft = useCallback((next: LearningView) => {
    setDraft(draftFrom(next.learning))
    setDraftRevision(next.learning.revision)
    dirty.current = false
  }, [])

  const adopt = useCallback((next: LearningView, replace = false) => {
    if (replace || !dirty.current) resetDraft(next)
  }, [resetDraft])

  return {
    draft, draftRevision, resetDraft, adopt,
    editDraft: (fields: Partial<LearningDraft>) => setDraft(previous => ({ ...previous, ...fields })),
    markDirty: () => { dirty.current = true },
    keepDraft: (revision: number) => setDraftRevision(revision),
  }
}
