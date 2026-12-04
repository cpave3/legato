import { useState } from "react"
import { offsetOf } from "../../lib/workflowFiles"

type Range = { from: number; to: number }

// useYamlCursor ties YAML mode's outline to the editor beside it (LEG-512):
// the cursor marks a row, and a row (or Show on a broken file) moves the
// cursor. Each jump has its own seq, so a jump to the same place still moves.
export function useYamlCursor() {
  const [cursor, setCursor] = useState<number | undefined>(undefined)
  const [jump, setJump] = useState<Range & { seq: number } | undefined>(undefined)
  const jumpTo = (range: Range) => setJump(previous => ({ ...range, seq: (previous?.seq ?? 0) + 1 }))
  const jumpToLine = (text: string, line?: number) => {
    if (!line) return
    const at = offsetOf(text, line, 1)
    jumpTo({ from: at, to: at })
  }
  return { cursor, setCursor, jump, jumpTo, jumpToLine }
}

export type YamlCursor = ReturnType<typeof useYamlCursor>
