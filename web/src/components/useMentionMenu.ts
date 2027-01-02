import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react"
import { apiFetch } from "../lib/api"
import type { AgentGraphData } from "../lib/agentGraph"
import type { AgentInfo } from "../lib/agentWire"
import { okJSON } from "../lib/responseBody"
import { applyMention, eligibleMentionAgents, filterMentionAgents, mentionListKey, mentionTokenAt, type MentionAgent } from "../lib/agentMention"

// useMentionMenu is the native composer's @ picker: open while the caret
// sits in a @ mention, until closed on this draft (Escape or a pick), or
// while the agent list is being read. The list is fetched lazily on the
// first @, from the same /api/agents and /api/agents/graph reads the
// Agents page uses, so idle panels cost nothing.

interface MentionData {
  key: string
  agents: AgentInfo[]
  places: Record<string, AgentGraphData["agents"][string]>
}

// useMentionData reads the agent list and its places once the picker is
// first needed, and again when Retry is asked for. A newer read for a
// newer server discards an older read still in flight.
function useMentionData(baseUrl: string, enabled: boolean) {
  const [data, setData] = useState<MentionData | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [attempt, setAttempt] = useState(0)
  const generation = useRef(0)
  const fetchingFor = useRef("")
  const dataKey = JSON.stringify([baseUrl])

  useEffect(() => {
    if (!enabled || (data && data.key === dataKey) || fetchingFor.current === dataKey) return
    const gen = ++generation.current
    fetchingFor.current = dataKey
    setLoading(true)
    setError("")
    // codeeval-ignore lost-errors/log-and-continue: a failed read is shown with Retry, as the slash catalog does
    Promise.all([
      apiFetch(baseUrl, "/api/agents").then((response) => okJSON<AgentInfo[]>(response)),
      apiFetch(baseUrl, "/api/agents/graph").then((response) => okJSON<AgentGraphData>(response)),
    ])
      .then(([agents, graph]) => {
        if (gen !== generation.current) return
        setData({ key: dataKey, agents, places: graph.agents ?? {} })
      })
      .catch((reason: unknown) => {
        if (gen !== generation.current) return
        setError(reason instanceof Error ? reason.message : String(reason))
      })
      .finally(() => {
        if (gen === generation.current) {
          setLoading(false)
          fetchingFor.current = ""
        }
      })
  }, [enabled, data, dataKey, baseUrl, attempt])

  const retry = useCallback(() => {
    setData(null)
    setError("")
    setAttempt((attempt) => attempt + 1)
  }, [])

  return { data: data && data.key === dataKey ? data : null, loading, error, retry }
}

export function useMentionMenu({
  draft,
  setDraft,
  textareaRef,
  agentId,
  isReeve,
  baseUrl,
}: {
  draft: string
  setDraft: (draft: string) => void
  textareaRef: RefObject<HTMLTextAreaElement | null>
  agentId: string
  isReeve: boolean
  baseUrl: string
}) {
  const [caret, setCaret] = useState(draft.length)
  const [dismissedOn, setDismissedOn] = useState<string | null>(null)
  const [active, setActiveState] = useState({ list: "", index: 0 })
  const pendingCaret = useRef<number | null>(null)
  const listId = useId()

  const token = mentionTokenAt(draft, caret)
  const open = token !== null && dismissedOn !== draft
  const { data, loading, error, retry } = useMentionData(baseUrl, open)

  const eligible = useMemo(
    () => (data ? eligibleMentionAgents({ agents: data.agents, places: data.places, currentId: agentId, isReeve }) : []),
    [data, agentId, isReeve],
  )
  const matches = useMemo(
    () => (token ? filterMentionAgents(eligible, token.query) : []),
    [eligible, token],
  )
  const list = useMemo(() => mentionListKey(matches), [matches])
  const index = active.list === list ? Math.min(active.index, Math.max(matches.length - 1, 0)) : 0
  const setIndex = useCallback((next: number) => setActiveState({ list, index: next }), [list])
  const optionId = useCallback((next: number) => `${listId}-option-${next}`, [listId])

  // A pick lands the caret just after the inserted reference.
  useLayoutEffect(() => {
    if (pendingCaret.current === null) return
    const box = textareaRef.current
    if (box) {
      box.focus()
      box.setSelectionRange(pendingCaret.current, pendingCaret.current)
    }
    pendingCaret.current = null
  }, [draft, textareaRef])

  const noteCaret = useCallback((position: number) => {
    setCaret((current) => (current === position ? current : position))
  }, [])

  const select = useCallback((row: MentionAgent) => {
    const current = mentionTokenAt(draft, caret)
    if (!current) return
    const next = applyMention(draft, current, row.id)
    pendingCaret.current = next.caret
    setDismissedOn(next.draft)
    setDraft(next.draft)
  }, [draft, caret, setDraft])

  const dismiss = useCallback(() => {
    setDismissedOn(draft)
  }, [draft])

  const escape = useCallback(() => {
    dismiss()
    textareaRef.current?.focus()
  }, [dismiss, textareaRef])

  return {
    open, matches, eligibleCount: eligible.length, loading, error, retry,
    index, setIndex, listId, optionId, select, dismiss, escape, noteCaret,
  }
}

export type MentionMenu = ReturnType<typeof useMentionMenu>
