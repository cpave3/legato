import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { fetchPlan, fetchPlanQueue, fetchPlanRevisions, fetchPlans, type PlanListItem, type PlanQueueItem, type PlanRevision, type PlanView } from "../lib/plan"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

function queryState<T>(query: UseQueryResult<T, Error>) {
  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
  }
}

export function usePlanQueue() {
  const { baseUrl } = useServer()
  return queryState(useQuery<PlanQueueItem[], Error>({
    queryKey: queryKeys.planQueue(baseUrl),
    queryFn: () => fetchPlanQueue(baseUrl),
  }))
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
