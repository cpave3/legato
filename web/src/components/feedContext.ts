import { createContext, useCallback, useContext, useEffect, useState } from "react"
import type { NativeToolItem } from "../lib/nativeAgentSync"
import { reasonText } from "../lib/nativeAgentView"

// What a conversation gives its rows. Rows far from the viewport are
// unmounted (useConversationRows), so what the operator opened is kept here
// and not in the row.
export interface Feed {
  kept: Map<string, unknown>
  // Reads a call in full that the conversation carries only the beginning of.
  loadCall?: (callId: string) => Promise<WholeCall>
}

export type WholeCall = Pick<NativeToolItem, "args" | "result" | "error">

export const FeedContext = createContext<Feed | null>(null)

// useKeptState is useState whose value outlives the row, under a key of its
// own in the conversation. Outside a conversation it is plain useState.
export function useKeptState<T>(key: string, initial: T): [T, (value: T) => void] {
  const feed = useContext(FeedContext)
  const [value, setValue] = useState<T>(() => feed?.kept.has(key) ? feed.kept.get(key) as T : initial)
  const keep = useCallback((next: T) => {
    feed?.kept.set(key, next)
    setValue(next)
  }, [feed, key])
  return [value, keep]
}

// useWholeCall is a tool call with everything it holds: once open, one the
// conversation carries only the beginning of is read from the server.
export function useWholeCall(tool: NativeToolItem, open: boolean): { tool: NativeToolItem; loading: boolean; error: string | null; retry: () => void } {
  const load = useContext(FeedContext)?.loadCall
  const [whole, setWhole] = useKeptState<WholeCall | null>(`${tool.key}:whole`, null)
  const [error, setError] = useState<string | null>(null)
  const missing = Boolean(tool.trimmed && open && !whole && load)
  useEffect(() => {
    if (!missing || !load || error !== null) return
    let current = true
    load(tool.key).then(
      (call) => { if (current) setWhole(call) },
      (reason: unknown) => { if (current) setError(reasonText(reason)) },
    )
    return () => { current = false }
  }, [missing, load, error, tool.key, setWhole])
  const retry = useCallback(() => setError(null), [])
  return { tool: tool.trimmed && whole ? { ...tool, ...whole } : tool, loading: missing && error === null, error: missing ? error : null, retry }
}
