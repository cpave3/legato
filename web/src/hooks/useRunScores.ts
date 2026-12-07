// A run's eval scores, for its page's Scores card (LEG-915): read once, and
// again whenever any process writes or supersedes them, which
// eval_scores_changed says through the query sync (LEG-934).
import { useQuery } from "@tanstack/react-query"
import { fetchRunScores, type RunScores } from "../lib/evalScores"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

export type RunScoresState = { scores: RunScores | null; loading: boolean; error: string | null }

export function useRunScores(runId: string): RunScoresState {
  const { baseUrl } = useServer()
  const query = useQuery({
    queryKey: queryKeys.workflowRunScores(baseUrl, runId),
    queryFn: () => fetchRunScores(baseUrl, runId),
    enabled: Boolean(runId),
  })
  return { scores: query.data ?? null, loading: query.isPending, error: query.error && !query.data ? query.error.message : null }
}
