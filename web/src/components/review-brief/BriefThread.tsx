import { useState } from "react"
import { Bot } from "lucide-react"
import { MarkdownBody } from "../MarkdownBody"
import { clock, type BriefItemState, type BriefThreadMessage } from "../../lib/briefItems"
import { cn } from "../../lib/utils"

// An item's questions to the agent and its answers, as a conversation: who
// and when, the newest exchange shown and the earlier ones folded, the
// newest answer marked while it needs you, answers drawn as Markdown, and
// under a question still waiting whether it reached the agent.

// exchanges splits a thread at each question you asked.
function exchanges(thread: BriefThreadMessage[]): BriefThreadMessage[][] {
  const out: BriefThreadMessage[][] = []
  for (const message of thread) {
    if (message.author === "user" || out.length === 0) out.push([message])
    else out[out.length - 1].push(message)
  }
  return out
}

type Props = {
  thread: BriefThreadMessage[]
  state: BriefItemState
  agentName: string
  agentState?: string
}

function Message({ message, agentName, isNew }: { message: BriefThreadMessage; agentName: string; isNew: boolean }) {
  const you = message.author === "user"
  return (
    <li className="flex gap-3">
      {you
        ? <span aria-hidden className="flex size-7 shrink-0 items-center justify-center rounded-full bg-lw-accent-soft text-[10px] font-semibold text-lw-link">You</span>
        : <span aria-hidden className="flex size-7 shrink-0 items-center justify-center rounded-full bg-lw-raised text-lw-text-2"><Bot size={14} /></span>}
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-xs">
          <span className="font-semibold text-lw-text">{you ? "You" : agentName}</span>
          <time dateTime={message.at} className="text-lw-text-2">{clock(message.at)}</time>
          {isNew && <span className="rounded bg-lw-needs-soft px-1.5 py-px text-[11px] font-medium text-lw-needs">New answer</span>}
        </p>
        {you ? (
          <p className="mt-1 inline-block max-w-full whitespace-pre-wrap break-words rounded-lg bg-lw-accent-soft px-3 py-2 text-sm text-lw-text">{message.body}</p>
        ) : (
          <div className={cn("mt-1 overflow-x-auto rounded-lg border px-3.5 py-3 text-lw-text", isNew ? "border-lw-needs" : "border-lw-line")}>
            <MarkdownBody body={message.body} skipHtml />
          </div>
        )}
      </div>
    </li>
  )
}

export function BriefThread({ thread, state, agentName, agentState }: Props) {
  const [showEarlier, setShowEarlier] = useState(false)
  if (thread.length === 0) return null
  const all = exchanges(thread)
  const earlier = all.slice(0, -1)
  const shown = showEarlier ? all : all.slice(-1)
  const last = thread[thread.length - 1]
  const newAnswer = state === "answered" ? last : undefined
  const waitingOn = state === "waiting" && last.author === "user" ? last : undefined
  return (
    <section aria-label="Questions to the agent" className="mt-4 border-t border-lw-line pt-3">
      <div className="mb-3 flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
        <h4 className="font-normal">Questions to the agent</h4>
        {earlier.length > 0 && <>
          <span aria-hidden>·</span>
          <button type="button" className="text-lw-link hover:underline" onClick={() => setShowEarlier(!showEarlier)}>
            {showEarlier ? "Hide earlier exchanges" : earlier.length === 1 ? "Show 1 earlier exchange" : `Show ${earlier.length} earlier exchanges`}
          </button>
        </>}
      </div>
      <ol className="space-y-4">
        {shown.flat().map((message) => <Message key={message.key} message={message} agentName={agentName} isNew={message === newAnswer} />)}
      </ol>
      {waitingOn && (
        <p className="ml-10 mt-2 flex items-center gap-2 text-xs text-lw-text-2">
          <span aria-hidden className={cn("size-1.5 rounded-full", waitingOn.deliveredAt ? "bg-lw-live" : "bg-lw-text-2")} />
          {waitingOn.deliveredAt
            ? `Delivered at ${clock(waitingOn.deliveredAt)}${agentState === "working" ? " · the agent is working on it" : ""}`
            : "Queued until the agent starts"}
        </p>
      )}
    </section>
  )
}
