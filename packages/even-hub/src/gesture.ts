import { OsEventTypeList, type EvenHubEvent } from "@evenrealities/even_hub_sdk"
import type { Dictation, FeedItem } from "./agent"
import type { Decision } from "./approvals"
import type { Screen } from "./glance"
import type { PickerScreen } from "./picker"
import { questionStep, talking, type State, type View } from "./state"

type Click = "click" | "double" | "hold" | "release" | "up" | "down" | undefined
export type Press = Exclude<Click, "release" | undefined>
// A press where swipes mean nothing.
export type Tap = Exclude<Press, "up" | "down">

// A touchpad press, wherever the SDK put it: a list's or a text container's
// event, or a system event. A click is type 0, which the SDK may leave out;
// simulator 0.9.5 sends a tap on a text container as {"sysEvent":{"eventSource":1}}.
export function pressOf(event: EvenHubEvent): Click {
  const type = event.listEvent ? event.listEvent.eventType : event.textEvent ? event.textEvent.eventType : event.sysEvent?.eventType
  if (!event.listEvent && !event.textEvent && !event.sysEvent) return undefined
  switch (type) {
    case undefined:
    case OsEventTypeList.CLICK_EVENT:
      return "click"
    case OsEventTypeList.DOUBLE_CLICK_EVENT:
      return "double"
    case OsEventTypeList.LONG_PRESS_EVENT:
      return "hold"
    case OsEventTypeList.LONG_PRESS_RELEASE_EVENT:
      return "release"
    // A swipe on a text box whose text fits it (one that overflows scrolls
    // itself and says nothing until its end).
    case OsEventTypeList.SCROLL_TOP_EVENT:
      return "up"
    case OsEventTypeList.SCROLL_BOTTOM_EVENT:
      return "down"
  }
  return undefined
}

// A press is judged against what was on the glasses when it came, not when
// its turn in the queue does: a tap made while "Transcribing…" showed must
// not send the transcript that replaced it, nor a tap on a row open the agent
// a refresh has since moved there.
export type Seen = {
  view: View
  step?: Dictation["step"] | Decision["step"]
  entry?: number
  items: Screen["items"]
  feed: FeedItem[]
  legatos: PickerScreen["items"]
  // A questions view's question, card and step.
  question?: { approval?: string; part: number; card?: number; step: string }
}

export function seen({ view, rows }: State): Seen {
  return {
    view,
    question: view.kind === "questions" ? { approval: view.approval?.id, part: view.part, card: view.card, step: questionStep(view) } : undefined,
    step: stepOf(view),
    entry: entryOf(view),
    items: rows.list,
    feed: rows.feed,
    legatos: rows.legatos,
  }
}

export function stepOf(view: View): Seen["step"] {
  if (talking(view)) return view.dictation?.step
  return view.kind === "approval" ? view.decision?.step : undefined
}

// An entry a read followed since is still the entry a press was made on, so
// it goes by which opening it is.
export const entryOf = (view: View) => (view.kind === "agent" && view.entry ? view.opened : undefined)

// The item a press on a list chose, by its name as the glasses showed it; by
// index only when the SDK gave no name.
export function pressedItem<T extends { text: string }>(items: T[], event: EvenHubEvent): T | undefined {
  const chosen = event.listEvent
  if (!chosen) return undefined
  const name = chosen.currentSelectItemName
  return name ? items.find((i) => i.text === name) : items[chosen.currentSelectItemIndex ?? 0]
}
