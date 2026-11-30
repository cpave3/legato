import type { Dictation, FeedItem } from "./agent"
import type { Approval } from "./legato"
import { answerOf, cardsOf, isQuestion, questionsOf, type Asked, type Draft, type Sending } from "./questions"
import { SENT_MS, later, type App } from "./context"
import type { Press, Seen } from "./gesture"
import { readInstance, showFeed } from "./reads"
import { listening, placeOf, questionStep, shownQuestion, type AgentView, type QuestionsView } from "./state"

// Opens the first question that waits, from the list.
export function openQuestions({ state, show }: App): Promise<void> {
  const first = state.asked()[0]
  state.view = { kind: "questions", back: { kind: "list" }, approval: first?.approval, part: first?.part ?? 0 }
  return show()
}

// Opens a line of a feed: what the agent asks opens its approval, or its
// question, when Legato has one. Any other line, or what Legato has no request
// for, opens in full.
export async function openLine(app: App, open: AgentView, entry: FeedItem): Promise<void> {
  const { state } = app
  if (entry.asks) {
    let request = requestAsked(app, open, entry)
    if (!request && entry.asks === "question") {
      if (!(await readAsked(app, open, entry))) return
      request = requestAsked(app, open, entry)
    }
    if (request) {
      state.view = isQuestion(request) && questionsOf(request).length ? onFirstOpen(app, request, open) : { kind: "approval", approval: request, back: open }
      return app.show()
    }
  }
  open.entry = entry
  open.opened = ++state.openings
  return app.show()
}

const requestAsked = ({ state }: App, { agent }: AgentView, { asks }: FeedItem) =>
  state.approvals.find((a) => a.task_id === agent.task_id && a.source === `agent_${asks}`)

// Reads the question an agent's feed asks when the approvals read has not
// caught it yet, and says whether it could. A failed read stays up saying why,
// and is tried again on a tap.
async function readAsked(app: App, open: AgentView, entry: FeedItem): Promise<boolean> {
  const { state } = app
  const reading: QuestionsView = { kind: "questions", back: open, part: 0, reading: open.agent.task_id, entry }
  state.view = reading
  await app.show()
  const waiting = await app.legato.approvals(state.at)
  if (state.view !== reading) return false
  if (!waiting.ok) {
    reading.problem = waiting.problem
    await app.show()
    return false
  }
  state.approvals = waiting.approvals
  state.view = open
  return true
}

// A request on its first question still unanswered.
function onFirstOpen({ state }: App, approval: Approval, back: AgentView): QuestionsView {
  const drafts = state.drafts.of(approval)
  const part = questionsOf(approval).findIndex((q) => !answerOf(q, drafts.get(q.id)).length)
  return { kind: "questions", back, approval, part: Math.max(0, part) }
}

// Questions. On a question, a swipe moves to the next or the one before
// (round from the last to the first), a tap opens its options and a double tap
// goes back. On the options, a swipe moves between them; a tap chooses one (or
// ticks it, when any may be chosen), a hold on the last dictates the
// operator's own answer, and a double tap goes back to the question. Once a
// request's questions are all answered, a tap on Send? sends them together.
// Nothing is sent on one tap.
export async function pressQuestions(app: App, v: QuestionsView, kind: Press, was: NonNullable<Seen["question"]>): Promise<void> {
  if (!sameQuestion(v, kind, was)) return
  if (kind === "double") return backOneStep(app, v)
  if (v.reading) return pressReading(app, v, kind)
  const shown = shownQuestion(v)
  if (!shown) return
  if (v.gone) return pressGone(app, v, kind)
  if (v.sending) return pressSending(app, v, v.sending, shown.approval, kind)
  if (v.dictation) return pressOwnAnswer(app, v, v.dictation, shown, kind)
  if (v.card === undefined) return pressQuestion(app, v, shown, kind)
  return pressCard(app, v, v.card, shown, kind)
}

const isSwipe = (kind: Press): kind is "up" | "down" => kind === "up" || kind === "down"
// The place a swipe moves to, round from the last to the first.
const swiped = (kind: "up" | "down", from: number, of: number) => (from + (kind === "up" ? -1 : 1) + of) % of

// A swipe moves on from wherever the last one left it; anything else is on the
// question, the card and the step shown when it came.
function sameQuestion(v: QuestionsView, kind: Press, was: NonNullable<Seen["question"]>): boolean {
  const swipe = isSwipe(kind)
  const step = questionStep(v)
  if (was.step !== step) return false
  if (!(swipe && step === "question") && (was.approval !== v.approval?.id || was.part !== v.part)) return false
  return swipe || was.card === v.card
}

async function backOneStep(app: App, v: QuestionsView): Promise<void> {
  // Answers on their way are not stopped.
  if (v.sending?.step === "sending" || v.sending?.step === "sent") return
  if (listening(v)) await app.microphone.stop()
  if (v.dictation) {
    v.dictation = undefined
  } else if (v.sending) {
    v.sending = undefined
    const shown = shownQuestion(v)
    if (shown) v.card = cardOf(shown, app.state.drafts.get(shown))
  } else if (v.card !== undefined && !v.gone) {
    v.card = undefined
  } else {
    return leave(app, v)
  }
  return app.show()
}

async function leave(app: App, v: QuestionsView): Promise<void> {
  const { back } = v
  app.state.view = back
  if (back.kind !== "agent") return app.show()
  back.entry = undefined
  return showFeed(app, back)
}

// A question being read: a tap tries a failed read again.
async function pressReading(app: App, v: QuestionsView, kind: Press): Promise<void> {
  if (kind === "click" && v.problem && v.entry && v.back.kind === "agent") return openLine(app, v.back, v.entry)
}

