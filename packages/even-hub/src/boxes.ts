import { ListContainerProperty, ListItemContainerProperty, TextContainerProperty } from "@evenrealities/even_hub_sdk"
import { APPROVAL_BODY_LINES, type ApprovalPage } from "./approvals"
import type { FeedPage, TextPage } from "./agent"
import { ALERT_WIDTH, COUNTS_WIDTH, type BackgroundPage } from "./background"
import type { Screen, Tab } from "./glance"
import {
  BADGE_WIDTH,
  BORDER,
  CANVAS_WIDTH,
  COUNT_WIDTH,
  FRAME_HEIGHT_WITH_HINT,
  FRAME_WIDTH,
  FRAME_X,
  FRAME_Y,
  GAP,
  HEADER_HEIGHT,
  HEADER_Y,
  HINT_HEIGHT,
  HINT_Y,
  LINE_HEIGHT,
  MARGIN,
  PADDING,
  TITLE_WIDTH,
  TITLE_WIDTH_COUNTED,
  TITLE_X,
  boxHeight,
  center,
} from "./layout"
import type { PickerScreen } from "./picker"
import { ASK_LINES, DESCRIPTION_LINES, QUESTION_LINES, type OptionPage, type QuestionPage } from "./questions"
import type { ChatPage } from "./reeve"

// A text container on a page.
type TextBox = {
  id: number
  name: string
  x: number
  y: number
  width: number
  height: number
  padding: number
  brightness: number
  border?: boolean
  capture?: boolean
}

// Every page uses the spacing of layout.ts: the header row at the top, a
// bordered frame under it, and on an agent's pages the touchpad's keys
// centred at the foot.
const header = { y: HEADER_Y, height: HEADER_HEIGHT, padding: PADDING }
const TAB_WIDTH = 104
// Wide enough for how old the list is and the time: "59m · 23:59".
export const CLOCK_WIDTH = 120

// The list page: the two tabs, a problem, the time, and the list.
const listBoxes = {
  "tab-active": { id: 1, name: "tab-active", x: MARGIN, width: TAB_WIDTH, brightness: 4, ...header },
  "tab-idle": { id: 2, name: "tab-idle", x: MARGIN + TAB_WIDTH + GAP, width: TAB_WIDTH, brightness: 4, ...header },
  status: {
    id: 3,
    name: "status",
    x: MARGIN + 2 * (TAB_WIDTH + GAP),
    width: CANVAS_WIDTH - MARGIN - CLOCK_WIDTH - GAP - (MARGIN + 2 * (TAB_WIDTH + GAP)),
    brightness: 3,
    ...header,
  },
  clock: { id: 4, name: "clock", x: CANVAS_WIDTH - MARGIN - CLOCK_WIDTH, width: CLOCK_WIDTH, brightness: 2, ...header },
} satisfies Record<string, TextBox>
const LIST = { id: 5, name: "agents" }

// The picker: a title where the tabs are, a problem, the time, and the list
// of Legatos, in the same places as the list page's.
const pickerBoxes = {
  title: { ...listBoxes["tab-active"], name: "title", border: true },
  status: listBoxes.status,
  clock: listBoxes.clock,
} satisfies Record<string, TextBox>
const PICKER_LIST = { id: 5, name: "legatos" }

// An agent's pages: the state in a bordered badge, bright, and the task and
// title beside it, dim; then the feed (a list) or one entry or a message
// (text) in the frame; then the touchpad's keys.
const agentBoxes = {
  badge: { id: 1, name: "badge", x: MARGIN, width: BADGE_WIDTH, brightness: 4, border: true, ...header },
  title: { id: 2, name: "title", x: TITLE_X, width: TITLE_WIDTH, brightness: 2, ...header },
  body: {
    id: 3,
    name: "body",
    x: FRAME_X,
    y: FRAME_Y,
    width: FRAME_WIDTH,
    height: FRAME_HEIGHT_WITH_HINT,
    padding: PADDING,
    brightness: 4,
    border: true,
    capture: true,
  },
  hint: { id: 4, name: "hint", x: 0, y: HINT_Y, width: CANVAS_WIDTH, height: HINT_HEIGHT, padding: 0, brightness: 2 },
} satisfies Record<string, TextBox>
const FEED = { id: 3, name: "feed" }

// The list page and the picker say what the touchpad does on the same line
// at the foot as an agent's pages.
const footHint = agentBoxes.hint

// The Reeve's chat: the agents' header, what the operator said last on a dim
// line at the top of the frame's place, the reply framed under it (it takes
// the touchpad, and scrolls when long), and the keys.
const ASKED_HEIGHT = boxHeight(PADDING)
const REPLY_Y = FRAME_Y + ASKED_HEIGHT + GAP
const chatBoxes = {
  badge: agentBoxes.badge,
  title: agentBoxes.title,
  asked: { id: 3, name: "asked", x: FRAME_X, y: FRAME_Y, width: FRAME_WIDTH, height: ASKED_HEIGHT, padding: PADDING, brightness: 2 },
  reply: { ...agentBoxes.body, id: 4, name: "reply", y: REPLY_Y, height: HINT_Y - GAP - REPLY_Y },
  hint: { ...agentBoxes.hint, id: 5 },
} satisfies Record<string, TextBox>

