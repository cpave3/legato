import type { EvenHubEvent } from "@evenrealities/even_hub_sdk"
import { approvalPage, type Decision } from "./approvals"
import { SENT_MS, later, type App } from "./context"
import { pressedItem, type Seen, type Tap } from "./gesture"
import { readInstance } from "./reads"
import type { ApprovalView, ApprovalsView } from "./state"

// The approvals list: a tap opens one, by its line as shown; double tap goes
// back to the agents.
export async function pressApprovals(app: App, list: ApprovalsView, kind: Tap, event: EvenHubEvent, at: Seen): Promise<void> {
  const { state } = app
  if (kind === "double") {
    state.view = { kind: "list" }
    return app.show()
  }
  if (kind !== "click") return
  const item = pressedItem(at.feed, event)
  const approval = item && state.approvals.find((a) => a.id === item.detail)
  if (!approval) return
  state.view = { kind: "approval", approval, back: list }
  return app.show()
}

// An approval: a tap on an option asks to confirm it, a second tap decides;
// double tap goes back a step. Nothing is decided on one tap.
export async function pressApproval(app: App, open: ApprovalView, kind: Tap, event: EvenHubEvent): Promise<void> {
  const { decision } = open
  if (kind === "hold" || decision?.step === "deciding" || decision?.step === "done") return
  if (kind === "double") {
    if (decision) open.decision = undefined
    else app.state.view = open.back
    return app.show()
  }
  if (decision) return decide(app, open, decision.option)
  const options = approvalPage(open.approval).options.map((text, i) => ({ text, option: open.approval.options[i] }))
  const option = pressedItem(options, event)?.option
  if (!option) return
  open.decision = { step: "confirm", option }
  return app.show()
}

async function decide(app: App, open: ApprovalView, option: Decision["option"]): Promise<void> {
  const { state, legato, show } = app
  open.decision = { step: "deciding", option }
  await show()
  const done = await legato.decide(state.at, open.approval.id, option.kind === "deny" ? "deny" : "allow", option.id)
  if (state.view !== open) return
  open.decision = done.ok ? { step: "done", option } : { step: "problem", option, problem: done.problem }
  await show()
  if (!done.ok) return
  later(app, SENT_MS, async () => {
    if (state.view !== open) return
    state.approvals = state.approvals.filter((a) => a.id !== open.approval.id)
    state.view = open.back
    await readInstance(app)
    await show()
  })
}