// Answers to send: a tap sends them, or tries again.
async function pressSending(app: App, v: QuestionsView, { step }: Sending, approval: Approval, kind: Press): Promise<void> {
  if (kind === "click" && (step === "confirm" || step === "problem")) return sendAnswers(app, v, approval)
}

// A question that has gone: a tap shows the first that still waits.
async function pressGone(app: App, v: QuestionsView, kind: Press): Promise<void> {
  const first = app.state.asked()[0]
  if (kind !== "click" || !first) return
  v.gone = undefined
  v.approval = first.approval
  v.part = first.part
  return app.show()
}

// The operator's own answer, said and not yet kept.
async function pressOwnAnswer(app: App, v: QuestionsView, said: Dictation, shown: Asked, kind: Press): Promise<void> {
  const { drafts } = app.state
  if (kind === "hold" && (said.step === "review" || said.step === "problem")) return app.microphone.listen(v)
  if (kind !== "click") return
  if (said.step === "listening") return app.microphone.finish(v)
  if (said.step !== "review") return
  drafts.set(shown, { ...drafts.get(shown), other: said.text })
  v.dictation = undefined
  return answered(app, v, shown)
}

async function pressQuestion(app: App, v: QuestionsView, shown: Asked, kind: Press): Promise<void> {
  if (isSwipe(kind)) {
    const list = app.state.asked()
    if (!list.length) return
    const here = placeOf(list, shown.approval.id, shown.part)
    const next = list[swiped(kind, Math.max(here, 0), list.length)]
    v.approval = next.approval
    v.part = next.part
    return app.show()
  }
  if (kind !== "click") return
  v.card = cardOf(shown, app.state.drafts.get(shown))
  return app.show()
}

async function pressCard(app: App, v: QuestionsView, at: number, shown: Asked, kind: Press): Promise<void> {
  const cards = cardsOf(shown.question)
  if (isSwipe(kind)) {
    v.card = swiped(kind, at, cards.length)
    return app.show()
  }
  const card = cards[at]
  if (kind === "hold") {
    if (card?.kind === "other") return app.microphone.listen(v)
    return
  }
  if (kind !== "click" || !card) return
  const { drafts } = app.state
  const draft = drafts.get(shown)
  switch (card.kind) {
    case "option":
      return choose(app, v, shown, shown.question.options[card.index].label)
    case "other":
      // A tap on the operator's own words drops them (a hold says new ones).
      if (!draft.other.trim()) return
      drafts.set(shown, { ...draft, other: "" })
      return app.show()
    case "done":
      if (answerOf(shown.question, draft).length) return answered(app, v, shown)
  }
}

// An option chosen, or ticked or unticked when any may be.
async function choose(app: App, v: QuestionsView, shown: Asked, label: string): Promise<void> {
  const { drafts } = app.state
  if (!shown.question.multiSelect) {
    drafts.set(shown, { chosen: [label], other: "" })
    return answered(app, v, shown)
  }
  const draft = drafts.get(shown)
  const chosen = draft.chosen.includes(label) ? draft.chosen.filter((l) => l !== label) : [...draft.chosen, label]
  drafts.set(shown, { ...draft, chosen })
  return app.show()
}

// The card a question's options open on: the option chosen before, the
// operator's own words, or the first.
function cardOf({ question }: Asked, draft: Draft): number {
  const cards = cardsOf(question)
  if (question.multiSelect) return 0
  if (draft.other.trim()) return Math.max(0, cards.findIndex((c) => c.kind === "other"))
  return Math.max(0, cards.findIndex((c) => c.kind === "option" && draft.chosen.includes(question.options[c.index].label)))
}

// A question answered: on to the next of its request still unanswered, or to
// Send? once none is.
function answered(app: App, v: QuestionsView, a: Asked): Promise<void> {
  const questions = questionsOf(a.approval)
  const drafts = app.state.drafts.of(a.approval)
  const later = [...questions.keys()].map((i) => (a.part + 1 + i) % questions.length)
  const open = later.find((i) => !answerOf(questions[i], drafts.get(questions[i].id)).length)
  if (open !== undefined) {
    v.part = open
    v.card = undefined
  } else {
    v.sending = { step: "confirm" }
  }
  return app.show()
}

async function sendAnswers(app: App, v: QuestionsView, approval: Approval): Promise<void> {
  const { state, legato, show } = app
  v.sending = { step: "sending" }
  await show()
  const drafts = state.drafts.of(approval)
  const answers = Object.fromEntries(questionsOf(approval).map((q) => [q.id, answerOf(q, drafts.get(q.id))]))
  const done = await legato.answer(state.at, approval.id, answers)
  if (state.view !== v) return
  if (!done.ok) {
    v.sending = { step: "problem", problem: done.problem }
    return show()
  }
  const next = nextAfter(app, approval)
  v.sending = { step: "sent", next }
  await show()
  later(app, SENT_MS, async () => {
    if (state.view !== v || v.sending?.step !== "sent") return
    v.sending = undefined
    const left = state.asked().filter((a) => a.approval.id !== approval.id)
    const to = (next && left.find((a) => a.approval.id === next.approval.id && a.part === next.part)) ?? left[0]
    if (!to) {
      state.view = v.back
      await readInstance(app)
      return show()
    }
    v.approval = to.approval
    v.part = to.part
    v.card = undefined
    return show()
  })
}

// The question that followed a request now answered, which leaves the list.
function nextAfter({ state }: App, answered: Approval): Asked | undefined {
  const from = Math.max(0, state.asked().findIndex((a) => a.approval.id === answered.id))
  state.drafts.drop(answered.id)
  state.approvals = state.approvals.filter((a) => a.id !== answered.id)
  const after = state.asked()
  return after.length ? after[from % after.length] : undefined
}
