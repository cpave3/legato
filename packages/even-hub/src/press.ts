import type { EvenHubEvent } from "@evenrealities/even_hub_sdk"
import type { Instance } from "./legato"
import type { PickerScreen } from "./picker"
import type { App } from "./context"
import { pressApproval, pressApprovals } from "./press-approvals"
import { entryOf, pressedItem, stepOf, type Press, type Seen, type Tap } from "./gesture"
import { openQuestions, pressQuestions } from "./press-questions"
import { openInstance, readReeve, showFeed, toPicker } from "./reads"
import type { AgentView, ReeveView, View } from "./state"
import { pressTalking } from "./press-talk"

// Answers a press in its turn, unless the page it was made on has changed.
export async function onPress(app: App, kind: Press, event: EvenHubEvent, at: Seen): Promise<void> {
  const { view } = app.state
  if (view !== at.view) return
  if (view.kind === "questions") return pressQuestions(app, view, kind, at.question!)
  // Only a question takes swipes: elsewhere a list moves its own highlight,
  // and a text box scrolls itself.
  if (kind === "up" || kind === "down") return
  if (stepOf(view) !== at.step || entryOf(view) !== at.entry) return
  switch (view.kind) {
    case "approvals":
      return pressApprovals(app, view, kind, event, at)
    case "approval":
      return pressApproval(app, view, kind, event)
    case "background":
      return pressBackground(app, kind)
    case "picker":
      return pressPicker(app, kind, event, at)
    case "list":
      return pressList(app, kind, event, at)
    default:
      return pressTalking(app, view, kind, event, at)
  }
}

async function turnTo(app: App, view: View): Promise<void> {
  app.state.view = view
  await app.show()
}

async function exit(app: App): Promise<void> {
  await app.bridge.shutDownPageContainer(1)
}

async function pressBackground(app: App, kind: Tap): Promise<void> {
  // Only a hold unfolds it: a brush of the temple leaves it be.
  if (kind !== "hold") return
  await turnTo(app, { kind: "list" })
  // Fresh as soon as it unfolds.
  return app.refresh()
}

async function pressPicker(app: App, kind: Tap, event: EvenHubEvent, at: Seen): Promise<void> {
  if (kind === "hold") return
  if (kind === "double") return exit(app)
  const open = pressedInstance(app.state.picker.instances, at.legatos, event)
  if (open) return openInstance(app, open)
}

// The Legato a press chose: the one at its index when that is the name
// pressed (two Legatos may share a name), else the first of that name.
function pressedInstance(instances: Instance[] | undefined, items: PickerScreen["items"], event: EvenHubEvent): Instance | undefined {
  const chosen = event.listEvent
  if (!chosen) return undefined
  const at = items[chosen.currentSelectItemIndex ?? 0]
  const item = at?.text === chosen.currentSelectItemName ? at : pressedItem(items, event)
  return item?.open ? instances?.find((i) => i.id === item.open) : undefined
}

async function pressList(app: App, kind: Tap, event: EvenHubEvent, at: Seen): Promise<void> {
  const { state } = app
  if (kind === "hold") {
    await turnTo(app, { kind: "background" })
    return app.refresh()
  }
  if (kind === "double") return leaveList(app)
  const item = pressedItem(at.items, event)
  if (!item) return
  if (item.go) {
    state.tab = item.go
    return app.show()
  }
  if (item.approvals) return turnTo(app, { kind: "approvals" })
  if (item.questions) return openQuestions(app)
  if (item.reeve) {
    const open: ReeveView = { kind: "reeve" }
    await turnTo(app, open)
    await readReeve(app, open)
    if (state.view === open) await app.show()
    return
  }
  const agent = item.open ? state.agents.find((a) => a.task_id === item.open) : undefined
  if (!agent) return
  const open: AgentView = { kind: "agent", agent }
  await turnTo(app, open)
  return showFeed(app, open)
}

// Back a step from the list: to its active tab, to the picker it was opened
// from, or out of the app.
async function leaveList(app: App): Promise<void> {
  const { state } = app
  if (state.tab === "idle") {
    state.tab = "active"
    return app.show()
  }
  if (!state.picked) return exit(app)
  await toPicker(app)
  return app.show()
}
