import { ENDED } from "./agent"
import { REEVE_ENTRIES, type Agent, type ConversationResult, type Instance } from "./legato"
import { heard } from "./reeve"
import type { App } from "./context"
import { listening, took, tookFeed, type AgentView, type QuestionsView, type ReeveView, type State, type View } from "./state"

// Reads what is in front: the list of Legatos, or the one open.
export async function readInFront(app: App): Promise<void> {
  if (app.state.view.kind === "picker") await readInstances(app)
  else await readInstance(app)
}

// Opens a Legato's list of agents, read afresh.
export async function openInstance(app: App, chosen: Instance): Promise<void> {
  app.state.open(chosen, true)
  await app.show()
  await readInstance(app)
  return app.show()
}

// Back to the picker, saying why when the open Legato has gone, and reads
// the list again.
export async function toPicker(app: App, why?: string): Promise<void> {
  const { state } = app
  if (listening(state.view)) await app.microphone.stop()
  state.instance = undefined
  state.picker.leftBecause = why
  state.view = { kind: "picker" }
  await app.show()
  await readInstances(app)
}

async function readInstances(app: App): Promise<void> {
  const { state } = app
  const { picker } = state
  const answer = await app.legato.instances()
  if (state.view.kind !== "picker") return
  picker.read = true
  if (!answer.ok) {
    picker.problem = answer.problem
    return
  }
  const first = !picker.listed
  picker.listed = true
  picker.problem = undefined
  picker.instances = answer.instances
  picker.at = new Date()
  if (first && answer.instances.length === 1) {
    state.open(answer.instances[0], false)
    await readInstance(app)
  }
}

// The open Legato: the list always, and the open conversation.
export async function readInstance(app: App): Promise<void> {
  const { state, legato } = app
  const at = state.instance
  if (!at) return
  // The agents, the approvals and the open conversation are read at once, so
  // one slow call holds back none of the others.
  const open = followed(state.view)
  const reeve = state.reeve()
  const [answer, waiting, read] = await Promise.all([legato.agents(at.id), legato.approvals(at.id), open && readOpen(app, open)])
  if (state.instance !== at) return
  if (!answer.ok && answer.gone) return toPicker(app, answer.problem)
  state.tookAgents(answer)
  // The approvals waiting; the last list stays when a read fails.
  if (waiting.ok) state.approvals = waiting.approvals
  leaveDecided(state)
  // Answers given to a request that has left the list go with it.
  if (waiting.ok) state.drafts.keepOnly(state.approvals)
  if (state.view.kind === "questions") await settleQuestions(app, state.view)
  if (answer.ok) followAgent(state)
  if (open && state.view === open) return settleOpen(app, open, read, reeve)
}

function readOpen(app: App, open: AgentView | ReeveView): Promise<ConversationResult | undefined> {
  return open.kind === "reeve" ? reeveRead(app) : app.legato.conversation(app.state.at, open.agent.task_id)
}

// The open conversation after a read. The Reeve's chat read the Reeve the last
// list had, and reads again should this list name another.
async function settleOpen(app: App, open: AgentView | ReeveView, read: ConversationResult | undefined, reeve: Agent | undefined): Promise<void> {
  if (open.kind === "reeve" && app.state.reeve()?.task_id !== reeve?.task_id) read = await reeveRead(app)
  if (read && !read.ok && read.gone) return toPicker(app, read.problem)
  if (open.kind === "reeve") settleReeve(open, read)
  else tookFeed(open, read)
}

// The view whose conversation a read follows: none while a message is
// dictated over it.
function followed(view: View): AgentView | ReeveView | undefined {
  return (view.kind === "agent" || view.kind === "reeve") && !view.dictation ? view : undefined
}

// An approval decided somewhere else meanwhile is left, unless the glasses'
// own decision is under way or done.
function leaveDecided(state: State): void {
  const { view } = state
  if (view.kind !== "approval") return
  const step = view.decision?.step
  if (step === "deciding" || step === "done") return
  if (!state.approvals.some((a) => a.id === view.approval.id)) state.view = view.back
}

// The open agent as listed now; one Legato no longer lists as running has
// ended, and says so rather than the state it had.
function followAgent({ view, agents }: State): void {
  if (view.kind !== "agent") return
  view.agent = agents.find((a) => a.task_id === view.agent.task_id) ?? { ...view.agent, status: ENDED }
}

// A questions view after a read: the question open is gone once its request
// leaves the list, unless the glasses' own answer to it is being sent or
// was; with none open, the first that came is shown.
async function settleQuestions(app: App, v: QuestionsView): Promise<void> {
  if (v.reading) return
  if (!v.approval) return showFirst(app.state, v)
  const id = v.approval.id
  const now = app.state.approvals.find((a) => a.id === id)
  if (now) {
    v.approval = now
    return
  }
  const step = v.sending?.step
  if (v.gone || step === "sending" || step === "sent") return
  if (listening(v)) await app.microphone.stop()
  v.gone = true
  v.card = undefined
  v.dictation = undefined
  v.sending = undefined
}

function showFirst(state: State, v: QuestionsView): void {
  const first = state.asked()[0]
  if (!first) return
  v.approval = first.approval
  v.part = first.part
}

// Reads an agent's conversation into its view, and shows it while that is
// still in front.
export async function showFeed(app: App, v: AgentView): Promise<void> {
  took(v, await app.legato.conversation(app.state.at, v.agent.task_id))
  if (app.state.view === v) await app.show()
}

// The Reeve's conversation, when it is running; the message just sent is let
// go once the conversation has it.
export async function readReeve(app: App, open: ReeveView): Promise<void> {
  settleReeve(open, await reeveRead(app))
}

async function reeveRead({ state, legato }: App): Promise<ConversationResult | undefined> {
  const reeve = state.reeve()
  return reeve ? await legato.conversation(state.at, reeve.task_id, REEVE_ENTRIES) : undefined
}

function settleReeve(open: ReeveView, read: ConversationResult | undefined): void {
  took(open, read)
  if (open.pending && heard(open.read, open.pending)) open.pending = undefined
}
