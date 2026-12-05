import { useQuery } from "@tanstack/react-query"
import { fetchAllDesigns, fetchDesign, type DesignPage, type DesignView } from "../lib/design"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

// A design at a revision (0: the latest). design_changed refreshes it
// (querySync), so a new revision or a comment shows without a reload.
export function useDesign(designId: string, revision = 0) {
  const { baseUrl } = useServer()
  const query = useQuery<DesignView, Error>({
    queryKey: queryKeys.design(baseUrl, designId, revision),
    queryFn: () => fetchDesign(baseUrl, designId, revision),
    enabled: Boolean(designId),
  })
  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
  }
}

// Every design, grouped for the Designs page (LEG-792). design_changed and
// a gate's change refresh it (querySync).
export function useDesigns() {
  const { baseUrl } = useServer()
  const query = useQuery<DesignPage, Error>({
    queryKey: queryKeys.designs(baseUrl),
    queryFn: () => fetchAllDesigns(baseUrl),
  })
  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
    updatedAt: query.dataUpdatedAt,
    refreshing: query.isFetching,
  }
}
