import { useSyncExternalStore } from "react"

export const ANIMATED_AGENT_ACTIVITY_KEY = "legato:animated-agent-activity"

export function animatedAgentActivityEnabled(): boolean {
  return localStorage.getItem(ANIMATED_AGENT_ACTIVITY_KEY) !== "false"
}

export function setAnimatedAgentActivityEnabled(enabled: boolean): void {
  localStorage.setItem(ANIMATED_AGENT_ACTIVITY_KEY, enabled ? "true" : "false")
}

// Whether the agent sidebar draws each agent's tool logo before its ID
// (LEG-1049). On unless turned off in Settings › Appearance.
export const AGENT_TOOL_LOGOS_KEY = "legato:agent-tool-logos"
const AGENT_TOOL_LOGOS_CHANGED = "legato:agent-tool-logos-changed"

export function agentToolLogosEnabled(): boolean {
  // codeeval-ignore lost-errors/error-to-success: storage can throw (a private window, blocked site data); the default, on, is used then
  try { return localStorage.getItem(AGENT_TOOL_LOGOS_KEY) !== "false" } catch { return true }
}

export function setAgentToolLogosEnabled(enabled: boolean): void {
  // codeeval-ignore lost-errors/empty-handler: storage can throw (a private window, blocked site data); the choice then holds only until reload
  try { localStorage.setItem(AGENT_TOOL_LOGOS_KEY, enabled ? "true" : "false") } catch { /* not remembered */ }
  window.dispatchEvent(new Event(AGENT_TOOL_LOGOS_CHANGED))
}

function subscribeAgentToolLogos(onChange: () => void): () => void {
  const onStorage = (event: StorageEvent) => { if (event.key === null || event.key === AGENT_TOOL_LOGOS_KEY) onChange() }
  window.addEventListener(AGENT_TOOL_LOGOS_CHANGED, onChange)
  window.addEventListener("storage", onStorage)
  return () => {
    window.removeEventListener(AGENT_TOOL_LOGOS_CHANGED, onChange)
    window.removeEventListener("storage", onStorage)
  }
}

// useAgentToolLogos follows the setting as it changes, in this tab or another.
export function useAgentToolLogos(): boolean {
  return useSyncExternalStore(subscribeAgentToolLogos, agentToolLogosEnabled, () => true)
}
