import { agentPage, dictationPage, entryPage } from "./agent"
import { approvalPage, approvalsPage, decisionPage } from "./approvals"
import { background } from "./background"
import { glance } from "./glance"
import { inner, right } from "./layout"
import { picker } from "./picker"
import { gonePage, noQuestionsPage, optionPage, ownAnswerPage, questionPage, readingPage, sendPage } from "./questions"
import { reeveChat, reeveDictation } from "./reeve"
import type { TextPage } from "./agent"
import {
  CLOCK_WIDTH,
  approvalLayout,
  backgroundLayout,
  chatLayout,
  feedLayout,
  keys,
  listLayout,
  optionLayout,
  pickerLayout,
  questionLayout,
  textLayout,
  type Layout,
} from "./boxes"
import { freshness, placeOf, shownQuestion, type AgentView, type ApprovalView, type QuestionsView, type ReeveView, type State } from "./state"

// A page for the glasses: its layout, with the key that tells one that must
// be drawn anew, the text of each of its boxes, and the rows of its list,
// which a press on it names one of.
export type Page = { key: string; layout: Layout; texts: Partial<Record<string, unknown>>; rows?: Partial<State["rows"]> }

// The page the state shows now.
export function pageOf(state: State): Page {
  const { view } = state
  switch (view.kind) {
    case "picker":
      return pickerOf(state)
    case "list":
      return listOf(state)
    case "background": {
      const { battery, charging } = state.glasses
      const page = background(state.agents, { problem: state.problem, battery, charging })
      return { key: "background", layout: backgroundLayout(page), texts: page }
    }
    case "approvals": {
      const page = approvalsPage(state.permissions(), state.instance?.name ?? "")
      return { key: `approvals ${JSON.stringify(page.items)}`, layout: feedLayout(page), texts: page, rows: { feed: page.items } }
    }
    case "approval":
      return approvalOf(view)
    case "questions":
      return questionsOf(state, view)
    case "reeve":
      return reeveOf(state, view)
    case "agent":
      return agentOf(view)
  }
}

const textPage = (key: string, page: TextPage): Page => ({ key: `text ${key}`, layout: textLayout(page), texts: page })

// The time at the right of its box, where it was before the box grew.
const clockAtRight = (clock: string) => right(clock, inner(CLOCK_WIDTH))

function pickerOf({ picker: at }: State): Page {
  const read = picker(at.instances, { problem: at.problem ?? at.leftBecause, read: at.read, updatedAt: at.at })
  const page = { ...read, clock: clockAtRight(read.clock) }
  const hint = keys("Tap: open · Double tap: exit")
  return {
    key: `picker ${JSON.stringify(page.items)}`,
    layout: pickerLayout(page, hint),
    texts: { title: page.title, status: page.status, clock: page.clock, hint },
    rows: { legatos: page.items },
  }
}

function listOf(state: State): Page {
  const { agents, tab, updatedAt, problem, picked } = state
  const read = glance(agents, { tab, updatedAt, now: new Date(), problem, approvals: state.permissions().length, questions: state.asked().length })
  const page = { ...read, clock: clockAtRight(read.clock) }
  const hint = keys(`Tap: open · Hold: background · Double tap: ${tab === "idle" || picked ? "back" : "exit"}`)
  return {
    key: `list ${JSON.stringify([page.tab, page.items])}`,
    layout: listLayout(page, hint),
    texts: { "tab-active": page.tabs.active, "tab-idle": page.tabs.idle, status: page.status, clock: page.clock, hint },
    rows: { list: page.items },
  }
}

function approvalOf({ approval, decision }: ApprovalView): Page {
  if (decision) return textPage(`approval ${approval.id}`, decisionPage(approval, decision))
  const page = approvalPage(approval)
  if (!page.options.length) return textPage(`approval ${approval.id}`, page)
  return { key: `approval ${approval.id}`, layout: approvalLayout(page), texts: page }
}

function questionsOf(state: State, v: QuestionsView): Page {
  const { drafts } = state
  const shown = shownQuestion(v)
  const who = state.named(shown?.approval.task_id ?? v.reading)
  const text = (page: TextPage) => textPage("questions", page)
  if (v.reading) return text(readingPage(who, v.problem))
  if (!shown) return text(noQuestionsPage(state.instance?.name ?? ""))
  if (v.gone) return text(gonePage(who, state.asked().length > 0))
  if (v.sending) return text(sendPage(shown.approval, who, drafts.of(shown.approval), v.sending))
  if (v.dictation) return text(ownAnswerPage(shown, who, v.dictation))
  if (v.card !== undefined) {
    const page = optionPage(shown, who, v.card, drafts.get(shown))
    return { key: "option", layout: optionLayout(page), texts: page }
  }
  const list = state.asked()
  const at = Math.max(0, placeOf(list, shown.approval.id, shown.part))
  const page = questionPage(shown, who, at, Math.max(list.length, 1), drafts.get(shown))
  return { key: "question", layout: questionLayout(page), texts: page }
}

function reeveOf(state: State, v: ReeveView): Page {
  const name = state.instance?.name ?? ""
  if (v.dictation) return textPage("reeve", reeveDictation(name, v.dictation))
  const page = reeveChat(state.reeve(), v.read, { instance: name, pending: v.pending, ...freshness(v) })
  return { key: "reeve", layout: chatLayout(page), texts: page }
}

function agentOf(v: AgentView): Page {
  if (v.dictation) return textPage(v.agent.task_id, dictationPage(v.agent, v.dictation))
  if (v.entry) return textPage(v.agent.task_id, entryPage(v.agent, v.entry, freshness(v)))
  const page = agentPage(v.agent, v.read, freshness(v))
  return { key: `feed ${v.agent.task_id} ${JSON.stringify(page.items)}`, layout: feedLayout(page), texts: page, rows: { feed: page.items } }
}
