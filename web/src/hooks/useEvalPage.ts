// An eval's page (LEG-914): the eval, its scorecard for a filter and its
// trials. The scorecards and trials are read again whenever any process
// writes scores of the eval, which eval_scores_changed says through the
// query sync (LEG-934).
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { queryKeys } from "../lib/query"
import { fetchEval, fetchEvalScorecard, fetchEvalTrials, scorecardQuery, type ScorecardFilter } from "../lib/evalScorecard"
import { useServer } from "./useServer"

export function useEval(name: string) {
  const { baseUrl } = useServer()
  const query = useQuery({ queryKey: queryKeys.eval(baseUrl, name), queryFn: () => fetchEval(baseUrl, name), enabled: Boolean(name), retry: false })
  return { data: query.data ?? null, loading: query.isPending, error: query.error?.message ?? null }
}

export function useEvalScorecard(name: string, filter: ScorecardFilter) {
  const { baseUrl } = useServer()
  const text = scorecardQuery(filter)
  const query = useQuery({
    queryKey: queryKeys.evalScorecard(baseUrl, name, text),
    queryFn: () => fetchEvalScorecard(baseUrl, name, text),
    enabled: Boolean(name),
    // A new filter keeps the rows read until its own arrive.
    placeholderData: keepPreviousData,
  })
  return {
    data: query.data ?? null,
    loading: query.isPending,
    refreshing: query.isFetching,
    updatedAt: query.dataUpdatedAt,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
  }
}

export function useEvalTrials(name: string) {
  const { baseUrl } = useServer()
  const query = useQuery({ queryKey: queryKeys.evalTrials(baseUrl, name), queryFn: () => fetchEvalTrials(baseUrl, name), enabled: Boolean(name) })
  return { data: query.data ?? null, loading: query.isPending, error: query.error?.message ?? null, refresh: async () => { await query.refetch() } }
}
