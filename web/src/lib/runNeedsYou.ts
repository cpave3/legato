// What a workflow run waits on the operator for: the decisions of its work
// item that are this run's, as the state engine has them (view.work), drawn
// as the Attention rail's items. Nothing here says whether the run needs the
// operator; it finds each decision's step and the page's own controls for it.
import type { Approval } from "./approvals"
import type { AttentionAction, AttentionItem } from "./attention"
import type { CardDecision } from "./card-work-types"
import type { GateDetails, ReviewRunDetails, WorkflowRunView, WorkflowStepRun } from "./workflow"
import { checkLabel } from "./mission"
import { reviewLoopActionLabels, reviewLoopSteps } from "./reviewLoopActions"
import { stepPathOf } from "./workflowRunTree"
import { templatePath } from "./workflowRunGraph"

// topNode is the graph node a step's path is drawn in: a loop's pass's
// step in its own node, inside its loop's (graph version 2, LEG-484).
const topNode = (path: string) => `step:${templatePath(path)}`

// The actions of the rows only the run knows; the run page carries them out.
// skip and stop are a paused step's; choose:<option> a gate's. A review
// loop's waiting step also takes watch_again, end and message (with its
// text).
export type RunActionId = "start" | "prompt" | "retry" | "another_pass" | "skip" | "stop" | "watch_again" | "end" | "message" | `choose:${string}`

// The step a run row acts on. A worktree removal has no plain button in the
// row: control names the page's existing control for it, which asks first,
// shows the path and offers force. stepActions says every action of the row
// goes through the step's action route (a review-loop step's).
export type RunRowStep = { step: string; control?: "trigger"; stepActions?: boolean }

export type RunNeedsYouRow =
  | { kind: "item"; item: AttentionItem; node: string | null; run?: RunRowStep }
  | { kind: "approval"; approval: Approval; node: string | null }

const execute = (id: RunActionId, label: string, intent?: string) => ({ id, label, kind: "execute" as const, intent })

// reviewLoopAction is how a row offers one of a review loop's actions. End
// asks first: a stewarded loop's ends the steward (outcome ended), any
// other's ends a stuck review (outcome stuck).
function reviewLoopAction(id: string, label: string, steward: boolean, primary: boolean): AttentionAction {
  const intent = primary ? "primary" : undefined
  if (id === "message") return { id, label, kind: "execute", requires_text: true }
  if (id !== "end") return { ...execute(id as RunActionId, label, intent) }
  return { ...execute("end", label, intent), requires_confirmation: true, confirmation: steward
    ? "End the steward? The review loop ends with outcome ended: nothing watches the pull requests after, legato-reviews' approval stays on GitHub as it is, and the run goes on to its next step."
    : "End the review loop as stuck? The run goes on to its next step." }
}

// The icon of a decision's row, by its kind.
const signals: Record<string, string> = {
  gate: "workflow_gate", manual_step: "workflow_manual_gate", stuck_review: "workflow_review_stuck", stall: "workflow_waiting_agent", brief: "workflow_review_brief",
  merge: "workflow_merge_waiting", review: "workflow_merge_waiting", plan: "plan_decision", approval: "approval",
}

// The old inline review step.
const inlineReview = "github.pr.review_passes"

// What of a stall's choices the page can do at its step: a step has no route
// to fail it.
const stallActions = new Set(["prompt", "retry", "skip", "stop"])

interface Offer {
  actions: AttentionAction[]
  run?: RunRowStep
}

type Offering = (view: WorkflowRunView, d: CardDecision, step: WorkflowStepRun) => Offer | null

// The page's controls at a decision's step, by its kind; null for none there.
const offerings: Record<string, Offering | undefined> = {
  gate: (view, _d, step) => {
    const path = stepPathOf(step)
    const options = (view.details?.[path] as GateDetails | undefined)?.options ?? []
    return { run: { step: path }, actions: options.map((option, i) => execute(`choose:${option}`, option, i === 0 ? "primary" : undefined)) }
  },
  manual_step: (_view, _d, step) => {
    const cleanup = step.executor_type === "worktree.remove"
    return cleanup ? { run: { step: stepPathOf(step), control: "trigger" }, actions: [] } : { run: { step: stepPathOf(step) }, actions: [execute("start", "Start", "primary")] }
  },
  stuck_review: (view, d, step) => {
    const takes = loopDetails(view, step)?.actions
    const inline = step.executor_type === inlineReview
    const choices = inline ? [{ id: "another_pass", label: reviewLoopActionLabels.another_pass }] : d.choices ?? []
    return loopOffer(view, step, choices.filter(choice => !takes || takes.some(id => id === choice.id)))
  },
  stall: (view, d, step) => {
    // What a step waiting on its review loop takes now is the server's to say.
    if (step.status === "waiting" && reviewLoopSteps.has(step.executor_type)) return loopOffer(view, step, (loopDetails(view, step)?.actions ?? []).map(id => ({ id, label: reviewLoopActionLabels[id] ?? id })))
    const choices = (d.choices ?? []).filter(choice => stallActions.has(choice.id))
    return choices.length === 0 ? null : { run: { step: stepPathOf(step) }, actions: choices.map((choice, i) => execute(choice.id as RunActionId, choice.label, i === 0 ? "primary" : undefined)) }
  },
}

