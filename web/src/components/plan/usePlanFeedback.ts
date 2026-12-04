import { useCallback, useEffect, useState } from "react"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { addPlanComment, askPlanQuestion, planAction, respondToPlanQuestion, updatePlanComment, type PlanComment, type PlanView } from "../../lib/plan"
import { useAction } from "../../hooks/useAction"
import { selectionFields, type SelectedBlock } from "./planBlocks"

export type PlanVerdict = "request-changes" | "approve" | "reject" | "reopen"
type PlanNotice = { message: string; variant: "success" | "warning" }

// usePlanFeedback is what the operator sends about a plan: comments,
// answers, questions and the verdict, with the drafts of each and the one
// error or notice the page shows. Each call reads the plan again after it;
// comments added or edited show at once, before it is read.
export function usePlanFeedback({ id, data, refresh, selectedBlock, clearSelection }: {
  id: string
  data: PlanView | null
  refresh: () => Promise<void>
  selectedBlock: SelectedBlock | null
  clearSelection: () => void
}) {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const { busy, error, run: attempt } = useAction()
  const [comments, setComments] = useState<PlanComment[]>([])
  const [comment, setComment] = useState("")
  const [question, setQuestion] = useState("")
  const [cleanupAfterImplementation, setCleanupAfterImplementation] = useState(false)
  const [notice, setNotice] = useState<PlanNotice | null>(null)

  useEffect(() => {
    if (data) setComments(data.comments)
  }, [data])

  const run = (action: () => Promise<void>) => attempt(async () => {
    await action()
    await refresh()
  })

  const submitComment = () => run(async () => {
    const created = await addPlanComment(baseUrl, id, { body: comment.trim(), ...selectionFields(selectedBlock) })
    setComments(current => [...current, created])
    setComment("")
    clearSelection()
  })

  const editComment = useCallback(async (existing: PlanComment, body: string) => {
    const updated = await updatePlanComment(baseUrl, id, existing.id, body)
    setComments(current => current.map(item => item.id === updated.id ? updated : item))
    await refresh()
  }, [baseUrl, id, refresh])

  // Approve sends whether to clean up the plan's files; the others send nothing.
  const verdict = (action: PlanVerdict, body?: { cleanup_after_implementation: boolean }) => run(async () => {
    await planAction(baseUrl, id, action, body)
    if (action !== "reopen") navigate("/plans")
  })

  const ask = () => run(async () => {
    const result = await askPlanQuestion(baseUrl, id, question.trim())
    setQuestion("")
    setNotice(result.warning ? { message: result.warning, variant: "warning" } : { message: "Question sent", variant: "success" })
  })

  const respond = (key: string, body: { values?: string[]; text?: string }) => run(() => respondToPlanQuestion(baseUrl, id, key, body))

  return {
    comments, comment, setComment, question, setQuestion, cleanupAfterImplementation, setCleanupAfterImplementation,
    busy, error, notice, submitComment, editComment, verdict, ask, respond,
    // A draft can be sent when it has words and no call is under way.
    canComment: !busy && !!comment.trim(),
    canAsk: !busy && !!question.trim(),
  }
}

export type PlanFeedback = ReturnType<typeof usePlanFeedback>
