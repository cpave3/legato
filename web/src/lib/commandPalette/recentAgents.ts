const MAX_RECENT = 3
const PREFIX = "legato:palette-recent:"

function storageKey(baseUrl: string): string {
  return `${PREFIX}${baseUrl || "local"}`
}

export function readRecentAgents(baseUrl: string): string[] {
  try {
    const raw = localStorage.getItem(storageKey(baseUrl))
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === "string").slice(0, MAX_RECENT) : []
  } catch { // codeeval-ignore lost-errors/error-to-success: storage can throw in private windows or hold corrupt JSON; an empty recent list is safe
    return []
  }
}

export function recordRecentAgent(baseUrl: string, taskId: string): void {
  if (!taskId) return
  try {
    const next = [taskId, ...readRecentAgents(baseUrl).filter((id) => id !== taskId)].slice(0, MAX_RECENT)
    localStorage.setItem(storageKey(baseUrl), JSON.stringify(next))
  } catch { // codeeval-ignore lost-errors/empty-handler: storage can throw in private windows or when full; opening the agent still succeeds
  }
}
