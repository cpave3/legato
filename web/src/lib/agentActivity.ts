// An agent's recent activity, as the server gives it: one state for each
// stretch of time (agents.sparkline_window split into buckets), oldest
// first, "" for a stretch it was idle.

const nowWords: Record<string, string> = { working: "working", waiting: "waiting", error: "in error" }

// activityLabel says the strip in words, for its accessible name and its
// tooltip: how much of it the agent worked, waited and failed, and what it
// does in the newest stretch.
export function activityLabel(states: string[]): string {
  if (states.length === 0) return "No recent activity"
  const count = (state: string) => states.filter((s) => s === state).length
  const waited = count("waiting")
  const errors = count("error")
  const parts = [
    `worked in ${count("working")} of ${states.length} stretches`,
    waited > 0 && `waited in ${waited}`,
    errors > 0 && `${errors} with an error`,
    `now ${nowWords[states[states.length - 1]] ?? "idle"}`,
  ]
  return `Recent activity: ${parts.filter(Boolean).join(", ")}`
}

const pressure: Record<string, number> = { error: 3, waiting: 2, working: 1 }

// mergeTimelines is the strip of a task with several agents: in each
// stretch, the most pressing state of any of them. Timelines line up at
// their newest stretch.
export function mergeTimelines(timelines: (string[] | undefined)[]): string[] {
  const present = timelines.filter((t): t is string[] => Boolean(t?.length))
  const length = Math.max(0, ...present.map((t) => t.length))
  return Array.from({ length }, (_, index) => {
    let best = ""
    for (const timeline of present) {
      const state = timeline[timeline.length - length + index] ?? ""
      if ((pressure[state] ?? 0) > (pressure[best] ?? 0)) best = state
    }
    return best
  })
}
