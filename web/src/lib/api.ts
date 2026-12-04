import { getToken } from "./auth"
import { textOrEmpty } from "./responseBody"

// Kept here for the callers that read them from the API client.
export { ok, serverError } from "./responseBody"

/**
 * Fetch wrapper that prepends the active server's base URL and includes
 * the auth token. Use instead of raw fetch() for all API calls.
 */
export function apiFetch(baseUrl: string, path: string, init?: RequestInit): Promise<Response> {
  const url = baseUrl ? `${baseUrl}${path}` : path
  const token = getToken(baseUrl || undefined)
  const headers: Record<string, string> = {
    ...(init?.headers as Record<string, string> ?? {}),
  }
  if (token) {
    headers["Authorization"] = `Bearer ${token}`
  }
  return fetch(url, { ...init, headers })
}

export async function toggleAgentNotify(baseUrl: string, taskId: string, enabled: boolean): Promise<void> {
  const res = await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(taskId)}/notify`, {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  })
  if (!res.ok) {
    throw new Error(await textOrEmpty(res) || `request failed (${res.status})`)
  }
}
