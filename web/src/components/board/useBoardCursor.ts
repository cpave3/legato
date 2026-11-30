import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useSearchParams } from "react-router-dom"
import { isColumnCollapsed } from "../../lib/boardColumns"
import type { BoardColumn } from "../../lib/board-types"

const HIGHLIGHT_MS = 8_000

interface Place {
  col: number
  row: number
}

// The next column the cursor can rest in, from one step in the given
// direction: a folded column is passed over. Stays put at either end.
function stepColumn(columns: BoardColumn[], from: number, step: -1 | 1, showEmpty: boolean): number {
  for (let index = from + step; index >= 0 && index < columns.length; index += step) {
    if (!isColumnCollapsed(columns, index, showEmpty)) return index
  }
  return from
}

function placeOf(columns: BoardColumn[], cardId: string): Place | null {
  for (let col = 0; col < columns.length; col++) {
    const row = columns[col].cards.findIndex((card) => card.id === cardId)
    if (row >= 0) return { col, row }
  }
  return null
}

// Where the cursor must go when it cannot rest where it is: its column is
// gone or folded, or its card is.
function corrected(columns: BoardColumn[], { col, row }: Place, showEmpty: boolean): Place | null {
  if (col >= columns.length && columns.length > 0) return { col: columns.length - 1, row: 0 }
  if (isColumnCollapsed(columns, col, showEmpty)) {
    const open = stepColumn(columns, col, 1, showEmpty)
    return { col: open !== col ? open : stepColumn(columns, col, -1, showEmpty), row: 0 }
  }
  const last = (columns[col]?.cards.length ?? 0) - 1
  return row > last && last >= 0 ? { col, row: last } : null
}

// The task ?highlight_task= names: the cursor goes to it and it is marked for
// a while, after which the address no longer names it. One the board does not
// show leaves the address too.
function useHighlight(columns: BoardColumn[], loading: boolean, goTo: (place: Place) => void): string | null {
  const [searchParams, setSearchParams] = useSearchParams()
  const requestedId = searchParams.get("highlight_task")
  const [highlightedId, setHighlightedId] = useState<string | null>(null)

  const forget = useCallback(() => {
    const next = new URLSearchParams(searchParams)
    next.delete("highlight_task")
    setSearchParams(next, { replace: true })
  }, [searchParams, setSearchParams])

  useEffect(() => {
    if (!requestedId) {
      setHighlightedId(null)
      return
    }
    const place = placeOf(columns, requestedId)
    if (!place) return
    goTo(place)
    setHighlightedId(requestedId)
  }, [columns, requestedId, goTo])

  useEffect(() => {
    if (!highlightedId) return
    const timeout = window.setTimeout(() => {
      setHighlightedId(null)
      forget()
    }, HIGHLIGHT_MS)
    return () => window.clearTimeout(timeout)
  }, [highlightedId, forget])

  useEffect(() => {
    if (!requestedId || highlightedId || loading) return
    const timeout = window.setTimeout(forget, HIGHLIGHT_MS)
    return () => window.clearTimeout(timeout)
  }, [highlightedId, loading, requestedId, forget])

  return highlightedId
}

// The board's cursor, over the columns as they are shown.
export function useBoardCursor(columns: BoardColumn[], showEmpty: boolean, loading: boolean) {
  const [col, setCol] = useState(0)
  const [row, setRow] = useState(0)
  // A card that was moved: the cursor goes with it once the board shows it in
  // its new place.
  const movedCardId = useRef<string | null>(null)
  const follow = useCallback((cardId: string) => { movedCardId.current = cardId }, [])
  const goTo = useCallback((place: Place) => {
    setCol(place.col)
    setRow(place.row)
  }, [])

  const highlightedId = useHighlight(columns, loading, goTo)

  // Keeps the cursor on a card as the board changes, or on the one moved.
  useEffect(() => {
    const moved = movedCardId.current ? placeOf(columns, movedCardId.current) : null
    movedCardId.current = null
    const place = moved ?? corrected(columns, { col, row }, showEmpty)
    if (place) goTo(place)
  }, [columns, col, row, showEmpty, goTo])

  const cursor = useMemo(() => {
    const column = columns[col]
    const lastRow = (column?.cards.length ?? 0) - 1
    return {
      col,
      row,
      column,
      card: column?.cards[row] ?? null,
      goTo,
      follow,
      toTop: () => setRow(0),
      toBottom: () => setRow(Math.max(0, lastRow)),
      up: () => setRow((r) => Math.max(0, r - 1)),
      down: () => setRow((r) => Math.min(lastRow, r + 1)),
      stepColumn: (step: -1 | 1) => goTo({ col: stepColumn(columns, col, step, showEmpty), row: 0 }),
      toColumn: (index: number) => { if (index < columns.length) goTo({ col: index, row: 0 }) },
    }
  }, [columns, col, row, showEmpty, goTo, follow])

  return { cursor, highlightedId }
}

export type BoardCursor = ReturnType<typeof useBoardCursor>["cursor"]
