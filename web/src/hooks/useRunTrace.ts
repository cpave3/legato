// A run's trace for its page (LEG-910): read once, shown in each step's row
// and panel through RunTraceContext.
import { createContext, useMemo } from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { fetchRunTrace, type StepTrace } from "../lib/evalTrace"
import { queryKeys } from "../lib/query"
import type { WorkflowRunView } from "../lib/workflow"
import { useServer } from "./useServer"

export type TraceState = { steps: Map<string, StepTrace>; loading: boolean; error: string | null }

export const RunTraceContext = createContext<TraceState | null>(null)

const live = new Set(["running", "waiting", "suspended"])

// useRunTrace reads the run's trace, again whenever its attempts change and
// every 30 seconds while it runs (tokens and time grow inside an attempt).
export function useRunTrace(runId: string, view: WorkflowRunView | null): TraceState {
  const { baseUrl } = useServer()
  const stamp = view ? [view.run.status, ...(view.attempts ?? []).map(a => `${a.id}:${a.status}:${a.ended_at ?? ""}`)].join("|") : ""
  const query = useQuery({
    queryKey: queryKeys.workflowRunTrace(baseUrl, runId, stamp),
    queryFn: () => fetchRunTrace(baseUrl, runId),
    enabled: Boolean(runId && view),
    placeholderData: keepPreviousData,
    refetchInterval: view && live.has(view.run.status) ? 30_000 : false,
  })
  const steps = useMemo(() => new Map((query.data?.steps ?? []).map(step => [step.path, step])), [query.data])
  return { steps, loading: query.isPending, error: query.error && !query.data ? query.error.message : null }
}
