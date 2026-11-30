import { useCallback, useRef, useState } from "react"
import type { PromptState, WSMessage } from "../../lib/agentWire"

function detectsByDefault(): boolean {
  return localStorage.getItem("legato:prompt-detection") !== "false"
}

// The prompt the selected agent's terminal shows, as the server detects it,
// and whether detection is on for that agent.
export function usePanePrompt(selectedId: string | null, send: (message: WSMessage) => unknown) {
  const [prompt, setPrompt] = useState<PromptState | null>(null)
  // Per-agent override; an agent not in the map uses the global default.
  const [overrides, setOverrides] = useState<Record<string, boolean>>({})
  // The type of the prompt dismissed, so the same one is not shown again.
  const dismissedType = useRef<string | null>(null)

  const enabled = (selectedId ? overrides[selectedId] : undefined) ?? detectsByDefault()

  const hear = useCallback((msg: WSMessage) => {
    if (msg.type !== "prompt_state" || msg.agent_id !== selectedId || !msg.prompt) return
    if (dismissedType.current === msg.prompt.type) return
    setPrompt(msg.prompt)
  }, [selectedId])

  // Hides the prompt; the same one shows when it is detected again.
  const hide = useCallback(() => setPrompt(null), [])

  // Lets a dismissed prompt show again.
  const allowDismissed = useCallback(() => { dismissedType.current = null }, [])

  const dismiss = useCallback(() => {
    if (prompt) dismissedType.current = prompt.type
    setPrompt(null)
  }, [prompt])

  const detect = useCallback(() => {
    if (!selectedId) return
    allowDismissed()
    send({ type: "detect_prompt", agent_id: selectedId })
  }, [selectedId, send, allowDismissed])

  const toggle = useCallback(() => {
    if (!selectedId) return
    setOverrides((prev) => ({ ...prev, [selectedId]: !(prev[selectedId] ?? detectsByDefault()) }))
    // Turning it off hides the prompt on screen too.
    if (overrides[selectedId] ?? detectsByDefault()) hide()
  }, [selectedId, overrides, hide])

  return { shown: enabled ? prompt : null, enabled, hear, hide, allowDismissed, dismiss, detect, toggle }
}
