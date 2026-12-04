import { useEffect, useState } from "react"
import { useServer } from "../../hooks/useServer"
import { reasonText } from "../../lib/nativeAgentView"
import { checkWorkflowFile, type WorkflowCheck } from "../../lib/workflowFiles"
import type { WorkflowGraphModel } from "../../lib/workflow"

const CHECK_DELAY = 400

// useDebouncedCheck asks the server to check the text once typing pauses:
// its diagnostics and graph, for the text they are of.
function useDebouncedCheck(text: string | null) {
  const { baseUrl } = useServer()
  const [result, setResult] = useState<{ text: string; check: WorkflowCheck } | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    if (text === null) return
    const controller = new AbortController()
    const timer = setTimeout(() => {
      checkWorkflowFile(baseUrl, text, controller.signal).then(check => { setResult({ text, check }); setError("") }, reason => {
        if (!controller.signal.aborted) setError(reasonText(reason))
      })
    }, CHECK_DELAY)
    return () => { clearTimeout(timer); controller.abort() }
  }, [baseUrl, text])
  return { result, error }
}

// useWorkflowCheck is the server's check of the text, and the map: the last
// graph the check could make, stale while the text now is not what it was
// made of.
export function useWorkflowCheck(text: string | null) {
  const { result, error } = useDebouncedCheck(text)
  const [lastGraph, setLastGraph] = useState<{ text: string; model: WorkflowGraphModel } | null>(null)
  useEffect(() => { if (result?.check.graph) setLastGraph({ text: result.text, model: result.check.graph }) }, [result])
  return {
    checked: result && result.text === text ? result.check : null,
    checkError: error,
    graph: lastGraph ? { model: lastGraph.model, stale: lastGraph.text !== text } : null,
  }
}
