import { useCallback, useState } from "react"
import { entryLabel, type RemovalPlan } from "../../lib/reviewQueueGroups"
import { bulkDeleteReviews, bulkRemoveReviewBriefs, completeReviewBrief, restoreReviewBriefs, type ReviewQueueItem } from "../../lib/review"

// useQueueActions is what the review queue does with the server: complete
// a brief from its row, remove entries, and put briefs back (Undo), each
// told of through show.

type Options = { baseUrl: string; refresh: () => Promise<void>; show: (message: string, undo?: () => void) => void }

export function useQueueActions({ baseUrl, refresh, show }: Options) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const run = useCallback(async (work: () => Promise<void>) => {
    setBusy(true)
    setError(null)
    try {
      await work()
      return true
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      return false
    } finally {
      setBusy(false)
    }
  }, [])

  const restore = useCallback((loopIds: string[]) => run(async () => {
    await restoreReviewBriefs(baseUrl, loopIds)
    await refresh()
  }), [baseUrl, refresh, run])

  const complete = (item: ReviewQueueItem) => run(async () => {
    const loop = item.loop_id ?? ""
    await completeReviewBrief(baseUrl, loop)
    await refresh()
    show(`Completed ${item.task_id || entryLabel(item)}. Its loop goes on.`, () => void restore([loop]))
  })

  const remove = (plan: RemovalPlan) => run(async () => {
    if (plan.tours.length > 0) await bulkDeleteReviews(baseUrl, plan.tours.map((item) => item.tour_id))
    const loops = plan.briefs.map((item) => item.loop_id ?? "")
    const removed = loops.length > 0 ? await bulkRemoveReviewBriefs(baseUrl, loops) : 0
    await refresh()
    show(`Removed ${plan.tours.length + removed} from the queue.`, loops.length > 0 ? () => void restore(loops) : undefined)
  })

  return { busy, error, setError, complete, remove, restore }
}
