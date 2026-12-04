import { useCallback, useState } from "react"
import type { WSMessage } from "../../lib/agentWire"
import { useGlitch } from "./useGlitch"

// The selected agent's terminal: the keys typed to it, its redraw and the
// glitch drawn over it as it switches agents.
export function useAgentTerminal(selectedId: string | null, send: (message: WSMessage) => unknown) {
  // Counts the terminal's reconnects: a new one attaches a new tmux client,
  // which redraws the whole screen.
  const [attach, setAttach] = useState(0)
  const glitch = useGlitch()

  const sendKeys = useCallback((keys: string) => {
    if (selectedId) send({ type: "send_keys", agent_id: selectedId, keys })
  }, [selectedId, send])

  const refresh = useCallback(() => {
    if (!selectedId) return
    send({ type: "refresh_pane", agent_id: selectedId })
    setAttach((n) => n + 1)
  }, [selectedId, send])

  return { attach, glitch, sendKeys, refresh }
}

export type AgentTerminal = ReturnType<typeof useAgentTerminal>
