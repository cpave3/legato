import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react"
import { decideLearning, fetchLearning, setLearningPromptEnabled, type LearningView } from "../../lib/learning"
import { editBody } from "./learningParts"
import { settle } from "./settle"
import { useLearningDraft } from "./useLearningDraft"

// useLearningDetail loads one learning and makes its decisions. Nothing is
// decided while the draft is on an older revision than the latest, or after
// a refusal until the latest is loaded again.
export function useLearningDetail(baseUrl: string, learningId: string) {
  // Answers that arrive after the page has gone, or after a newer load, are
  // dropped.
  const active = useRef(false)
  useLayoutEffect(() => {
    active.current = true
    return () => { active.current = false }
  }, [])
  const request = useRef(0)
  const draft = useLearningDraft()
  const { adopt } = draft
  const [view, setView] = useState<LearningView | null>(null)
  const [loading, setLoading] = useState(true)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [needsRefresh, setNeedsRefresh] = useState(false)

  const load = useCallback(async () => {
    const ticket = ++request.current
    setLoading(true); setError(null)
    const outcome = await settle(() => fetchLearning(baseUrl, learningId), () => active.current && ticket === request.current)
    if (!outcome) return
    setLoading(false)
    if ("error" in outcome) {
      setError(outcome.error)
      return
    }
    setView(outcome.value)
    setNeedsRefresh(false)
    adopt(outcome.value)
  }, [baseUrl, learningId, adopt])
  useEffect(() => {
    void load()
    const ticket = request.current
    return () => { request.current = ticket + 1 }
  }, [load])

  // change runs one decision on the latest revision; a refusal leaves the
  // draft as it is.
  async function change(next: (revision: number) => Promise<LearningView | undefined>, replaceDraft: boolean) {
    if (!view || pending || loading || needsRefresh || draft.draftRevision !== view.learning.revision) return
    setPending(true); setError(null)
    const outcome = await settle(() => next(view.learning.revision), () => active.current)
    if (!outcome) return
    setPending(false)
    if ("error" in outcome) {
      setError(outcome.error)
      setNeedsRefresh(true)
    } else if (outcome.value) {
      setView(outcome.value)
      adopt(outcome.value, replaceDraft)
    }
  }

  // decided sends a decision, then reads the learning it left.
  async function decided(action: "accept" | "edit" | "reject", body: Parameters<typeof decideLearning>[3]) {
    await decideLearning(baseUrl, learningId, action, body)
    return active.current ? fetchLearning(baseUrl, learningId) : undefined
  }

  const saveEdit = () => change(() => decided("edit", editBody(draft.draft, draft.draftRevision)), true)
  const decide = (action: "accept" | "reject") => change(revision => decided(action, { revision }), false)
  const togglePrompt = (enabled: boolean) => change(revision => setLearningPromptEnabled(baseUrl, learningId, revision, enabled), false)

  return { view, loading, pending, error, needsRefresh, load, saveEdit, decide, togglePrompt, ...draft }
}