// Background mode: one row across the top, who needs the operator bright on
// the left, the counts and battery dim on the right; the counts take the
// touchpad.
const backgroundBoxes = {
  alert: { id: 1, name: "alert", x: MARGIN, y: HEADER_Y, width: ALERT_WIDTH, height: boxHeight(PADDING), padding: PADDING, brightness: 4 },
  counts: {
    id: 2,
    name: "counts",
    x: MARGIN + ALERT_WIDTH + GAP,
    y: HEADER_Y,
    width: COUNTS_WIDTH,
    height: boxHeight(PADDING),
    padding: PADDING,
    brightness: 2,
    capture: true,
  },
} satisfies Record<string, TextBox>

// The most characters a text container takes when a page is drawn; more
// goes in with an update after.
const DRAW_LIMIT = 1000

function textBox(box: TextBox, content: string): TextContainerProperty {
  return new TextContainerProperty({
    containerID: box.id,
    containerName: box.name,
    xPosition: box.x,
    yPosition: box.y,
    width: box.width,
    height: box.height,
    paddingLength: box.padding,
    borderWidth: box.border ? BORDER : 0,
    borderColor: box.border ? 15 : 0,
    borderRadius: box.border ? 6 : 0,
    content: content.length > DRAW_LIMIT ? "" : content,
    textColor: box.brightness,
    isEventCapture: box.capture ? 1 : 0,
  })
}

export type Layout = { textObject: TextContainerProperty[]; listObject: ListContainerProperty[] }

// A bordered list in the frame, which takes the touchpad.
function frameList(id: number, name: string, height: number, items: string[], y = FRAME_Y): ListContainerProperty {
  return new ListContainerProperty({
    containerID: id,
    containerName: name,
    xPosition: FRAME_X,
    yPosition: y,
    width: FRAME_WIDTH,
    height,
    borderWidth: BORDER,
    borderColor: 15,
    borderRadius: 6,
    paddingLength: PADDING,
    isEventCapture: 1,
    itemContainer: new ListItemContainerProperty({ itemCount: items.length, isItemSelectBorderEn: 1, itemName: items }),
  })
}

export function listLayout(screen: Screen, hint: string): Layout {
  const selected = (tab: Tab) => ({ border: screen.tab === tab, brightness: screen.tab === tab ? 4 : 2 })
  return {
    textObject: [
      textBox({ ...listBoxes["tab-active"], ...selected("active") }, screen.tabs.active),
      textBox({ ...listBoxes["tab-idle"], ...selected("idle") }, screen.tabs.idle),
      textBox(listBoxes.status, screen.status),
      textBox(listBoxes.clock, screen.clock),
      textBox({ ...footHint, id: 6 }, hint),
    ],
    listObject: [frameList(LIST.id, LIST.name, FRAME_HEIGHT_WITH_HINT, screen.items.map((i) => i.text))],
  }
}

export function pickerLayout(page: PickerScreen, hint: string): Layout {
  return {
    textObject: [
      textBox(pickerBoxes.title, page.title),
      textBox(pickerBoxes.status, page.status),
      textBox(pickerBoxes.clock, page.clock),
      textBox({ ...footHint, id: 6 }, hint),
    ],
    listObject: [frameList(PICKER_LIST.id, PICKER_LIST.name, FRAME_HEIGHT_WITH_HINT, page.items.map((i) => i.text))],
  }
}

export function chatLayout(page: ChatPage): Layout {
  return {
    textObject: [
      textBox(chatBoxes.badge, page.badge),
      textBox(chatBoxes.title, page.title),
      textBox(chatBoxes.asked, page.asked),
      textBox(chatBoxes.reply, page.reply),
      textBox(chatBoxes.hint, page.hint),
    ],
    listObject: [],
  }
}

// An approval the glasses may decide: what it is, in brief, at the top of
// the frame's place, bright, and its options framed under it.
const APPROVAL_BODY_HEIGHT = APPROVAL_BODY_LINES * 27 + 2 * PADDING + 1
const OPTIONS_Y = FRAME_Y + APPROVAL_BODY_HEIGHT + GAP
const approvalBoxes = {
  badge: agentBoxes.badge,
  title: agentBoxes.title,
  body: { id: 3, name: "body", x: FRAME_X, y: FRAME_Y, width: FRAME_WIDTH, height: APPROVAL_BODY_HEIGHT, padding: PADDING, brightness: 4 },
  hint: { ...agentBoxes.hint, id: 5 },
} satisfies Record<string, TextBox>

