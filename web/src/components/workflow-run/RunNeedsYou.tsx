// The decisions of the run's work item, above its graph.
import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useApprovals } from "../../hooks/useApprovals"
import { useServer } from "../../hooks/useServer"
import { executeAttentionAction, type AttentionItem } from "../../lib/attention"
import { reasonText } from "../../lib/nativeAgentView"
import { queryKeys } from "../../lib/query"
import { type RunNeedsYouRow, type RunRowStep } from "../../lib/runNeedsYou"
import { anotherReviewPass, promptWorkflowStep, retryWorkflowStep, triggerWorkflowStep, workflowStepAction, type WorkflowStepRun } from "../../lib/workflow"
import { stepPathOf } from "../../lib/workflowRunTree"
import { cn } from "../../lib/utils"
import { ApprovalCard } from "../approvals/ApprovalTray"
import { ManualWorkflowStepAction } from "../ManualWorkflowStepAction"
import { NeedsYouRow } from "../needsYou/NeedsYouRow"
import { DockCard } from "../workflow-canvas/DockCard"
import { cardTitle } from "../workflow-canvas/canvasStyles"

// CleanupControl is a worktree removal's own button in a Needs you row: the
// same controls as the Now panel, which ask first, show the path and offer
// force, so the row never removes a worktree without asking.
function CleanupControl({ run, steps, runId, refresh }: { run: RunRowStep; steps: WorkflowStepRun[]; runId: string; refresh: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const step = steps.find(item => stepPathOf(item) === run.step)
  if (!step) return null
  return <div className="mt-1.5 flex flex-wrap items-center gap-2" onClick={event => event.stopPropagation()}>
    <ManualWorkflowStepAction step={step} onTrigger={async force => { await triggerWorkflowStep(baseUrl, runId, stepPathOf(step), force); await refresh() }} />
  </div>
}

// stepCall is the call a row's action makes on its run's step, if it is
// one the step takes.
function stepCall({ baseUrl, runId }: { baseUrl: string; runId: string }, row: RunRowStep, actionId: string, text?: string): (() => Promise<unknown>) | undefined {
  const step = row.step
  // A review-loop step's actions all go through the step's action route,
  // and so does a gate's choice.
  if (row.stepActions) return () => workflowStepAction(baseUrl, runId, step, actionId, text)
  if (actionId.startsWith("choose:")) return () => workflowStepAction(baseUrl, runId, step, actionId)
  const calls: Record<string, () => Promise<unknown>> = {
    start: () => triggerWorkflowStep(baseUrl, runId, step, false),
    prompt: () => promptWorkflowStep(baseUrl, runId, step),
    retry: () => retryWorkflowStep(baseUrl, runId, step, false),
    another_pass: () => anotherReviewPass(baseUrl, runId, step),
    skip: () => workflowStepAction(baseUrl, runId, step, "skip"),
    stop: () => workflowStepAction(baseUrl, runId, step, "stop"),
  }
  return calls[actionId]
}

// attentionCall is an action of an item that is not of a step of this run,
// done as Attention does it.
function attentionCall(baseUrl: string, item: AttentionItem, actionId: string, text?: string): () => Promise<unknown> {
  const confirmed = item.actions?.find(each => each.id === actionId)?.requires_confirmation ?? false
  return () => executeAttentionAction(baseUrl, item.id, actionId, item.source_revision, text === undefined ? { confirmed } : { confirmed, text })
}

function rowStep(rows: RunNeedsYouRow[], item: AttentionItem): RunRowStep | undefined {
  const row = rows.find(each => each.kind === "item" && each.item.id === item.id)
  return row?.kind === "item" && row.run?.step ? row.run : undefined
}

// useRowActions does a row's action, one at a time, and refreshes the run
// and Attention after.
function useRowActions(rows: RunNeedsYouRow[], runId: string, refresh: () => Promise<void>) {
  const { baseUrl } = useServer()
  const queryClient = useQueryClient()
  const [pending, setPending] = useState<string | null>(null)
  const [error, setError] = useState("")
  const act = async (item: AttentionItem, call: () => Promise<unknown>) => {
    setPending(item.id)
    setError("")
    try {
      await call()
      await Promise.all([refresh(), queryClient.invalidateQueries({ queryKey: queryKeys.attention(baseUrl) })])
    } catch (reason) {
      setError(reasonText(reason))
    } finally {
      setPending(null)
    }
  }
  const onAction = (item: AttentionItem, actionId: string, text?: string) => {
    const step = rowStep(rows, item)
    const call = step ? stepCall({ baseUrl, runId }, step, actionId, text) : attentionCall(baseUrl, item, actionId, text)
    if (call) void act(item, call)
  }
  return { onAction, pending, error }
}

// NeedsYouList is the decisions of the work item that are this run's, drawn
// with the Attention rail's own approval card and row, above the graph. A
// click on a row shows its node. A decision has no dismiss.
export function NeedsYouList({ rows, steps, runId, refresh, onFocus, card }: { rows: RunNeedsYouRow[]; steps: WorkflowStepRun[]; runId: string; refresh: () => Promise<void>; onFocus: (node: string | null) => void; card?: { folded: boolean; onFold: () => void } }) {
  const approvals = useApprovals(false)
  const { onAction, pending, error } = useRowActions(rows, runId, refresh)
  if (rows.length === 0) return null
  const list = <div className={cn("grid gap-2", !card && "md:grid-cols-2")}>
    {rows.map(row => <div key={row.kind === "approval" ? row.approval.id : row.item.id} data-run-row="" className="cursor-pointer" onClick={event => {
      // A tap on the row shows its step; one on a control in it (a button,
      // a link, Reply…'s field) is that control's alone.
      if ((event.target as Element).closest("button, a, input, textarea, select, label, [role=dialog]")) return
      onFocus(row.node)
    }}>
      {row.kind === "approval"
        ? <ApprovalCard approval={row.approval} focused={false} onDone={async () => { await approvals.refresh(); await refresh() }} />
        : <NeedsYouRow item={row.item} onAction={onAction} pending={pending === row.item.id} />}
      {row.kind === "item" && row.run?.control && <CleanupControl run={row.run} steps={steps} runId={runId} refresh={refresh} />}
    </div>)}
  </div>
  const errorLine = error && <p role="alert" className="mb-2 text-[13px] text-lw-error">{error}</p>
  const count = <span className="font-medium text-lw-faint">{rows.length}</span>
  if (card) return <DockCard label="Needs you" folded={card.folded} onFold={card.onFold}
    heading={<h2 className={cn(cardTitle, "text-lw-needs")}>Needs you{count}</h2>}>
    <div className="px-3 pb-3">{errorLine}{list}</div>
  </DockCard>
  return <section aria-label="Needs you" className="mt-5">
    <h2 className="mb-2 flex items-baseline gap-2 text-xs font-semibold uppercase tracking-wide text-lw-needs">Needs you{count}</h2>
    {errorLine}
    {list}
  </section>
}
