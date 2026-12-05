import { Volume2 } from "lucide-react"

// Whether a line said out loud was heard. Unknown until Legato reports it.
export type SaidStatus = "spoken" | "not_spoken"

export interface SaidBubbleProps {
  // The words the agent said out loud.
  text: string
  // Whether they were spoken, when Legato knows.
  status?: SaidStatus
}

// The Reeve's look on a message: its violet as a tint, edged all round in 1px.
export const reeveCallout = "border border-[var(--theme-keyword,#8b5cf6)]/40 bg-[var(--theme-keyword,#8b5cf6)]/10"

// SaidBubble is a line the agent said out loud through Legato's speak tool:
// the words, in the Reeve's violet, so the agent need not write them too.
export function SaidBubble({ text, status }: SaidBubbleProps) {
  return (
    <div className="flex justify-start px-4 py-2">
      <div
        role="group"
        aria-label="Said out loud"
        className={`max-w-[75%] rounded-lg px-3 py-2 text-body-dense text-lw-text whitespace-pre-wrap break-words ${reeveCallout}`}
      >
        <div className="mb-1 flex items-center gap-2 text-xs font-medium text-[var(--theme-keyword,#c4b5fd)]">
          <span className="flex items-center gap-1.5"><Volume2 aria-hidden="true" size={12} className="shrink-0" />Said</span>
          {status === "not_spoken" && <span className="text-lw-error">Not spoken</span>}
        </div>
        <div>{text}</div>
      </div>
    </div>
  )
}
