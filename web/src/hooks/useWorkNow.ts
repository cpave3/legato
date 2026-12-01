import { useAnswered, type Retry } from "./useAnswered"
import { clock, engineLate } from "../lib/mission"
import type { WorkView } from "../lib/workItems"
import { useWorkItems } from "./useWorkItems"

// WorkNow is the work as it was last read, and whether anything may act on it.
export interface WorkNow {
  view?: WorkView
  // Nothing acts: no states are worked out, or none were read yet.
  off: boolean
  late: { title: string; detail: string } | null
  retry: Retry
}

// useWorkNow is whether the states a surface shows are current, as Mission
// Control has it. what names what is shown, in the sentence that it is late.
export function useWorkNow(now: number, what: string, enabled = true): WorkNow {
  const query = useWorkItems(enabled)
  const { retry, unanswered } = useAnswered(query, now)
  const view = query.data
  if (!view) return { view, off: true, retry, late: query.isError ? { title: "Legato did not say where work stands.", detail: query.error.message } : null }
  const late = unanswered || engineLate(view.sources)
  const from = clock(view.as_of, now)
  return { view, off: late, retry, late: late ? {
    title: unanswered ? "Legato is not answering." : `Legato stopped working out states at ${from}.`,
    detail: `${what} from ${from}. Buttons are off until it answers.`,
  } : null }
}
