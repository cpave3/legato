// What a run's workflow graph shows of the run: the run page and the agents
// graph's run panel draw it from here, so the two never disagree.
import { useMemo } from "react"
import type { WorkflowRunView } from "../lib/workflow"
import type { GraphNodeExtra } from "../lib/workflowGraph"
import { runNodeExtras } from "../lib/workflowRunGraph"
import { runNeedsYou } from "../lib/runNeedsYou"
import { secretInputNames } from "../lib/workflowView"
import { useApprovals } from "./useApprovals"
import { useAttention } from "./useAttention"

// agentLink opens a run's agent on the agents page, which then links back.
export function agentLink(taskId: string, runId: string): string {
  return `/agents?task=${encodeURIComponent(taskId)}&workflow=${encodeURIComponent(runId)}`
}

// graphLink shows a run's agent on the agents graph, with its run's graph.
export function graphLink(taskId: string, runId: string): string {
  return `/agents?view=graph&task=${encodeURIComponent(taskId)}&workflow=${encodeURIComponent(runId)}`
}

function parseJSON(raw: string | undefined): unknown {
  // codeeval-ignore lost-errors/error-to-success: a run field that is not JSON holds no values to hide or show
  try { return JSON.parse(raw ?? "") } catch { return null }
}

// The values of a run's secret inputs, which nothing shows, even where a
// step's inputs or outputs repeat them.
export function secretValues(view: WorkflowRunView): string[] {
  const names = secretInputNames(view.run.definition_json)
  const inputs = parseJSON(view.run.inputs_json)
  if (!names.size || !inputs || typeof inputs !== "object") return []
  return [...names].map(name => (inputs as Record<string, unknown>)[name]).filter((value): value is string => typeof value === "string" && value !== "")
}

// useRunGraphExtras is the run state of each node of a run's graph, and what
// of the run needs the operator: the decisions of its work item that are its.
export function useRunGraphExtras(data: WorkflowRunView | null | undefined, now: number) {
  const approvalList = useApprovals(true).data
  const attentionList = useAttention().data
  const graph = data?.graph ?? null
  const needsYou = useMemo(() => data ? runNeedsYou(data, attentionList ?? [], approvalList, secretValues(data)) : [], [data, attentionList, approvalList])
  const extras = useMemo((): Record<string, GraphNodeExtra> | undefined => data && graph ? runNodeExtras(data, graph, now) : undefined, [data, graph, now])
  return { graph, needsYou, extras }
}
