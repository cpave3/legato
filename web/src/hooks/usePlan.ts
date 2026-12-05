import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { fetchPlan, fetchPlanRevisions, fetchPlans, type PlanListItem, type PlanRevision, type PlanView } from "../lib/plan"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

function queryState<T>(query: UseQueryResult<T, Error>) {
  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
    // When the data was last read (epoch ms, 0 before), and whether it is
    // being read again.
    updatedAt: query.dataUpdatedAt,
    refreshing: query.isFetching,
  }
}

// usePlans is every plan, grouped for the Plans page.
export function usePlans() {
  const { baseUrl } = useServer()
  return queryState(useQuery<PlanListItem[], Error>({
    queryKey: queryKeys.plans(baseUrl),
    queryFn: () => fetchPlans(baseUrl),
  }))
}

// usePlan is a plan as one of its revisions has it; the latest without one.
export function usePlan(planId: string, revision?: number) {
  const { baseUrl } = useServer()
  return queryState(useQuery<PlanView, Error>({
    queryKey: revision ? [...queryKeys.plan(baseUrl, planId), "revision", revision] : queryKeys.plan(baseUrl, planId),
    queryFn: () => fetchPlan(baseUrl, planId, revision),
    enabled: Boolean(planId),
    placeholderData: previous => previous,
  }))
}

// usePlanRevisions is every revision of a plan, oldest first, for the diff
// between two; it is read only when asked for.
export function usePlanRevisions(planId: string, enabled: boolean) {
  const { baseUrl } = useServer()
  return queryState(useQuery<PlanRevision[], Error>({
    queryKey: [...queryKeys.plan(baseUrl, planId), "revisions"],
    queryFn: () => fetchPlanRevisions(baseUrl, planId),
    enabled: Boolean(planId) && enabled,
  }))
}
