import { request, send } from "./workItems"
import type { WorkItem, WorkSource } from "./workItems"
import type { PullStatus } from "./pullStatus"

// One work item as the state engine serves it (GET /api/work-items/{id}):
// its page draws what it says, in the words it gives, and works out no
// state. See docs/ai/work-items.md § API.

// A fact in words; at when it was so, or was read.
export interface WorkLine { text: string; at?: string }

export interface WorkStage { name: string; status: "done" | "now" | "ahead"; detail?: string; at?: string }

export interface WorkPass { pass: number; state: string; verdict?: string; line?: string; started_at?: string; ended_at?: string }

export interface WorkLayer { number: number; state?: string; clean_head?: string; task?: string; approved?: boolean }

export interface WorkLoop {
  id: string
  owner?: string
  repo: string
  open: boolean
  phase: string
  approved?: boolean
  outcome?: string
  run_id?: string
  host_task?: string
  layers?: WorkLayer[]
  passes?: WorkPass[]
}

export interface WorkStep { path: string; title?: string; status: string }

export interface WorkRun {
  id: string
  workflow: string
  title?: string
  status: string
  live?: boolean
  current_step?: string
  parent_run_id?: string
  created_at?: string
  completed_at?: string
  steps?: WorkStep[]
}

export interface WorkBrief { id: string; loop_id: string; revision: number; state: string; pending?: number; ended_at?: string; current?: boolean }

export interface WorkFacts {
  card: { key: string; title?: string; column?: string }
  loops?: WorkLoop[]
  runs?: WorkRun[]
  briefs?: WorkBrief[]
}

export interface WorkItemPR { repo: string; number: number; title?: string; url: string; status: PullStatus; waits_for?: string }

export interface WorkItemAgent {
  execution_id: string
  task_id: string
  // What opens it, while it runs or can be resumed.
  agent_id?: string
  role: string
  kind?: string
  status: string
  activity?: string
  since?: string
  ended_at?: string
  earlier?: number
}

export interface WorkItemAttention { id: string; title: string; reason?: string; tier: string; since?: string; navigation: { kind: string; target: string } }

export interface WorkStateChange { id: number; from_state: string; to_state: string; reason: string; cause: string; at: string }

export interface WorkItemView extends WorkItem {
  facts?: WorkFacts
  facts_read_at?: string
  sources: WorkSource[]
  history: WorkStateChange[]
  state_since?: string
  repos: string[]
  because?: WorkLine[]
  why: { rule: string; text: string; facts: WorkLine[] }
  lifecycle?: WorkStage[]
  prs: WorkItemPR[]
  agents: WorkItemAgent[]
  attention: WorkItemAttention[]
  cards: Record<string, { key: string; title?: string }>
}

const itemPath = (taskId: string) => `/api/work-items/${encodeURIComponent(taskId)}`

// What a server from before this page leaves out is empty.
const unsaid = { sources: [], history: [], repos: [], prs: [], agents: [], attention: [], cards: {}, conditions: [], unblocks: { count: 0, items: [] }, behind: [], why: { rule: "", text: "", facts: [] } }

export async function fetchWorkItem(baseUrl: string, taskId: string): Promise<WorkItemView> {
  return { ...unsaid, ...await request(baseUrl, itemPath(taskId)) as WorkItemView }
}

// declareCondition says what an item waits for: merged:owner/name#12,
// closed:KEY or running:KEY.
export function declareCondition(baseUrl: string, taskId: string, on: string, reason: string) {
  return send(baseUrl, "POST", `${itemPath(taskId)}/conditions`, { on, reason })
}

export function clearCondition(baseUrl: string, taskId: string, id: number) {
  return send(baseUrl, "DELETE", `${itemPath(taskId)}/conditions/${id}`)
}

// runTree is an item's runs, each child under the run that called it, in the
// order given.
export function runTree(runs: WorkRun[]): { run: WorkRun; depth: number }[] {
  const ids = new Set(runs.map((run) => run.id))
  const out: { run: WorkRun; depth: number }[] = []
  const seen = new Set<string>()
  const add = (run: WorkRun, depth: number) => {
    if (seen.has(run.id)) return
    seen.add(run.id)
    out.push({ run, depth })
    runs.filter((child) => child.parent_run_id === run.id).forEach((child) => add(child, depth + 1))
  }
  runs.filter((run) => !run.parent_run_id || !ids.has(run.parent_run_id)).forEach((run) => add(run, 0))
  return out
}

// runStep is the step a run is at, as it is titled.
export function runStep(run: WorkRun): string {
  if (!run.live) return ""
  const at = run.steps?.find((step) => step.path === run.current_step) ?? run.steps?.[run.steps.length - 1]
  return at?.title || at?.path || run.current_step || ""
}

// What a declared condition waits for, and the word it is declared by.
export const conditionKinds = [
  { predicate: "merged", label: "A pull request to merge", target: "Pull request", hint: "owner/name#12" },
  { predicate: "closed", label: "A ticket to close", target: "Ticket key", hint: "LEG-730" },
  { predicate: "running", label: "A card's work to run here", target: "Card's key", hint: "LEG-730" },
] as const

// conditionOn is a condition as it is declared; a bare #12 is of the item's
// repository when it has one alone.
export function conditionOn(predicate: string, target: string, repos: string[]): string {
  const wanted = target.trim()
  const bare = /^#?(\d+)$/.exec(wanted)
  if (predicate === "merged" && bare && repos.length === 1) return `merged:${repos[0]}#${bare[1]}`
  return `${predicate}:${wanted}`
}

// hasLinks says an item frees something, or waits for something.
export function hasLinks(item: WorkItemView): boolean {
  return item.unblocks.items.length + (item.conditions ?? []).length > 0
}
