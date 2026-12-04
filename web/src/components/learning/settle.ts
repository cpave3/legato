import { reasonText } from "../../lib/nativeAgentView"

export type Settled<T> = { value: T } | { error: string }

// settle waits for a request and says how it ended, or null when the page
// has moved on by then and the answer is not wanted.
export async function settle<T>(request: () => Promise<T>, wanted: () => boolean): Promise<Settled<T> | null> {
  let outcome: Settled<T>
  try {
    outcome = { value: await request() }
  } catch (cause) {
    outcome = { error: reasonText(cause) }
  }
  return wanted() ? outcome : null
}
