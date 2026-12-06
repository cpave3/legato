// A run's review loop: its Now state, the reviews it posted, and an author
// agent the loop left running.
import { useState } from "react"
import { Link } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { agentLink } from "../../hooks/useRunGraph"
import { anotherReviewPass, stopTaskAgent, workflowStepAction, type ReviewLoopAction, type ReviewRunDetails, type WorkflowRunView, type WorkflowStepRun } from "../../lib/workflow"
import { endConfirmation, reviewLoopActionLabels } from "../../lib/reviewLoopActions"
import { stepPathOf } from "../../lib/workflowRunTree"
import { Button } from "../ui/Button"
import { useConfirm } from "../ui/useConfirm"
import { ReviewLoopFacts } from "../ReviewLoopFacts"
import { NowPanel } from "./NowPanel"
import { askedTone } from "./nowState"
import { useAction } from "../../hooks/useAction"

// ReviewsPosted lists a loop's reviews on GitHub, one per pass and PR.
export function ReviewsPosted({ details, linkClass }: { details: ReviewRunDetails; linkClass: string }) {
  if (!details.reviews || details.reviews.length === 0) return null
  return <ul aria-label="Reviews posted" className="mt-1 space-y-0.5">
    {details.reviews.map(review => <li key={`${review.pass}-${review.pr}`}><a className={linkClass} href={review.url} target="_blank" rel="noreferrer">Pass {review.pass} review of #{review.pr}</a></li>)}
  </ul>
}

// loopActions are what a loop's step takes now: as the server names them,
// else, from a server that names none, Run another pass while the loop waits
// for its author or is stuck.
function loopActions(details: ReviewRunDetails | undefined, waiting: boolean): ReviewLoopAction[] {
  if (details?.actions) return details.actions
  return waiting || details?.phase === "stuck" ? ["another_pass"] : []
}

function actionVariant(action: ReviewLoopAction, index: number): "ghost" | "primary" | "outline" {
  if (action === "end") return "ghost"
  return index === 0 ? "primary" : "outline"
}

// MessageComposer is Message the author's field.
function MessageComposer({ busy, onSend, onCancel }: { busy: boolean; onSend: (text: string) => void; onCancel: () => void }) {
  const [message, setMessage] = useState("")
  return <div className="mt-2 flex flex-col gap-2">
    <textarea aria-label="Message to the author" value={message} onChange={event => setMessage(event.target.value)} rows={3} className="w-full rounded-md border border-lw-line bg-lw-raised p-2 text-sm text-lw-text" />
    <div className="flex gap-2">
      <Button size="sm" disabled={busy || message.trim() === ""} onClick={() => onSend(message)}>Send</Button>
      <Button variant="ghost" size="sm" disabled={busy} onClick={onCancel}>Cancel</Button>
    </div>
  </div>
}

// ReviewLoopNow is a run's review loop while its step waits on it: where it
// stands, its layers and the steward, the reviews posted, and the actions
// the step takes now (Run another pass, Message the author, Stop watching,
// Watch again, End).
export function ReviewLoopNow({ view, step, runId, refresh, now }: { view: WorkflowRunView; step: WorkflowStepRun; runId: string; refresh: () => Promise<void>; now: number }) {
  const { baseUrl } = useServer()
  const { run, busy, error } = useAction()
  const [writing, setWriting] = useState(false)
  const { confirm, dialog } = useConfirm()
  const path = stepPathOf(step)
  const details = view.details?.[path] as ReviewRunDetails | undefined
  const waiting = !details || details.phase === "waiting_for_author"
  const actions = loopActions(details, waiting)
  const act = async (action: ReviewLoopAction, text?: string) => {
    const done = await run(async () => {
      // The old inline step's another pass has a route of its own.
      if (action === "another_pass" && step.executor_type === "github.pr.review_passes") await anotherReviewPass(baseUrl, runId, path)
      else await workflowStepAction(baseUrl, runId, path, action, text)
      await refresh()
    })
    if (done && action === "message") setWriting(false)
  }
  const press = async (action: ReviewLoopAction) => {
    if (action === "message") { setWriting(!writing); return }
    // End asks first, in the words Attention's End uses.
    if (action === "end" && !await confirm(endConfirmation(Boolean(details?.steward)))) return
    await act(action)
  }
  return <NowPanel tone={askedTone(view, step, "live")} heading={details?.summary || step.title}
    actions={actions.length > 0 && <>{actions.map((action, i) => <Button key={action} variant={actionVariant(action, i)} disabled={busy}
      onClick={() => { void press(action) }}>{reviewLoopActionLabels[action] ?? action}</Button>)}</>}>
    {waiting && <p>The next pass starts when the author pushes, or replies to a blocking finding.</p>}
    {details?.loop_id && <ReviewLoopFacts details={details} now={now} />}
    {details && <ReviewsPosted details={details} linkClass="text-lw-accent underline" />}
    {writing && <MessageComposer busy={busy} onSend={text => { void act("message", text) }} onCancel={() => setWriting(false)} />}
    {error && <p role="alert" className="mt-1 text-lw-error">{error}</p>}
    {dialog}
  </NowPanel>
}

const loopEndings = new Map([["ended", "by End"], ["stuck", "stuck"], ["cancelled", "cancelled"]])

// AuthorLeftRunning says a review loop's author agent still runs after the
// loop went stuck and was ended, was ended, cancelled, or its run failed
// (spec LEG-559 story 23): Legato stops it only after a merge, a close or
// idleness. Stop stops it.
export function AuthorLeftRunning({ view }: { view: WorkflowRunView }) {
  const { baseUrl } = useServer()
  const { run, busy, error } = useAction()
  const [stopped, setStopped] = useState(false)
  const loop = Object.values(view.details ?? {}).find(details => (details as ReviewRunDetails | null)?.author_left_running) as ReviewRunDetails | undefined
  if (!loop?.author_task) return null
  const task = loop.author_task
  const stop = async () => { if (await run(() => stopTaskAgent(baseUrl, task))) setStopped(true) }
  return <section aria-label="Author agent" className="mt-3 rounded-xl border border-lw-line bg-lw-surface p-4 text-body-dense text-lw-text-2">
    <p><span className="font-medium text-lw-text">{task}'s agent was left running.</span> The review loop ended {loopEndings.get(loop.outcome ?? "") ?? "with its run failed"}, so Legato did not stop the author.</p>
    <div className="mt-3 flex flex-wrap items-center gap-2">
      <Button asChild variant="outline" size="sm"><Link to={agentLink(task, view.run.id)}>Open agent</Link></Button>
      {stopped ? <span role="status">Stopped.</span> : <Button variant="ghost" size="sm" disabled={busy} onClick={() => { void stop() }}>Stop</Button>}
      {error && <span role="alert" className="text-lw-error">{error}</span>}
    </div>
  </section>
}
