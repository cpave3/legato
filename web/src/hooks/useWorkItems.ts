import { useQuery } from "@tanstack/react-query"
import { queryKeys } from "../lib/query"
import { fetchWorkItems, type WorkView } from "../lib/workItems"
import { useServer } from "./useServer"

// A sweep that finds nothing is not pushed: this keeps the as-of time going.
const WORK_ITEMS_EVERY = 30_000

// useWorkItems is every work item (GET /api/work-items). work_items_changed
// reads it again (querySync).
export function useWorkItems() {
  const { baseUrl } = useServer()
  return useQuery<WorkView, Error>({
    queryKey: queryKeys.workItems(baseUrl),
    queryFn: () => fetchWorkItems(baseUrl),
    refetchInterval: WORK_ITEMS_EVERY,
    // What was kept from before, or while the tab was hidden, is old.
    refetchOnMount: "always",
    refetchOnWindowFocus: "always",
  })
}
