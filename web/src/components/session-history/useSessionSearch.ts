import { useState } from "react"
import { useDebounced } from "../../hooks/useDebounced"

export interface SessionSearchValues {
  q: string
  agent_kind: string
  state: string
  repo: string
}

// useSessionSearch holds the search field and filters as typed, and the
// values to ask for: the typed ones settle after a pause, the menus at once.
export function useSessionSearch(initialQuery: string) {
  const [values, setValues] = useState<SessionSearchValues>({ q: initialQuery, agent_kind: "", state: "", repo: "" })
  const q = useDebounced(values.q.trim(), 300)
  const repo = useDebounced(values.repo.trim(), 300)
  const set = (key: keyof SessionSearchValues, value: string) => setValues((current) => ({ ...current, [key]: value }))
  const clear = () => setValues({ q: "", agent_kind: "", state: "", repo: "" })
  return { values, set, clear, settled: { q, agent_kind: values.agent_kind, state: values.state, repo } }
}
