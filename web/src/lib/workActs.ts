import { cardPath, decisionHref } from "./mission"
import { promptWorkflowStep, stopTaskAgent, workflowStepAction } from "./workflow"
import { send, WorkItemsError, type WorkActOn, type WorkChoice, type WorkDecision, type WorkItem } from "./workItems"

// Acting on a decision (LEG-745): a press reads first (POST …/act), and what
// is done is done where its thread does it: GitHub's page, or that thread's
// own endpoints. See docs/ai/work-items.md § Acting.

const itemPath = (taskId: string) => `/api/work-items/${encodeURIComponent(taskId)}`

export interface WorkActed { decision: WorkDecision; item: WorkItem }

// actOn presses a decision; null from a server that has no act, where nothing
// is read first.
export async function actOn(baseUrl: string, item: WorkItem, decision: WorkDecision, how: { choice?: string; check?: boolean } = {}): Promise<WorkActed | null> {
  try {
    return await send(baseUrl, "POST", `${itemPath(item.task_id)}/act`, { decision: decision.id, revision: item.revision ?? 0, verb: decision.verb, ...how }) as WorkActed
  } catch (cause) {
    if (cause instanceof WorkItemsError && cause.status === 404 && cause.message === "not_found") return null
    throw cause
  }
}

// takeBackAct takes back a press whose choice could not be made.
export function takeBackAct(baseUrl: string, taskId: string, id: number) {
  return send(baseUrl, "DELETE", `${itemPath(taskId)}/act/${id}`)
}

export interface WorkPark { key: string; stops: { act: string; id: string; label: string }[]; confirm: string; parked: boolean }

// parkWorkItem lists what parking an item stops; with the word that came with
// the list, it parks it.
export function parkWorkItem(baseUrl: string, taskId: string, reason: string, confirm?: string) {
  return send(baseUrl, "POST", `${itemPath(taskId)}/park`, confirm ? { reason, confirm } : { reason }) as Promise<WorkPark>
}

// canPark says an item has something to park here.
export function canPark(item: WorkItem): boolean {
  return !item.worker && item.state !== "done" && item.state !== "parked"
}

// pullNumber is the number of the pull request a decision opens.
export function pullNumber(decision: WorkDecision): string {
  return /\/pull\/(\d+)/.exec(decision.target)?.[1] ?? ""
}

// How a decision is taken: on GitHub, by one of its choices, by an answer, or
// on the page of Legato it opens ("go").
export type DecisionWay = "github" | "decide" | "answer" | "go"

const onGitHub = ["merge", "review"]
const answers = ["question", "approval"]
const decides = ["stuck_review", "stall", "cycle", "gate", "manual_step"]

export function decisionWay(item: WorkItem, decision: WorkDecision): DecisionWay {
  const href = decisionHref(item, decision)
  if (href && "external" in href && onGitHub.includes(decision.kind)) return "github"
  // What is taken on its worker is done there.
  return item.worker ? "go" : wayHere(decision)
}

function wayHere({ kind, choices = [], on = {} }: WorkDecision): DecisionWay {
  if (answers.includes(kind)) return on.id ? "answer" : "go"
  return decides.includes(kind) && (choices.length > 0 || on.step) ? "decide" : "go"
}

// How a choice is taken: it opens a page, clears a declared wait, is asked
// about first, or is done at once.
export type ChoiceWay = { way: "open"; path: string } | { way: "external"; href: string } | { way: "clear"; id: number } | { way: "ask" } | { way: "now" }

const asks = ["message", "end", "stop", "stop_agent", "retry"]
const onStep = ["another_pass", "watch_again", "message", "end", "skip", "stop", "prompt", "retry"]

export function choiceWay(item: WorkItem, decision: WorkDecision, choice: WorkChoice): ChoiceWay {
  const clears = /^clear_condition:(\d+)$/.exec(choice.id)
  if (clears) return { way: "clear", id: Number(clears[1]) }
  if (takenHere(choice.id, decision.on ?? {})) return { way: asks.includes(choice.id) ? "ask" : "now" }
  const task = choice.id === "open_agent" && decision.on?.task_id
  if (task) return { way: "open", path: `/agents?task=${encodeURIComponent(task)}` }
  const href = decisionHref(item, decision)
  if (href && "external" in href) return { way: "external", href: href.external }
  return { way: "open", path: href?.path ?? cardPath(item.task_id) }
}

// takenHere says a choice has what it is taken on. Stopping by task stops its
// main agent, and no other slot's.
function takenHere(choice: string, on: WorkActOn): boolean {
  if (choice === "stop_agent") return !!on.task_id && ["", "main"].includes(on.slot ?? "")
  return onStep.includes(choice) && !!on.run_id && !!on.step
}

// sendChoice takes a choice by the endpoint its thread has for it.
export function sendChoice(baseUrl: string, decision: WorkDecision, choice: string, text?: string): Promise<unknown> {
  const on = decision.on ?? {}
  if (choice === "stop_agent") return stopTaskAgent(baseUrl, on.task_id ?? "")
  if (choice === "prompt") return promptWorkflowStep(baseUrl, on.run_id ?? "", on.step ?? "")
  return workflowStepAction(baseUrl, on.run_id ?? "", on.step ?? "", choice, text)
}

// openTab opens an address in a tab of its own, which knows nothing of this
// page; false when the browser refused it.
export function openTab(href: string): boolean {
  const tab = window.open(href, "_blank")
  if (!tab) return false
  tab.opener = null
  return true
}