export function approvalLayout(page: ApprovalPage): Layout {
  return {
    textObject: [
      textBox(approvalBoxes.badge, page.badge),
      textBox(approvalBoxes.title, page.title),
      textBox(approvalBoxes.body, page.body),
      textBox(approvalBoxes.hint, page.hint),
    ],
    listObject: [frameList(4, "options", HINT_Y - GAP - OPTIONS_Y, page.options, OPTIONS_Y)],
  }
}

// A question: the question framed (bright; it takes the touchpad and always
// fits, so each swipe is an event), its facts dim under it, and where it is
// among those waiting at the right of the header.
const FACTS_HEIGHT = boxHeight(0)
const FACTS_Y = HINT_Y - GAP - FACTS_HEIGHT
const questionBoxes = {
  badge: agentBoxes.badge,
  title: { ...agentBoxes.title, width: TITLE_WIDTH_COUNTED },
  count: { id: 3, name: "count", x: CANVAS_WIDTH - MARGIN - COUNT_WIDTH, y: HEADER_Y, width: COUNT_WIDTH, height: HEADER_HEIGHT, padding: PADDING, brightness: 2 },
  question: {
    id: 4,
    name: "question",
    x: FRAME_X,
    y: FRAME_Y,
    width: FRAME_WIDTH,
    height: FACTS_Y - GAP - FRAME_Y,
    padding: PADDING,
    brightness: 4,
    border: true,
    capture: true,
  },
  // In line with the text in the frame above it.
  facts: { id: 5, name: "facts", x: FRAME_X + PADDING + BORDER, y: FACTS_Y, width: FRAME_WIDTH - 2 * (PADDING + BORDER), height: FACTS_HEIGHT, padding: 0, brightness: 2 },
  hint: { ...agentBoxes.hint, id: 6 },
} satisfies Record<string, TextBox>

// An option: the question dim above, the option's label framed (bright; it
// takes the touchpad, on one line), its description under it. The frame
// stays where it is from option to option; only the words change.
const ASK_HEIGHT = ASK_LINES * LINE_HEIGHT + 2 * PADDING + 1
const OPTION_Y = FRAME_Y + ASK_HEIGHT + GAP
const DESCRIPTION_Y = OPTION_Y + HEADER_HEIGHT + GAP
const optionBoxes = {
  badge: agentBoxes.badge,
  title: agentBoxes.title,
  ask: { id: 3, name: "ask", x: FRAME_X, y: FRAME_Y, width: FRAME_WIDTH, height: ASK_HEIGHT, padding: PADDING, brightness: 2 },
  option: { id: 4, name: "option", x: FRAME_X, y: OPTION_Y, width: FRAME_WIDTH, height: HEADER_HEIGHT, padding: PADDING, brightness: 4, border: true, capture: true },
  description: { id: 5, name: "description", x: FRAME_X, y: DESCRIPTION_Y, width: FRAME_WIDTH, height: HINT_Y - GAP - DESCRIPTION_Y, padding: PADDING, brightness: 3 },
  hint: { ...agentBoxes.hint, id: 6 },
} satisfies Record<string, TextBox>

// Each box holds its lines without a scrollbar: a box that scrolls takes
// swipes for itself.
const holds = (box: TextBox, lines: number) => lines * LINE_HEIGHT + 2 * (box.padding + (box.border ? BORDER : 0)) + 1 <= box.height
if (!holds(questionBoxes.question, QUESTION_LINES) || !holds(optionBoxes.ask, ASK_LINES) || !holds(optionBoxes.description, DESCRIPTION_LINES)) {
  throw new Error("a question's boxes are too small for their lines")
}

const boxesLayout = (boxes: Record<string, TextBox>, texts: Record<string, string>): Layout => ({
  textObject: Object.entries(boxes).map(([name, box]) => textBox(box, texts[name] ?? "")),
  listObject: [],
})
export const questionLayout = (page: QuestionPage) => boxesLayout(questionBoxes, page)
export const optionLayout = (page: OptionPage) => boxesLayout(optionBoxes, page)

export function backgroundLayout(page: BackgroundPage): Layout {
  return { textObject: [textBox(backgroundBoxes.alert, page.alert), textBox(backgroundBoxes.counts, page.counts)], listObject: [] }
}

export const keys = (text: string) => center(text, CANVAS_WIDTH)

export function feedLayout(page: FeedPage): Layout {
  return {
    textObject: [textBox(agentBoxes.badge, page.badge), textBox(agentBoxes.title, page.title), textBox(agentBoxes.hint, page.hint)],
    listObject: [frameList(FEED.id, FEED.name, FRAME_HEIGHT_WITH_HINT, page.items.map((i) => i.text))],
  }
}

export function textLayout(page: TextPage): Layout {
  return {
    textObject: [
      textBox(agentBoxes.badge, page.badge),
      textBox(agentBoxes.title, page.title),
      textBox(agentBoxes.body, page.body),
      textBox(agentBoxes.hint, page.hint),
    ],
    listObject: [],
  }
}
