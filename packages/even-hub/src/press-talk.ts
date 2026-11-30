import type { EvenHubEvent } from "@evenrealities/even_hub_sdk"
import { SENT_MS, later, type App } from "./context"
import { pressedItem, type Seen, type Tap } from "./gesture"
import { openLine } from "./press-questions"
import { readInstance, readReeve, showFeed } from "./reads"
import { tookFeed, type AgentView, type ReeveView, type Talking } from "./state"

// A press on the Reeve's chat or an agent's view: its feed, an entry of it, or
// a message being dictated.
export async function pressTalking(app: App, open: Talking, kind: Tap, event: EvenHubEvent, at: Seen): Promise<void> {
  const { dictation } = open
  if (kind === "double") return backOneStep(app, open)
  // Hold to talk: from the feed, an entry, or a problem.
  if (kind === "hold") {
    if (!dictation || dictation.step === "problem") return app.microphone.listen(open)
    return
  }
  switch (dictation?.step) {
    case "problem":
      if (dictation.text) return sendDictated(app, open, dictation.text)
      return
    case "listening":
      // The release stops it; a tap does too, should a release not come.
      return app.microphone.finish(open)
    case "review":
      return sendDictated(app, open, dictation.text)
    case undefined:
      if (open.kind === "reeve") return openHistory(app, open)
      return tapFeed(app, open, event, at)
  }
}

// A message is dropped, an entry closed, the feed left for the list (or for
// the Reeve's chat it was opened from), the chat left for the list.
async function backOneStep(app: App, open: Talking): Promise<void> {
  const { state } = app
  if (open.dictation) return dropMessage(app, open)
  if (open.kind === "agent" && open.entry) {
    // Back on the feed at once, then as it is now.
    open.entry = undefined
    await app.show()
    return showFeed(app, open)
  }
  if (open.kind === "agent" && open.back) {
    state.view = open.back
    await readReeve(app, open.back)
  } else {
    state.view = { kind: "list" }
  }
  return app.show()
}

async function dropMessage(app: App, open: Talking): Promise<void> {
  if (open.dictation?.step === "listening") await app.microphone.stop()
  open.dictation = undefined
  if (open.kind === "reeve") await readReeve(app, open)
  else tookFeed(open, await app.legato.conversation(app.state.at, open.agent.task_id))
  return app.show()
}

// A tap on the chat opens the Reeve's whole conversation.
async function openHistory(app: App, chat: ReeveView): Promise<void> {
  const reeve = app.state.reeve()
  if (!reeve) return
  const history: AgentView = { kind: "agent", agent: reeve, back: chat }
  app.state.view = history
  await app.show()
  return showFeed(app, history)
}

// A tap on a line of the feed opens it, by its name as shown.
async function tapFeed(app: App, open: AgentView, event: EvenHubEvent, at: Seen): Promise<void> {
  if (open.entry) return
  const entry = pressedItem(at.feed, event)
  if (entry?.detail) return openLine(app, open, entry)
}

async function sendDictated(app: App, open: Talking, text: string): Promise<void> {
  const { state, legato, show } = app
  open.dictation = { step: "sending", text }
  await show()
  const at = state.at
  const sent = open.kind === "reeve" ? await legato.reeve(at, text) : await legato.send(at, open.agent.task_id, text)
  if (state.view !== open) return
  if (!sent.ok) {
    open.dictation = { step: "problem", problem: sent.problem, text }
    return show()
  }
  open.dictation = { step: "sent" }
  if (open.kind === "reeve") open.pending = text
  await show()
  later(app, SENT_MS, async () => {
    if (state.view !== open || open.dictation?.step !== "sent") return
    open.dictation = undefined
    if (open.kind === "reeve") {
      // A Reeve the message woke is running now.
      await readInstance(app)
      if (state.view === open) await show()
    } else {
      open.entry = undefined
      await showFeed(app, open)
    }
  })
}
