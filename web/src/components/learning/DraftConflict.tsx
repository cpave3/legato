import type { Learning } from "../../lib/learning"
import { Button } from "../ui/Button"

interface DraftConflictProps {
  learning: Learning
  draftRevision: number
  busy: boolean
  onKeep: () => void
  onDiscard: () => void
}

// DraftConflict shows when the learning moved on under the operator's
// draft. Category and tags are named because the summary above does not
// show them.
export function DraftConflict({ learning, draftRevision, busy, onKeep, onDiscard }: DraftConflictProps) {
  return <div role="alert" className="space-y-3 rounded-lg border border-lw-error p-3 text-sm">
    <p>Your draft uses revision {draftRevision}. The latest is revision {learning.revision}. Keeping your draft replaces the latest editable fields when you save.</p>
    <dl className="space-y-1">
      <div><dt className="inline font-medium">Latest category: </dt><dd className="inline">{learning.category || "None"}</dd></div>
      <div><dt className="inline font-medium">Latest tags: </dt><dd className="inline">{learning.tags?.join(", ") || "None"}</dd></div>
    </dl>
    <div className="flex flex-wrap gap-2">
      <Button variant="outline" type="button" disabled={busy} onClick={onKeep}>Keep draft on revision {learning.revision}</Button>
      <Button variant="outline" type="button" disabled={busy} onClick={onDiscard}>Discard draft</Button>
    </div>
  </div>
}
