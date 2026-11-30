import { useEffect, useState } from "react"

const showEmptyKey = "legato:board-show-empty"

function initialShowEmpty(): boolean {
  try {
    return localStorage.getItem(showEmptyKey) === "true"
  } catch {
    return false
  }
}

// Whether the board shows its empty columns, remembered by the browser.
export function useShowEmpty() {
  const [showEmpty, setShowEmpty] = useState(initialShowEmpty)
  useEffect(() => {
    try {
      localStorage.setItem(showEmptyKey, String(showEmpty))
    } catch {
      // Remembering the choice is a convenience; the board works without it.
    }
  }, [showEmpty])
  return [showEmpty, setShowEmpty] as const
}
