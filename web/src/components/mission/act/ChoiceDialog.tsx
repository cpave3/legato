import { useState, type FormEvent } from "react"
import { useQuery } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { apiFetch } from "../../../lib/api"
import { ok } from "../../../lib/responseBody"
import { killQuestion } from "../../../lib/killQuestion"
import { endConfirmation } from "../../../lib/reviewLoopActions"
import { sendChoice } from "../../../lib/workActs"
import type { WorkChoice, WorkDecision } from "../../../lib/workItems"
import type { ReviewRunDetails } from "../../../lib/workflow"
import { Button } from "../../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { WorkflowStepRetryAction } from "../../WorkflowStepRetryAction"
import { retryWorkflowStep } from "../../../lib/workflow"
import { DialogNotices, ReadFailed, type DecisionDialogProps } from "./parts"
import { useActs } from "./useActs"
import { useDecisionRun } from "./useDecisionRun"

// What a choice asks before it is made, in the words its own page has.

type Question = ReturnType<typeof endConfirmation>

// useQuestion is a choice's question, none until what it depends on is read,
// or why that could not be.
function useQuestion(decision: WorkDecision, choice: string): { question?: Question; error?: Error | null } {
  const { baseUrl } = useServer()
  const run = useDecisionRun(decision, choice === "end")
  const task = decision.on?.task_id ?? ""
  const agents = useQuery({
    queryKey: [baseUrl, "agents", "of", task],
    queryFn: async () => (await ok(await apiFetch(baseUrl, `/api/agents?task=${encodeURIComponent(task)}`))).json() as Promise<{ task_id: string; role?: string }[]>,
    enabled: choice === "stop_agent",
  })
  if (choice === "stop") return { question: { title: "Stop the run?", message: "The run ends at this step.", confirmLabel: "Stop", destructive: true } }
  if (choice === "stop_agent") return { error: agents.error, question: agents.data && killQuestion(agents.data.find((agent) => agent.task_id === task)?.role) }
  return { error: run.error, question: run.data && endConfirmation(Boolean((run.data.details?.[decision.on?.step ?? ""] as ReviewRunDetails | undefined)?.steward)) }
}

export function ChoiceDialog({ choice, ...props }: DecisionDialogProps & { choice: WorkChoice }) {
  return (
    <Dialog open onClose={props.onClose}>
      <DialogPanel>
        {choice.id === "message" ? <Write choice={choice} {...props} /> : choice.id === "retry" ? <Retry choice={choice} {...props} /> : <Ask choice={choice} {...props} />}
      </DialogPanel>
    </Dialog>
  )
}

type Props = DecisionDialogProps & { choice: WorkChoice }

function useTake({ item, decision, choice, onClose }: Props) {
  const { baseUrl } = useServer()
  const acts = useActs()
  return {
    busy: acts.said(item, decision).busy === true,
    take: (text?: string) => { void acts.take(item, decision, choice.id, () => sendChoice(baseUrl, decision, choice.id, text)).then((taken) => { if (taken) onClose() }) },
  }
}

function Ask(props: Props) {
  const { busy, take } = useTake(props)
  const { question, error } = useQuestion(props.decision, props.choice.id)
  return <>
    <DialogHeader><DialogTitle>{question?.title ?? props.choice.label}</DialogTitle><DialogClose /></DialogHeader>
    <DialogBody className="flex flex-col gap-3">
      {question || !error ? <p className="m-0 text-sm text-lw-text-2">{question?.message ?? "Reading it…"}</p> : <ReadFailed error={error} />}
      <DialogNotices {...props} />
    </DialogBody>
    <DialogFooter>
      <Button variant="outline" onClick={props.onClose}>Cancel</Button>
      <Button variant="destructive" disabled={!question || busy || props.off || props.gone} aria-busy={busy} onClick={() => take()}>{question?.confirmLabel ?? props.choice.label}</Button>
    </DialogFooter>
  </>
}

function Write(props: Props) {
  const { busy, take } = useTake(props)
  const [text, setText] = useState("")
  const ready = text.trim() !== "" && !busy && !props.off && !props.gone
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (ready) take(text.trim())
  }
  return (
    <form onSubmit={submit}>
      <DialogHeader><DialogTitle>{props.choice.label}</DialogTitle><DialogClose /></DialogHeader>
      <DialogBody className="flex flex-col gap-3">
        <textarea aria-label="Message to the author" autoFocus rows={4} value={text} onChange={(event) => setText(event.target.value)}
          className="w-full rounded-md border border-lw-line-strong bg-lw-raised p-2 text-base text-lw-text md:text-sm" />
        <DialogNotices {...props} />
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" onClick={props.onClose}>Cancel</Button>
        <Button type="submit" disabled={!ready} aria-busy={busy}>Send</Button>
      </DialogFooter>
    </form>
  )
}

// Retry is the step's own Retry, which asks before it removes a worktree.
function Retry(props: Props) {
  const { item, decision, choice, off, gone, onClose } = props
  const { baseUrl } = useServer()
  const acts = useActs()
  const { step, data, error } = useDecisionRun(decision)
  const again = async (force: boolean) => {
    if (await acts.take(item, decision, choice.id, () => retryWorkflowStep(baseUrl, decision.on?.run_id ?? "", decision.on?.step ?? "", force))) onClose()
  }
  return <>
    <DialogHeader><DialogTitle>{choice.label}</DialogTitle><DialogClose /></DialogHeader>
    <DialogBody className="flex flex-col gap-3">
      {data || !error ? <p className="m-0 text-sm text-lw-text-2">{step?.title ?? (data ? "The run has no such step now." : "Reading the run…")}</p> : <ReadFailed error={error} />}
      {step?.error && <p className="m-0 whitespace-pre-wrap break-words font-lw-mono text-xs text-lw-danger">{step.error}</p>}
      <DialogNotices {...props} />
    </DialogBody>
    <DialogFooter>
      <Button variant="outline" onClick={onClose}>Cancel</Button>
      {step && !off && !gone && <WorkflowStepRetryAction step={step} onRetry={again} />}
    </DialogFooter>
  </>
}
