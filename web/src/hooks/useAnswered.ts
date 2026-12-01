import { useState } from "react"
import type { UseQueryResult } from "@tanstack/react-query"

// An answer older than this is as none.
const LATE_AFTER = 2 * 60_000

export type Retry = { onRetry: () => void; busy: boolean }

// useAnswered says whether Legato answers, by this browser's clock alone,
// which may not be the server's, and asks again.
export function useAnswered(query: UseQueryResult<unknown, Error>, now: number): { retry: Retry; unanswered: boolean } {
  const [busy, setBusy] = useState(false)
  return {
    unanswered: query.isError || now - query.dataUpdatedAt > LATE_AFTER,
    retry: { busy, onRetry: () => { setBusy(true); void query.refetch().finally(() => setBusy(false)) } },
  }
}
