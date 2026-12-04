import { useLayoutEffect, useRef, useState } from "react"
import type { FormEvent } from "react"
import { fetchLearningPromptPreview, type LearningPromptPreview } from "../../lib/learning"
import { reasonText } from "../../lib/nativeAgentView"

// usePromptPreview previews the learnings a task's next agent would be
// given. Typing another task drops the preview and any answer still to
// come for the old one.
export function usePromptPreview(baseUrl: string) {
  const request = useRef(0)
  useLayoutEffect(() => () => { request.current++ }, [])
  const [task, setTask] = useState("")
  const [preview, setPreview] = useState<LearningPromptPreview | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)

  function changeTask(next: string) {
    request.current++
    setTask(next); setPreview(null); setError(null); setLoading(false)
  }

  async function load(event: FormEvent) {
    event.preventDefault()
    const version = ++request.current
    setError(null); setPreview(null); setLoading(true)
    try {
      const next = await fetchLearningPromptPreview(baseUrl, task.trim())
      if (version === request.current) setPreview(next)
    } catch (cause) {
      if (version === request.current) setError(reasonText(cause))
    } finally {
      if (version === request.current) setLoading(false)
    }
  }

  return { task, changeTask, result: preview, error, loading, load }
}
