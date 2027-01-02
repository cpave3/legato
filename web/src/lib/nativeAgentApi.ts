import { apiFetch } from "./api"
import type { NativeToolItem } from "./nativeAgentSync"
import { textOrEmpty } from "./responseBody"

// postAgentJson posts a JSON body to one of a native agent's endpoints
// (model, modes, bang, ...), under /api/agents/<agent>/chimera/.
export function postAgentJson(baseUrl: string, agentId: string, endpoint: string, body: unknown): Promise<Response> {
  return apiFetch(baseUrl, `/api/agents/${agentId}/chimera/${endpoint}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  })
}

// fetchToolCall reads one tool call of an agent's conversation in full.
export async function fetchToolCall(baseUrl: string, agentId: string, callId: string): Promise<Pick<NativeToolItem, "args" | "result" | "error">> {
  const response = await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(agentId)}/chimera/tool-calls/${encodeURIComponent(callId)}`)
  if (!response.ok) throw new Error(await textOrEmpty(response) || `request failed (${response.status})`)
  const { args, result, error } = await response.json() as NativeToolItem
  return { args: args ?? {}, result, error }
}