function loopDetails(view: WorkflowRunView, step: WorkflowStepRun): ReviewRunDetails | undefined {
  return view.details?.[stepPathOf(step)] as ReviewRunDetails | undefined
}

// loopOffer is some actions of a step that waits on its review loop. The old
// inline step takes another pass alone, by its own route.
function loopOffer(view: WorkflowRunView, step: WorkflowStepRun, choices: { id: string; label: string }[]): Offer {
  const path = stepPathOf(step)
  if (step.executor_type === inlineReview) {
    return { run: { step: path }, actions: choices.filter(choice => choice.id === "another_pass").map(choice => execute("another_pass", choice.label, "primary")) }
  }
  const steward = Boolean(loopDetails(view, step)?.steward)
  return { run: { step: path, stepActions: true }, actions: choices.map((choice, i) => reviewLoopAction(choice.id, choice.label, steward, i === 0)) }
}

// offerOf is the page's controls for a decision; one it has none for opens
// where the engine says, unless that is this page. One that is last known is
// only checked, never taken here.
function offerOf(view: WorkflowRunView, d: CardDecision, step: WorkflowStepRun | undefined): Offer {
  const offer = !d.last_known && step && offerings[d.kind]?.(view, d, step)
  if (offer) return offer
  const here = d.target === `/workflows/runs/${view.run.id}`
  const open = d.last_known ? { label: checkLabel({ decision: d }) } : { label: d.verb, intent: "primary" }
  return { actions: here ? [] : [{ id: "open", kind: "navigate", href: d.target, ...open }] }
}

// gateOf is what a gate's step asks, nothing of another decision.
function gateOf(view: WorkflowRunView, d: CardDecision, step: WorkflowStepRun | undefined): Partial<GateDetails> {
  return (d.kind === "gate" && step && view.details?.[stepPathOf(step)] as GateDetails | undefined) || {}
}

function rowOf(view: WorkflowRunView, d: CardDecision, hide: (text: string) => string): RunNeedsYouRow {
  const step = (view.steps ?? []).find(each => stepPathOf(each) === d.run?.step)
  const { actions, run } = offerOf(view, d, step)
  const gate = gateOf(view, d, step)
  const at = d.since ?? view.run.created_at
  return { kind: "item", node: step ? topNode(stepPathOf(step)) : null, run, item: {
    id: `run:${view.run.id}:${d.id}`, producer: "run", signal_kind: signals[d.kind] ?? "operator_question", source_key: d.id, source_revision: "",
    task_id: view.work?.item?.task_id, title: hide(gate.title || d.reason || d.verb), reason: hide([d.last_known ? "Last known" : "", gate.body ?? ""].filter(Boolean).join(" · ")), category: "workflow", urgency: "normal",
    navigation: { kind: "workflow_run", target: view.run.id }, actions, status: "open", created_at: at, updated_at: at,
  } }
}

// The kinds that are asked of the operator by an approval or an agent's item,
// whose thread is that one's. What an agent asks at its prompt has neither: its
// Attention item is the work's (its source key this decision's ID), and the
// row is the run's. Any other's thread can be another item's key:
// the workflows producer's of a step is a gate's and a manual step's.
const askedKinds = new Set(["question", "approval"])

// thread is what a decision is of: its ID without its kind.
const thread = (d: CardDecision) => d.id.slice(d.kind.length + 1)

// runNeedsYou is the rows of a run's Needs you list, each with the node of the
// graph it belongs to (step:<path>). What is asked is drawn as the rail draws
// it: an approval by its card, an agent's item by its own actions. secrets are
// the values of the run's secret inputs, hidden in every reason.
export function runNeedsYou(view: WorkflowRunView, attention: AttentionItem[], approvals: Approval[], secrets: string[] = []): RunNeedsYouRow[] {
  const hide = (text: string) => secrets.reduce((current, secret) => current.split(secret).join("••••••"), text)
  return (view.work?.decisions ?? []).map(d => {
    const row = rowOf(view, d, hide)
    if (d.last_known || !askedKinds.has(d.kind)) return row
    const approval = approvals.find(each => each.id === thread(d))
    if (approval) return { kind: "approval", approval, node: row.node }
    const item = attention.find(each => each.status === "open" && !["approvals", "workflows", "work"].includes(each.producer) && each.source_key === thread(d))
    return item ? { kind: "item", item, node: row.node } : row
  })
}
