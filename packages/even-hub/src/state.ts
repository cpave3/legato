import { agentPage, entryShift, followEntry, type Dictation, type FeedItem } from "./agent"
import type { Decision } from "./approvals"
import type { Screen, Tab } from "./glance"
import type { Agent, AgentsResult, Approval, ConversationResult, Instance } from "./legato"
import type { PickerScreen } from "./picker"
import { askedQuestions, isQuestion, questionsOf, type Asked, type Draft, type Drafts, type Sending } from "./questions"

// The picker of Legatos; a Legato's list of agents, or its counts folded
// into a row across the top (background mode); the Reeve's chat, with what was just sent
// to it (`pending`) until its conversation has it; or an agent's view, which
// shows its feed, or one entry of it in full, or a message being dictated.
// An agent's view opened from the Reeve's chat (its history) goes back there.
// A conversation as a view keeps it: the last answer, when it was read, and
// why the latest read failed when one before it worked (that one stays up).
export type Reading = { read?: ConversationResult; readAt?: Date; problem?: string }
export type ReeveView = Reading & { kind: "reeve"; dictation?: Dictation; pending?: string }
export type AgentView = Reading & {
  kind: "agent"
  agent: Agent
  entry?: FeedItem
  // Which opening of an entry this is: reads change `entry` as it follows
  // what it shows, so a press is judged against this instead.
  opened?: number
  dictation?: Dictation
  back?: ReeveView
}
// The approvals waiting; one of them, opened from that list or from an
// agent's feed (`back`), with a decision on it under way.
export type ApprovalsView = { kind: "approvals" }
export type ApprovalView = { kind: "approval"; approval: Approval; decision?: Decision; back: ApprovalsView | AgentView }
// The questions agents ask, one per screen: the `part`th question of
// `approval` (none while none waits), and inside it the `card`th card of its
// options, an answer being dictated, or its request's answers being sent.
// `gone` once the request left Legato's list while open; `reading` (the
// task) while the question an agent's feed asks (`entry`) is read, with
// `problem` when that read failed. A double tap on a question goes `back`,
// to the list or to the feed it was opened from.
export type QuestionsView = {
  kind: "questions"
  back: { kind: "list" } | AgentView
  approval?: Approval
  part: number
  card?: number
  dictation?: Dictation
  sending?: Sending
  gone?: true
  reading?: string
  entry?: FeedItem
  problem?: string
}
export type View = { kind: "picker" } | { kind: "list" } | { kind: "background" } | ReeveView | AgentView | ApprovalsView | ApprovalView | QuestionsView
// The views a message is dictated from, and those an answer is too.
export type Talking = ReeveView | AgentView
export type Speaking = Talking | QuestionsView
export const talking = (v: View): v is Talking => v.kind === "agent" || v.kind === "reeve"
export const listening = (v: View): v is Speaking => (talking(v) || v.kind === "questions") && v.dictation?.step === "listening"

// What a questions view is showing, to judge a press against.
export function questionStep(v: QuestionsView): string {
  if (v.reading) return v.problem ? "reading failed" : "reading"
  if (v.gone) return "gone"
  return v.sending?.step ?? v.dictation?.step ?? (v.card === undefined ? "question" : "options")
}

// Keeps an answer in a view, holding on to the last one that worked when
// this one failed.
export function took(v: Reading, read: ConversationResult | undefined): void {
  if (read?.ok) {
    v.read = read
    v.readAt = new Date()
    v.problem = undefined
  } else if (read && v.read?.ok) {
    v.problem = read.problem
  } else {
    v.read = read
    v.readAt = undefined
    v.problem = undefined
  }
}
export const freshness = (v: Reading) => ({ readAt: v.readAt, problem: v.problem, now: new Date() })

// Keeps an answer in an agent's view, and has an entry opened from its feed
// follow what it shows (a reply growing, a call ending), so an open entry is
// as live as the feed.
export function tookFeed(v: AgentView, read: ConversationResult | undefined): void {
  const before = v.read
  took(v, read)
  if (!v.entry || !read?.ok) return
  const shift = before?.ok ? entryShift(before.conversation, read.conversation) : undefined
  v.entry = followEntry(v.entry, agentPage(v.agent, v.read), shift)
}

