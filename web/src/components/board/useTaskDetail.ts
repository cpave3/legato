import { useCallback, useMemo, useState } from "react"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { fetchCard, fetchCardFull } from "../../lib/board"
import type { CardDetail } from "../../lib/board-types"
import { errorMessage } from "./boardOverlay"

// The task whose details are open, and what its details can do by
// themselves. A copy says so only when announced: the keys' are silent.
export function useTaskDetail() {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const [card, setCard] = useState<CardDetail | null>(null)
  // Set before the card is read.
  const [id, setId] = useState<string | null>(null)

  const open = useCallback(async (taskId: string) => {
    setId(taskId)
    try {
      setCard(await fetchCard(baseUrl, taskId))
    } catch (error) {
      setId(null)
      addToast(errorMessage(error, "Could not load task details"), "error")
    }
  }, [baseUrl, addToast])

  const close = useCallback(() => {
    setCard(null)
    setId(null)
  }, [])

  return useMemo(() => {
    const copy = async (read: () => string | null | Promise<string | null>, done: string, failed: string) => {
      try {
        const text = await read()
        if (text === null) return
        await navigator.clipboard.writeText(text)
        if (done) addToast(done, "success")
      } catch (error) {
        addToast(errorMessage(error, failed), "error")
      }
    }
    return {
      card,
      id,
      open,
      close,
      setCard,
      // Reads the open task again, saying failed when it could not.
      reread: async (failed: string) => {
        if (!id) return
        try {
          setCard(await fetchCard(baseUrl, id))
        } catch (error) {
          addToast(errorMessage(error, failed), "error")
        }
      },
      copyDescription: (announce: boolean) =>
        copy(() => card?.description_md || null, announce ? "Description copied" : "", "Could not copy the task description"),
      copyFull: (announce: boolean) =>
        copy(() => id && fetchCardFull(baseUrl, id), announce ? "Full task context copied" : "", "Could not copy the full task context"),
    }
  }, [card, id, open, close, baseUrl, addToast])
}

export type TaskDetail = ReturnType<typeof useTaskDetail>
