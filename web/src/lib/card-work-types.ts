// The `work` of a card, a task, an agent and a run, as the server sends it
// (service.CardWork, service.RunWork): what cardWork.ts draws. The fields are
// named as a work item's (workItems.ts).

// A step of a run, a review loop, an agent, or the request id.
export interface WorkActOn { task_id?: string; slot?: string; run_id?: string; step?: string; loop_id?: string; id?: string }

export interface WorkWaiting { id: number; since: string; until: string; text: string; choice?: string }

export interface CardDecision {
  id: string
  kind: string
  verb: string
  target: string
  reason: string
  since?: string
  last_known?: boolean
  choices?: { id: string; label: string }[]
  // The run it is of, and that run's step.
  run?: { id: string; step?: string }
  // What its choices, or its one act, are taken on, and what was pressed of it.
  on?: WorkActOn
  waiting?: WorkWaiting
}

export interface CardWork {
  task_id: string
  key: string
  state: string
  // Absent for one done before today.
  lane?: "needs_you" | "stalled" | "blocked" | "moving" | "done"
  reason?: string
  pass?: number
  last_progress_at?: string
  decision?: CardDecision
  // Its other decisions; a review loop's are its own.
  also?: CardDecision[]
  behind: string[]
  worker?: { instance_id: string; name: string; as_of?: string }
  as_of: string
}

// RunWork is what a run shows of the work: the item it is tied to, and those
// of its decisions that are this run's.
export interface RunWork {
  item?: CardWork
  decisions: CardDecision[]
}
