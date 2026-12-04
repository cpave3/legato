import { useCallback, useLayoutEffect, useRef, useState } from "react"
import { fetchLearnings, type Learning } from "../../lib/learning"
import { reasonText } from "../../lib/nativeAgentView"
import { splitTags } from "./learningParts"

export interface LearningFilterValues {
  status: string
  scope: string
  projectKey: string
  category: string
  tags: string
}

export const noFilters: LearningFilterValues = { status: "", scope: "", projectKey: "", category: "", tags: "" }

// useLearningList loads the learnings a search and its filters match. Only
// the newest load's answer is shown: an older one, failed or not, is
// dropped.
export function useLearningList(baseUrl: string, query: string, filters: LearningFilterValues) {
  const request = useRef<object | null>(null)
  const [items, setItems] = useState<Learning[]>([])
  const [searchMode, setSearchMode] = useState("")
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    const version = request.current = {}
    setLoading(true); setError(null)
    try {
      const result = await fetchLearnings(baseUrl, { ...filters, query, tags: splitTags(filters.tags) })
      if (version !== request.current) return
      setItems(result.items); setSearchMode(query ? result.mode : "")
    } catch (cause) {
      if (version === request.current) setError(reasonText(cause))
    } finally {
      if (version === request.current) setLoading(false)
    }
  }, [baseUrl, query, filters])
  useLayoutEffect(() => {
    void load()
    return () => { request.current = null }
  }, [load])

  return { items, searchMode, loading, error, load }
}
