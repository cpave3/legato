import { useState } from "react"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { reasonText } from "../../lib/nativeAgentView"
import { copyBuiltInWorkflow } from "../../lib/workflowFiles"

// useCopyWorkflow copies a built-in workflow to the operator's own.
export function useCopyWorkflow(name: string, refresh: () => Promise<void>) {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const [copying, setCopying] = useState(false)
  const [error, setError] = useState("")
  const copy = async () => {
    setCopying(true)
    setError("")
    try {
      const saved = await copyBuiltInWorkflow(baseUrl, name, "global")
      await refresh()
      // A reserved built-in (review-loop) stays: its copy has a name of
      // its own, which opens for editing.
      if (saved.name !== name) navigate(`/workflows/${encodeURIComponent(saved.name)}/edit`)
    } catch (reason) {
      setError(reasonText(reason))
    } finally {
      setCopying(false)
    }
  }
  return { copying, error, copy }
}
