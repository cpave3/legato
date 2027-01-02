import { apiFetch } from "./api"

export interface NavigationSummary {
  attention: number
  review: number
  plans: number
  // Designs waiting for the operator; absent from an older server.
  designs?: number
  workflow_attention: number
  agents: number
  // Learnings waiting for a decision; absent from an older server.
  learning?: number
  // Approvals waiting for the person; absent from an older server.
  approvals?: number
  // Paired instances' Reeve change sets waiting for their person.
  peer_approvals?: number
  // What the Attention rail shows (its view of Attention); absent from an
  // older server.
  rail?: number
  // The rows of Needs you on Mission Control: those sure to need the
  // operator, and all with those last known. Absent from an older server.
  mission?: { min: number; max: number }
}

export function attentionWaiting(summary?: NavigationSummary): number {
  return (summary?.rail ?? 0) + (summary?.peer_approvals ?? 0)
}

export async function fetchNavigationSummary(baseUrl: string): Promise<NavigationSummary> {
  const response = await apiFetch(baseUrl, "/api/navigation-summary")
  if (!response.ok) throw new Error(await response.text())
  return response.json()
}
