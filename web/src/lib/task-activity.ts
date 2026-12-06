import { apiFetch } from "./api"
import { legatoHref, type LegatoNavigationKind } from "./navigation"

export type TaskReview={id:string;task_id:string;name:string;status:string;updated_at:string}
export type TaskPlan={id:string;task_id:string;name:string;title:string;summary:string;status:string;updated_at:string;kind?:string;latest_revision?:number}
export type TaskWorkflowArtifact={id:string;output_key:string;original_path?:string;media_type:string;size_bytes:number;created_at:string}
export type TaskWorkflowRun={run:{id:string;workflow_title:string;workflow_name:string;status:string;created_at:string;started_at?:string;completed_at?:string;current_step_id?:string;parent_run_id?:string;parent_step_path?:string;error?:string;needs_attention?:boolean;attention_reason?:string;attention_last_known?:boolean;waiting_at?:"gate"|"manual"|"paused"|"";output_warning?:string;steps?:{step_id:string;title:string;status:string;trigger?:string}[]|null};workflow?:string;artifacts:TaskWorkflowArtifact[]}

/** A workflow run as Related work draws it: in a tree of the runs that started each other. */
export interface RelatedRun {
  id: string
  // The run's own title, and its workflow's.
  title: string
  workflow: string
  status: string
  created_at: string
  started_at?: string
  completed_at?: string
  current_step_id?: string
  parent_run_id?: string
  parent_step_path?: string
  error?: string
  needs_attention?: boolean
  attention_reason?: string
  attention_last_known?: boolean
  waiting_at?: "gate" | "manual" | "paused" | ""
  output_warning?: string
  steps?: { step_id: string; title: string; status: string; trigger?: string }[] | null
}
export type TaskDesign={id:string;name:string;title:string;status:string;revision:number;updated_at:string}
// A write to a knowledge page: an agent's (agent_tool), a workflow step's
// (run_id, step_id), or both; at is RFC 3339.
export type TaskKnowledgeWrite={kind:"create"|"edit"|"append"|"replace";at:string;agent_tool?:string;execution_id?:string;run_id?:string;step_id?:string}
// A knowledge page the task wrote. gone: no longer at its path, or under a
// root that is not the knowledge root now (and then url is "").
export type TaskKnowledgePage={path:string;url:string;gone:boolean;writes:TaskKnowledgeWrite[]}
export type TaskActivity={reviews:TaskReview[]|null;plans:TaskPlan[]|null;workflow_runs:TaskWorkflowRun[]|null;designs?:TaskDesign[]|null;knowledge?:TaskKnowledgePage[]}

export async function fetchTaskActivity(baseUrl:string,taskId:string):Promise<TaskActivity>{
  const response=await apiFetch(baseUrl,`/api/tasks/${encodeURIComponent(taskId)}/activity`)
  if(!response.ok)throw new Error(await response.text())
  return response.json()
}

/** A normalized, domain-tagged item the related-work strip can render. */
export interface RelatedWorkItem {
  kind: LegatoNavigationKind
  id: string
  title: string
  status: string
  href: string
  // A design's revision.
  revision?: number
  // A workflow run's place among the runs, its steps and its state.
  run?: RelatedRun
}

// The order a task's designs are listed in: one that waits for a decision
// first, then those the agent works on, then those decided for good.
const DESIGN_ORDER: Record<string, number> = { proposed: 0, changes_requested: 1, approved: 2 }
const designRank = (status: string) => DESIGN_ORDER[status] ?? 3

const emptyActivity = (): TaskActivity => ({ reviews: [], plans: [], workflow_runs: [] })

/** Projects the raw task-activity response into a flat list of linkable items. */
export function toRelatedWork(activity: TaskActivity): RelatedWorkItem[] {
  // Array.prototype.sort is stable, so each rank keeps the newest first.
  const designs = [...(activity.designs ?? [])].sort((a, b) => designRank(a.status) - designRank(b.status))
  const entries: Omit<RelatedWorkItem, "href">[] = [
    ...(activity.plans ?? []).map((plan) => ({ kind: "plan" as const, id: plan.id, title: plan.title || plan.name, status: plan.status })),
    ...designs.map((design) => ({ kind: "design" as const, id: design.id, title: design.title || design.name, status: design.status, revision: design.revision })),
    ...(activity.reviews ?? []).map((review) => ({ kind: "review" as const, id: review.id, title: review.name || "Default review", status: review.status })),
    ...(activity.workflow_runs ?? []).map(({ run, workflow }) => ({
      kind: "workflow_run" as const, id: run.id, title: run.workflow_title, status: run.status,
      run: {
        id: run.id, title: run.workflow_title, workflow: workflow || run.workflow_name, status: run.status,
        created_at: run.created_at, started_at: run.started_at, completed_at: run.completed_at,
        current_step_id: run.current_step_id, parent_run_id: run.parent_run_id, parent_step_path: run.parent_step_path,
        error: run.error, needs_attention: run.needs_attention, attention_reason: run.attention_reason,
        attention_last_known: run.attention_last_known, waiting_at: run.waiting_at, output_warning: run.output_warning, steps: run.steps,
      },
    })),
  ]
  return entries.flatMap((entry) => {
    const href = legatoHref({ kind: entry.kind, target: entry.id })
    return href ? [{ ...entry, href }] : []
  })
}

export { emptyActivity }
