// couldNot is what a failed action says (DESIGN.md § Voice & Content
// Strategy): "Could not <what>: <why>", the why from the error when it has
// one.
export function couldNot(what: string, reason: unknown): string {
  const why = reason instanceof Error ? reason.message.trim() : ""
  return why ? `Could not ${what}: ${why}` : `Could not ${what}`
}
