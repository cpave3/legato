import { apiFetch } from "./api"
import { jsonOrNull } from "./responseBody"

export interface SwarmStartBody {
  parent_task_id: string
  working_dir: string
}

export interface SwarmWorkerActionBody {
  subtask_id: string
}

export interface SwarmMessageBody {
  task_id: string
  text: string
  urgent?: boolean
}

export interface SwarmFinishBody {
  parent_task_id: string
  summary: string
}

export interface InboxEntry {
  id: number
  subtask_id?: string
  kind: string
  worker?: string
  payload: string
  created_at: string
}

export interface PendingPlanHeader {
  parent_task_id: string
  working_dir: string
  summary: string
}

export interface PendingPlanSubtask {
  title: string
  role?: string
  agent?: string
  tier?: string
  scope?: string[]
  prompt?: string
}

export interface PendingPlanContent {
  header: PendingPlanHeader
  subtasks: PendingPlanSubtask[]
}

export interface PendingPlanData {
  parent_task_id: string
  plan_path: string
  reply_socket: string
  plan?: PendingPlanContent | null
  load_error?: string
}

export interface SwarmStatusData {
  parent: {
    id: string
    title: string
    status: string
    working_dir?: string
    active_step: number
  }
  subtasks: {
    id: string
    title: string
    description?: string
    role: string
    agent?: string
    scope_globs: string[]
    status: string
    step_index: number
    worker_agent_id?: number
    started_at?: string
    completed_at?: string
  }[]
}

async function parseError(res: Response): Promise<string> {
  const body = await jsonOrNull(res)
  return body?.error || `${res.status} ${res.statusText}`
}

export async function startSwarm(baseUrl: string, parentTaskID: string, workingDir: string): Promise<void> {
  const res = await apiFetch(baseUrl, "/api/swarm/start", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ parent_task_id: parentTaskID, working_dir: workingDir } satisfies SwarmStartBody),
  })
  if (!res.ok) throw new Error(await parseError(res))
}

export async function messageWorker(baseUrl: string, taskID: string, text: string, urgent?: boolean): Promise<void> {
  const res = await apiFetch(baseUrl, "/api/swarm/message", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ task_id: taskID, text, urgent } satisfies SwarmMessageBody),
  })
  if (!res.ok) throw new Error(await parseError(res))
}

export async function closeWorker(baseUrl: string, subtaskID: string): Promise<void> {
  const res = await apiFetch(baseUrl, "/api/swarm/close", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ subtask_id: subtaskID } satisfies SwarmWorkerActionBody),
  })
  if (!res.ok) throw new Error(await parseError(res))
}

export async function finishSwarm(baseUrl: string, parentTaskID: string, summary: string): Promise<void> {
  const res = await apiFetch(baseUrl, "/api/swarm/finish", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ parent_task_id: parentTaskID, summary } satisfies SwarmFinishBody),
  })
  if (!res.ok) throw new Error(await parseError(res))
}

export async function getSwarmStatus(baseUrl: string, parentID: string): Promise<SwarmStatusData> {
  const res = await apiFetch(baseUrl, `/api/swarm/status/${encodeURIComponent(parentID)}`)
  if (!res.ok) throw new Error(await parseError(res))
  return res.json()
}

export async function drainInbox(baseUrl: string, parentID: string): Promise<InboxEntry[]> {
  const res = await apiFetch(baseUrl, `/api/swarm/inbox/${encodeURIComponent(parentID)}`)
  if (!res.ok) throw new Error(await parseError(res))
  const data = await res.json()
  return data.entries ?? []
}

export async function peekInbox(baseUrl: string, parentID: string): Promise<InboxEntry[]> {
  const res = await apiFetch(baseUrl, `/api/swarm/inbox/${encodeURIComponent(parentID)}?peek=true`)
  if (!res.ok) throw new Error(await parseError(res))
  const data = await res.json()
  return data.entries ?? []
}

export async function getAllPendingPlans(baseUrl: string): Promise<PendingPlanData[]> {
  const res = await apiFetch(baseUrl, "/api/swarm/pending-plans")
  if (!res.ok) throw new Error(await parseError(res))
  return res.json()
}

export interface SwarmCancelBody {
  parent_task_id: string
}

export async function cancelSwarm(baseUrl: string, parentTaskID: string): Promise<void> {
  const res = await apiFetch(baseUrl, "/api/swarm/cancel", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ parent_task_id: parentTaskID } satisfies SwarmCancelBody),
  })
  if (!res.ok) throw new Error(await parseError(res))
}