// What the operator has given each question request so far, by its ID: kept
// while they swipe elsewhere, until it is sent or leaves the list.
class DraftBook {
  readonly #drafts = new Map<string, Drafts>()

  of(approval: Approval): Drafts {
    return this.#drafts.get(approval.id) ?? new Map()
  }

  get(a: Asked): Draft {
    return this.of(a.approval).get(a.question.id) ?? { chosen: [], other: "" }
  }

  set(a: Asked, draft: Draft): void {
    this.#drafts.set(a.approval.id, new Map(this.of(a.approval)).set(a.question.id, draft))
  }

  drop(id: string): void {
    this.#drafts.delete(id)
  }

  keepOnly(approvals: Approval[]): void {
    for (const id of this.#drafts.keys()) if (!approvals.some((a) => a.id === id)) this.drop(id)
  }
}

// What the app knows and shows. Only work in the queue changes it.
export class State {
  // The Legatos the Legato app listed, and when.
  picker: {
    instances?: Instance[]
    at?: Date
    // Whether a read was attempted, and whether one has worked: the only
    // Legato is opened straight away on the first list read, not on the
    // first read attempted (which fails until the glasses are paired).
    read: boolean
    listed: boolean
    // Why the list may be stale (a failed read), and why the app left the
    // Legato it had open, which stays until another is opened.
    problem?: string
    leftBecause?: string
  } = { read: false, listed: false }

  // The Legato open, and whether it was picked (so a double tap on its
  // active tab goes back to the picker) or opened as the only one (so it
  // exits).
  instance?: Instance
  picked = false

  agents: Agent[] = []
  approvals: Approval[] = []
  readonly drafts = new DraftBook()
  updatedAt?: Date
  problem?: string
  tab: Tab = "active"
  view: View = { kind: "picker" }
  // How many times an entry has been opened: each opening's number.
  openings = 0
  // The glasses' serial number and battery, from the Even app.
  readonly glasses: { sn?: string; battery?: number; charging?: boolean } = {}

  // The rows last drawn, which a press names one of.
  rows: { list: Screen["items"]; feed: FeedItem[]; legatos: PickerScreen["items"] } = { list: [], feed: [], legatos: [] }

  // The open Legato's ID, for a call to it.
  get at(): string {
    return this.instance?.id ?? ""
  }

  // Opens a Legato's list of agents, not yet read.
  open(chosen: Instance, fromPicker: boolean): void {
    this.instance = chosen
    this.picked = fromPicker
    this.picker.leftBecause = undefined
    this.agents = []
    this.updatedAt = undefined
    this.problem = undefined
    this.tab = "active"
    this.rows.list = []
    this.view = { kind: "list" }
  }

  // Keeps the agents read; the last list stays when a read fails.
  tookAgents(answer: AgentsResult): void {
    if (!answer.ok) {
      this.problem = answer.problem
      return
    }
    this.agents = answer.agents
    this.updatedAt = new Date()
    this.problem = undefined
  }

  // The Reeve's running agent, if any.
  reeve(): Agent | undefined {
    return this.agents.find((a) => a.reeve && a.status === "running")
  }

  // The questions agents ask, one each; and the rest of the approvals (a
  // question request the glasses cannot read stays with them).
  asked(): Asked[] {
    return askedQuestions(this.approvals)
  }

  permissions(): Approval[] {
    return this.approvals.filter((a) => !isQuestion(a) || !questionsOf(a).length)
  }

  // A task as a header names it: its ID and its agent's title.
  named(task: string | undefined): string {
    const title = this.agents.find((a) => a.task_id === task)?.title.trim()
    return [task, title].filter(Boolean).join(" ") || "Legato"
  }
}

// The question a questions view shows, and where it is among those waiting.
export function shownQuestion(v: QuestionsView): Asked | undefined {
  if (!v.approval) return undefined
  const questions = questionsOf(v.approval)
  const question = questions[v.part]
  return question ? { approval: v.approval, question, part: v.part, parts: questions.length } : undefined
}

export const placeOf = (list: Asked[], approval: string | undefined, part: number) =>
  list.findIndex((a) => a.approval.id === approval && a.part === part)
