import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { fetchWorkflowRun, fetchWorkflowRuns, fetchWorkflowRunsOf, fetchWorkflowStats, fetchWorkflows, type WorkflowDiscovery, type WorkflowRun, type WorkflowRunView, type WorkflowStats } from "../lib/workflow"
import { queryKeys } from "../lib/query"
import { fetchWorkflowMap, type WorkflowMap } from "../lib/workflowMap"
import { fetchEvalJudges, fetchEvals, type EvalJudge, type EvalSummary } from "../lib/evals"
import { useServer } from "./useServer"
import { useNow } from "./useNow"

function queryState<T>(query: UseQueryResult<T, Error>) {
  return {
    data: query.data ?? null,
    loading: query.isPending,
    refreshing: query.isFetching,
    // When it last read (epoch ms), 0 before it has.
    updatedAt: query.dataUpdatedAt,
    error: query.error?.message ?? null,
    refresh: async () => { await query.refetch() },
  }
}

export function useWorkflows() {
  const { baseUrl } = useServer()
  return queryState(useQuery<WorkflowDiscovery, Error>({
    queryKey: queryKeys.workflowDefinitions(baseUrl),
    queryFn: () => fetchWorkflows(baseUrl),
  }))
}

// useWorkflowMap is the map of every workflow and the calls between them
// (LEG-710).
export function useWorkflowMap(enabled = true) {
  const { baseUrl } = useServer()
  return queryState(useQuery<WorkflowMap, Error>({
    queryKey: queryKeys.workflowMap(baseUrl),
    queryFn: () => fetchWorkflowMap(baseUrl),
    enabled,
  }))
}

// useEvals is every eval file, valid or not, for the Evals tab (LEG-911).
export function useEvals() {
  const { baseUrl } = useServer()
  return queryState(useQuery<EvalSummary[], Error>({
    queryKey: queryKeys.evals(baseUrl),
    queryFn: () => fetchEvals(baseUrl),
  }))
}

// useEvalJudges is the agent tools that can judge a model scorer, with
// their blindness, for the judge picker (LEG-931). They change only with a
// new Legato, so they are read once.
export function useEvalJudges() {
  const { baseUrl } = useServer()
  return queryState(useQuery<EvalJudge[], Error>({
    queryKey: queryKeys.evalJudges(baseUrl),
    queryFn: () => fetchEvalJudges(baseUrl),
    staleTime: Infinity,
  }))
}

// useWorkflowRuns is the newest runs, without those an eval started unless
// trials is on (the Runs tab's Eval trials filter, LEG-923).
export function useWorkflowRuns(trials = false) {
  const { baseUrl } = useServer()
  return queryState(useQuery<WorkflowRun[], Error>({
    queryKey: trials ? queryKeys.workflowRunsWithTrials(baseUrl) : queryKeys.workflowRuns(baseUrl),
    queryFn: () => fetchWorkflowRuns(baseUrl, trials),
  }))
}

// useWorkflowStats is each workflow's newest run and its last 7 days.
export function useWorkflowStats() {
  const { baseUrl } = useServer()
  const now = new Date(useNow(60_000))
  const day = `${now.getFullYear()}-${now.getMonth() + 1}-${now.getDate()}`
  return queryState(useQuery<WorkflowStats, Error>({
    queryKey: queryKeys.workflowStats(baseUrl, day),
    queryFn: () => fetchWorkflowStats(baseUrl),
  }))
}

export function useWorkflowRun(id: string) {
  const { baseUrl } = useServer()
  return queryState(useQuery<WorkflowRunView, Error>({
    queryKey: queryKeys.workflowRun(baseUrl, id),
    queryFn: () => fetchWorkflowRun(baseUrl, id),
    enabled: Boolean(id),
  }))
}

// useWorkflowRunsOf is one workflow's newest runs, limit of them.
export function useWorkflowRunsOf(name: string, limit: number) {
  const { baseUrl } = useServer()
  return queryState(useQuery<WorkflowRun[], Error>({
    queryKey: queryKeys.workflowRunsOf(baseUrl, name),
    queryFn: () => fetchWorkflowRunsOf(baseUrl, name, limit),
    enabled: Boolean(name),
  }))
}
