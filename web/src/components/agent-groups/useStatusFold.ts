import { useCallback, useState } from "react"
import type { GlanceSection } from "../../lib/agentStage"

// StatusFold is which status groups of the agent list are folded away, for
// this visit (LEG-873). The list leaves out their rows, and the number keys
// their agents.
export interface StatusFold {
  isFolded: (section: GlanceSection) => boolean
  fold: (section: GlanceSection) => void
}

// useStatusFold keeps the folded status groups; fold folds one, or unfolds
// it when folded.
export function useStatusFold(): StatusFold {
  const [folded, setFolded] = useState<ReadonlySet<GlanceSection>>(new Set())
  const isFolded = useCallback((section: GlanceSection) => folded.has(section), [folded])
  const fold = useCallback((section: GlanceSection) => setFolded((current) => {
    const next = new Set(current)
    if (!next.delete(section)) next.add(section)
    return next
  }), [])
  return { isFolded, fold }
}
