import { useCallback, useEffect, useRef, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { fetchShipping, refreshShipping, type ShippingLoop, type ShippingRefreshError } from "../lib/shipping"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

// How often an open, visible Shipping page asks Legato to read GitHub
// again. Legato reads GitHub on its own clocks (the steward every minute or
// five, merge waits every two, PR tracking every ten), and not at all for
// an approved loop with no steward; the server reads at most once in ten
// seconds whoever asks (LEG-714).
export const SHIPPING_GITHUB_EVERY = 2 * 60_000

// useShipping is every review loop Legato looks after (GET /api/shipping).
// Push messages about runs, Attention and agents read it again (querySync);
// reload reads Legato's list again. refresh asks Legato to read GitHub for
// the listed pull requests first (POST /api/shipping/refresh), as the page
// does when it opens, when it is shown again, and every
// SHIPPING_GITHUB_EVERY while shown.
export function useShipping() {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const key = queryKeys.shipping(baseUrl)
  const query = useQuery<{ loops: ShippingLoop[] }, Error>({
    queryKey: key,
    queryFn: () => fetchShipping(baseUrl),
  })
  const [refreshing, setRefreshing] = useState(false)
  const [refreshErrors, setRefreshErrors] = useState<ShippingRefreshError[]>([])
  const [githubReadAt, setGithubReadAt] = useState(0)
  const inFlight = useRef<Promise<void> | null>(null)

  const refresh = useCallback(() => {
    if (inFlight.current) return inFlight.current
    setRefreshing(true)
    const run = (async () => {
      try {
        const result = await refreshShipping(baseUrl)
        client.setQueryData(key, { loops: result.loops })
        setRefreshErrors(result.errors ?? [])
        const at = Date.parse(result.refreshed_at)
        setGithubReadAt(Number.isNaN(at) ? Date.now() : at)
      } catch (caught) {
        setRefreshErrors([{ code: "failed", message: `Refresh failed: ${caught instanceof Error ? caught.message : String(caught)}` }])
      } finally {
        inFlight.current = null
        setRefreshing(false)
      }
    })()
    inFlight.current = run
    return run
    // key is derived from baseUrl.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [baseUrl, client])

  // Read GitHub when the page opens, when it is shown again after a while,
  // and every SHIPPING_GITHUB_EVERY while it is shown.
  useEffect(() => {
    let last = 0
    const due = () => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return
      if (Date.now() - last < 30_000) return
      last = Date.now()
      void refresh()
    }
    due()
    const timer = window.setInterval(due, SHIPPING_GITHUB_EVERY)
    document.addEventListener("visibilitychange", due)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener("visibilitychange", due)
    }
  }, [refresh])

  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    // When the list was last read, from Legato or after GitHub.
    updatedAt: query.dataUpdatedAt,
    githubReadAt,
    refreshing,
    refreshErrors,
    refresh,
    reload: async () => { await query.refetch() },
  }
}
