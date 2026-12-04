import { useCallback, useState } from "react"

type Entry = { text: string; label: string; typing: boolean; at?: number }

// sealed: after Undo or Redo, typing starts a new step rather than
// changing the one returned to.
type History = { entries: Entry[]; index: number; sealed?: boolean }

const TYPING_PAUSE = 1000

export type EditHistory = ReturnType<typeof useEditHistory>

// pushed is the history with text as its newest step: typing goes on
// changing the step it began, until a pause, an Undo or Redo, or another
// kind of change.
function pushed(previous: History, text: string, label: string, typing: boolean): History {
  const here = previous.entries[previous.index]
  if (here && here.text === text) return previous
  const now = Date.now()
  if (typing && here?.typing && !previous.sealed && now - (here.at ?? now) < TYPING_PAUSE) {
    const entries = [...previous.entries.slice(0, previous.index), { ...here, text, at: now }]
    return { entries, index: previous.index }
  }
  const entries = [...previous.entries.slice(0, previous.index + 1), { text, label, typing, at: now }]
  return { entries, index: entries.length - 1 }
}

// useEditHistory is the text's undo history, across the YAML and Visual
// modes: each builder change is a step; typing in YAML is one step until the
// next change of another kind, or a pause of TYPING_PAUSE. The YAML editor
// keeps no history of its own: its Undo and Redo keys come here.
export function useEditHistory(initial: string | null) {
  const [state, setState] = useState<History>(() => ({ entries: initial === null ? [] : [{ text: initial, label: "", typing: false }], index: 0 }))
  const current = state.entries[state.index]
  const reset = useCallback((text: string) => setState({ entries: [{ text, label: "", typing: false }], index: 0 }), [])
  const push = useCallback((text: string, label: string, typing = false) => setState(previous => pushed(previous, text, label, typing)), [])
  const undo = useCallback(() => setState(previous => ({ ...previous, index: Math.max(0, previous.index - 1), sealed: true })), [])
  const redo = useCallback(() => setState(previous => ({ ...previous, index: Math.min(previous.entries.length - 1, previous.index + 1), sealed: true })), [])
  return {
    text: current ? current.text : null,
    canUndo: state.index > 0,
    canRedo: state.index < state.entries.length - 1,
    undoLabel: current?.label ?? "",
    redoLabel: state.entries[state.index + 1]?.label ?? "",
    reset,
    push,
    undo,
    redo,
  }
}
