import { useCallback, useEffect, useRef, useState } from "react"

const GLITCH_DURATION_MS = 500

// The glitch drawn over the terminal for a moment as it switches agents,
// unless the browser turned it off.
export function useGlitch() {
  const [glitching, setGlitching] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const trigger = useCallback(() => {
    if (localStorage.getItem("legato:glitch-effect") === "false") return
    if (timer.current) clearTimeout(timer.current)
    setGlitching(true)
    timer.current = setTimeout(() => setGlitching(false), GLITCH_DURATION_MS)
  }, [])

  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current)
  }, [])

  return { glitching, trigger }
}
