import { apiFetch } from "./api"
import { ok } from "./responseBody"

// restartLegato asks every Legato process of the server's instance to
// restart in place (POST /api/restart). The connection drops for a moment.
export async function restartLegato(baseUrl: string): Promise<void> {
  const response = await apiFetch(baseUrl, "/api/restart", { method: "POST" })
  await ok(response)
}
