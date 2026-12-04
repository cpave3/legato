import { MAX_PINS_PER_BATCH, type PinTarget, type ScopeBatchResult, type ScopeDraft, type SentPin, type SentPinState } from "../scope-types"

// What the overlay shows and is doing, shared by its parts.
export type OverlayState = {
  pinning: boolean
  drafts: ScopeDraft[]
  // The site's sent pins, as Legato last reported them.
  sentPins: SentPin[]
  // Resolved pins the person cleared from the page.
  cleared: Set<string>
  sending: boolean
  destroyed: boolean
}

export const STATE_LABELS: Record<SentPinState, string> = { sent: "Sent", delivered: "Delivered", fixed: "Fixed", wont_fix: "Won't fix" }
export const STATE_GLYPHS: Record<SentPinState, string> = { sent: "↑", delivered: "→", fixed: "✓", wont_fix: "✕" }
const RESOLVED = new Set<SentPinState>(["fixed", "wont_fix"])

export const isResolved = (pin: SentPin): boolean => RESOLVED.has(pin.state)

export const messageOf = (error: unknown): string => (error instanceof Error ? error.message : String(error))

export function pathOf(url: string): string {
  try {
    const parsed = new URL(url)
    return `${parsed.pathname}${parsed.search}`
  } catch {
    return url
  }
}

// "1 pin", "3 pins".
export const plural = (count: number, noun: string): string => (count === 1 ? `1 ${noun}` : `${count} ${noun}s`)

// The sent pins shown: all but the resolved ones cleared.
export const visibleSent = (state: OverlayState): SentPin[] => state.sentPins.filter((pin) => !(isResolved(pin) && state.cleared.has(pin.id)))

// What can be done with a sent pin from the page: a resolved one reopened,
// one no agent has taken withdrawn.
export function sentAction(pin: SentPin): "reopen" | "withdraw" | null {
  if (isResolved(pin)) return "reopen"
  return pin.state === "sent" ? "withdraw" : null
}

// The element a sent pin was made on, as a target to find on the page.
export function sentTarget(pin: SentPin): PinTarget {
  const selectors = pin.selectors ?? (pin.selector ? [pin.selector] : [])
  return { selectors, text: pin.text ?? "", box: pin.box }
}

// An element as a short selector, such as button#save.primary.
export function describeElement(element: Element): string {
  const tag = element.tagName.toLowerCase()
  const id = element.id ? `#${element.id}` : ""
  const classes = [...element.classList].slice(0, 2).map((name) => `.${name}`).join("")
  return `${tag}${id}${classes}`
}

export function sendLabel(sending: boolean, drafts: number): string {
  if (sending) return "Sending…"
  return `Send ${plural(Math.min(drafts, MAX_PINS_PER_BATCH), "pin")}`
}

// What Send says once Legato has a batch: who has it, and what is left.
export function sentMessage(result: ScopeBatchResult, sent: number, left: number, origin: string): string {
  const lines = [`Sent ${plural(sent, "pin")} to Legato.`, deliveryLine(result, origin)]
  if (left > 0) lines.push(`${plural(left, "draft")} left: send again.`)
  return lines.join("\n")
}

function deliveryLine(result: ScopeBatchResult, origin: string): string {
  if (!result.subscribed) return `They wait in Legato's pool until an agent subscribes to ${origin}.`
  if (result.delivered) return "The agent subscribed to this site has them."
  return "An agent is subscribed to this site; it gets them next."
}
