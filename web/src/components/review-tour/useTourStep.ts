import { useEffect, useState } from "react"
import { fetchStepDiff, type DiffSelection, type FileDiff, type ReviewStep } from "../../lib/review"
import { reasonText } from "../../lib/nativeAgentView"
import { isChapter } from "./tourParts"

// useStepSelection is the step under review: the first chapter until the
// reviewer picks one, and again when a new pass drops the one picked.
export function useStepSelection(steps: ReviewStep[]) {
  const [selectedStepId, setSelectedStepId] = useState<string | null>(null)
  const firstChapter = steps.find(isChapter)
  useEffect(() => {
    if (!selectedStepId && firstChapter) setSelectedStepId(firstChapter.id)
    if (selectedStepId && steps.length > 0 && !steps.some((step) => step.id === selectedStepId)) {
      setSelectedStepId(firstChapter?.id ?? steps[0].id)
    }
  }, [selectedStepId, steps, firstChapter])
  const selectedStep = steps.find((step) => step.id === selectedStepId) ?? steps[0]
  return { selectedStep, selectedStepId, select: setSelectedStepId }
}

// useStepDiff reads a step's diff whenever the step changes, and keeps the
// lines selected in it, which another step's diff does not have. Its
// failure is shown where the page's calls show theirs.
export function useStepDiff(baseUrl: string, tourId: string, stepId: string | null, setError: (error: string | null) => void) {
  const [files, setFiles] = useState<FileDiff[]>([])
  const [loading, setLoading] = useState(false)
  const [selection, setSelection] = useState<DiffSelection | null>(null)
  useEffect(() => {
    setSelection(null)
    if (!stepId) return
    let current = true
    setLoading(true)
    setError(null)
    fetchStepDiff(baseUrl, tourId, stepId)
      .then((read) => { if (current) setFiles(read) })
      .catch((cause) => { if (current) setError(reasonText(cause)) })
      .finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [baseUrl, tourId, stepId, setError])
  return { files, loading, selection, setSelection }
}

export type StepDiff = ReturnType<typeof useStepDiff>

// useFeedbackDrafts is what the reviewer is writing: a question, a change
// to request, and the requested changes chosen for a follow-up plan. They
// live with the page, so a look at the brief or the handoff keeps them.
export function useFeedbackDrafts() {
  const [question, setQuestion] = useState("")
  const [finding, setFinding] = useState("")
  const [chosenFindings, setChosenFindings] = useState<string[]>([])
  return { question, setQuestion, finding, setFinding, chosenFindings, setChosenFindings }
}

export type FeedbackDrafts = ReturnType<typeof useFeedbackDrafts>
