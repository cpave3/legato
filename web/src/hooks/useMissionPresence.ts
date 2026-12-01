import { useEffect, useState } from "react"
import { pageInFront } from "../lib/pageInFront"
import { onShellLeave, onShellReturn } from "../lib/mobileShell"
import { useWebSocket } from "./useWebSocket"

// How often the page says it again while it holds: the server forgets one it
// has not heard from for 45 s, as when a connection died without a word.
const AGAIN_MS = 15_000

// useMissionPresence tells the server while the operator is on Mission
// Control, or on one work item of it, with the page in front: then the Reeve
// says nothing of what they see there. The server forgets it when the
// connection ends, so it is said again on each new one. A server too old to
// know the message answers an error that concerns nothing on the page.
export function useMissionPresence(pathname: string): void {
  const { connected, connectionGeneration, send } = useWebSocket()
  const mission = pathname === "/mission" || pathname.startsWith("/mission/")
  const [inFront, setInFront] = useState(pageInFront)

  useEffect(() => {
    const look = () => setInFront(pageInFront())
    const events = ["focus", "blur"] as const
    for (const event of events) window.addEventListener(event, look)
    document.addEventListener("visibilitychange", look)
    const stopLeave = onShellLeave(() => setInFront(false))
    const stopReturn = onShellReturn(look)
    return () => {
      for (const event of events) window.removeEventListener(event, look)
      document.removeEventListener("visibilitychange", look)
      stopLeave()
      stopReturn()
    }
  }, [])

  const here = mission && inFront
  useEffect(() => {
    if (!connected || !here) return
    const say = () => { send({ type: "viewing", kind: "mission" }) }
    say()
    const again = window.setInterval(say, AGAIN_MS)
    return () => {
      window.clearInterval(again)
      send({ type: "viewing", kind: "" })
    }
  }, [connected, connectionGeneration, here, send])
}
