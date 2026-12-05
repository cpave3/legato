import { useId, useState } from "react"
import { Flag, Send } from "lucide-react"
import { Button } from "../ui/Button"
import { cn } from "../../lib/utils"

// The composer of Ask or Flag: its own label, what happens when it is
// sent, and a send button named for the action. Ctrl or Cmd+Enter sends;
// Escape cancels.

export type ComposerKind = "ask" | "flag"

type Props = {
  kind: ComposerKind
  agentName: string
  busy: boolean
  onSend: (text: string) => void
  onCancel: () => void
}

export function BriefComposer({ kind, agentName, busy, onSend, onCancel }: Props) {
  const [text, setText] = useState("")
  const id = useId()
  const ask = kind === "ask"
  const ready = !busy && (!ask || text.trim() !== "")
  const send = () => { if (ready) onSend(text.trim()) }
  return (
    <form
      aria-label={ask ? "Ask the agent" : "Flag a change"}
      className={cn("mt-3 overflow-hidden rounded-lg border bg-lw-ground focus-within:ring-2 focus-within:ring-[color:var(--theme-focus,var(--color-lw-accent))]", ask ? "border-lw-accent-ring" : "border-lw-needs")}
      onSubmit={(event) => { event.preventDefault(); send() }}
    >
      <label htmlFor={id} className="block px-3 pt-3 text-sm font-medium text-lw-text">{ask ? `Your question to ${agentName}` : "What should change?"}</label>
      <textarea
        id={id}
        autoFocus
        rows={3}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); onCancel() }
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); send() }
        }}
        className="block w-full resize-y bg-transparent px-3 py-2 text-sm text-lw-text outline-none"
      />
      <div className="flex flex-wrap items-center gap-2 border-t border-lw-line px-3 py-2">
        <p className="min-w-0 flex-1 basis-56 text-xs text-lw-text-2">
          {ask ? "The agent answers here. Until it does, the item waits on the agent." : "Sent to the agent as a blocking finding. The review loop reviews the fix."}
        </p>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
        <Button type="submit" size="sm" disabled={!ready}>
          {ask ? <><Send aria-hidden size={14} /> Send question</> : <><Flag aria-hidden size={14} /> Flag as blocking</>}
        </Button>
      </div>
    </form>
  )
}
