import { useQuery } from "@tanstack/react-query"
import { queryKeys } from "../lib/query"
import { fetchWorkItem, type WorkItemView } from "../lib/workItem"
import { fetchWorkItems, type WorkView } from "../lib/workItems"
import { useServer } from "./useServer"

// A sweep that finds nothing is not pushed: this keeps the as-of time going.
const WORK_ITEMS_EVERY = 30_000

// useWorkItems is every work item (GET /api/work-items). work_items_changed
// reads it again (querySync). enabled false asks nothing.
export function useWorkItems(enabled = true) {
  const { baseUrl } = useServer()
  return useQuery<WorkView, Error>({
    queryKey: queryKeys.workItems(baseUrl),
    queryFn: () => fetchWorkItems(baseUrl),
    enabled,
    refetchInterval: WORK_ITEMS_EVERY,
    // What was kept from before, or while the tab was hidden, is old.
    refetchOnMount: "always",
    refetchOnWindowFocus: "always",
  })
}

// useWorkItem is one work item, read again as the list is. enabled false asks nothing.
export function useWorkItem(taskId: string, enabled = true) {
  const { baseUrl } = useServer()
  return useQuery<WorkItemView, Error>({
    queryKey: queryKeys.workItem(baseUrl, taskId),
    queryFn: () => fetchWorkItem(baseUrl, taskId),
    enabled: enabled && Boolean(taskId),
    refetchInterval: WORK_ITEMS_EVERY,
    refetchOnMount: "always",
    refetchOnWindowFocus: "always",
  })
}
