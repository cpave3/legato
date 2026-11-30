import { useCallback, useMemo } from "react"
import { useToast } from "../../hooks/useToast"
import type { BoardCard } from "../../lib/board-types"

// The tasks away on a worker, which change only there: what refuses one here.
export function useAwayTasks(cards: BoardCard[]) {
  const { addToast } = useToast()
  const awayOf = useCallback((id: string) => cards.find((card) => card.id === id)?.away, [cards])
  const refuse = useCallback((card: { id: string; title?: string } | null): boolean => {
    const away = card ? awayOf(card.id) : undefined
    if (!away) return false
    addToast(`${card?.title || card?.id} is away on ${away.worker}: it can change only there until it comes back`, "info")
    return true
  }, [awayOf, addToast])
  // What the Away lane's Return, Recall and Return all done did; the board
  // refreshes by itself once a task is home.
  const notice = useCallback((text: string, error: boolean) => addToast(text, error ? "error" : "success"), [addToast])
  return useMemo(() => ({ awayOf, refuse, notice }), [awayOf, refuse, notice])
}

export type AwayTasks = ReturnType<typeof useAwayTasks>
