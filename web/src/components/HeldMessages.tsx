import { CirclePause } from "lucide-react"
import { parseLegatoMessage } from "../lib/legatoMessage"

const MESSAGES_SHOWN = 5

// What a message is from, and its first line: "peer LEG-9", "review pass".
function heldLine(text: string): { from: string; words: string } {
  const message = parseLegatoMessage(text)
  if (!message) return { from: "you", words: text }
  return { from: message.peer ? `peer ${message.peer}` : message.label, words: message.body.trim() }
}

// HeldMessages says that the agent's session was stopped from its terminal, so
// it takes nothing but the operator's words, and lists what waits for them.
export function HeldMessages({ messages }: { messages: string[] }) {
  if (messages.length === 0) return null
  const more = messages.length - MESSAGES_SHOWN
  return (
    <section role="status" aria-label="Held messages" className="px-3.5 pt-2 text-xs">
      <p className="m-0 flex items-start gap-1.5 text-lw-needs">
        <CirclePause size={14} aria-hidden="true" className="mt-px shrink-0" />
        <span>Held: this session was stopped. Your next message will start it again.</span>
      </p>
      <ol className="m-0 mt-1 flex list-none flex-col gap-0.5 p-0 pl-5 text-lw-text-2">
        {messages.slice(0, MESSAGES_SHOWN).map((text, index) => {
          const { from, words } = heldLine(text)
          return (
            <li key={index} className="flex min-w-0 gap-2" title={text}>
              <span className="shrink-0 text-lw-faint">{from}</span>
              <span className="min-w-0 truncate">{words}</span>
            </li>
          )
        })}
        {more > 0 && <li>{more} more</li>}
      </ol>
    </section>
  )
}
