import { useQuery } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { fetchWorkflowRun } from "../../../lib/workflow"
import { stepPathOf } from "../../../lib/workflowRunTree"
import type { WorkDecision } from "../../../lib/workItems"

// useDecisionRun is the run a decision is taken on, and its step there.
export function useDecisionRun(decision: WorkDecision, enabled = true) {
  const { baseUrl } = useServer()
  const { run_id: run = "", step: path = "" } = decision.on ?? {}
  const query = useQuery({ queryKey: [baseUrl, "workflow-run", "decision", run, path], queryFn: () => fetchWorkflowRun(baseUrl, run), enabled: enabled && run !== "", refetchOnMount: "always" })
  const step = query.data?.steps?.find((each) => stepPathOf(each) === path)
  return { ...query, step }
}
