import { apiFetch } from "./api"
import type { CardWork } from "./card-work-types"
import type { WorkDecision, WorkUnblocks } from "./workItems"

// An action may say what to ask before it runs (confirmation), and a
// navigate action may go somewhere of its own (href): an http(s) address
// outside Legato, such as a task on a worker, or a path of this web UI.
// A copy action carries text: a client copies it and calls nothing.
export type AttentionAction = { id: string; label: string; kind: "navigate" | "execute" | "copy"; intent?: string; requires_text?: boolean; requires_confirmation?: boolean; confirmation?: string; href?: string; text?: string; picks?: "macro" }
export type AttentionNavigation = { kind: string; target: string }
export type AttentionItem = {
  id: string
  producer: string
  signal_kind: string
  source_key: string
  source_revision: string
  task_id?: string
  title: string
  reason: string
  detail?: string
  category: string
  urgency: string
  navigation: AttentionNavigation
  actions: AttentionAction[] | null
  status: string
  // needs_you, alert or fyi; absent from an older server.
  tier?: "needs_you" | "alert" | "fyi"
  // Its place in the one order, from 1; absent from an older server.
  rank?: number
  // A decision goes once it is made; absent for what can be dismissed.
  no_dismiss?: boolean
  // What makes it a decision of a work item: the decision, its item's state,
  // key and page.
  decision?: WorkDecision & { unblocks?: WorkUnblocks }
  work?: CardWork
  task_key?: string
  work_href?: string
  created_at: string
  updated_at: string
}

export async function fetchAttention(baseUrl: string): Promise<AttentionItem[]> {
  const resp = await apiFetch(baseUrl, "/api/attention")
  if (!resp.ok) throw new Error(await resp.text())
  const body = await resp.json()
  return body.items ?? []
}

// An action Legato refused because what it would start is going already,
// with where (href, a path of this web UI), which the page opens instead:
// Start review passes on a pull request a review loop holds.
export class AttentionElsewhereError extends Error {
  readonly href: string

  constructor(message: string, href: string) {
    super(message)
    this.name = "AttentionElsewhereError"
    this.href = href
  }
}

export async function executeAttentionAction(baseUrl: string, id: string, actionId: string, revision: string, opts?: { confirmed?: boolean; text?: string }): Promise<void> {
  const resp = await apiFetch(baseUrl, `/api/attention/${encodeURIComponent(id)}/actions/${encodeURIComponent(actionId)}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ expected_revision: revision, confirmed: opts?.confirmed ?? false, text: opts?.text ?? "" }),
  })
  if (resp.ok || resp.status === 204) return
  const body = await resp.text()
  if (resp.status === 409) {
    try {
      const parsed = JSON.parse(body) as { error?: unknown; href?: unknown }
      if (typeof parsed.href === "string" && parsed.href.startsWith("/")) {
        throw new AttentionElsewhereError(typeof parsed.error === "string" ? parsed.error : body, parsed.href)
      }
    } catch (error) {
      if (error instanceof AttentionElsewhereError) throw error
    }
  }
  throw new Error(body)
}

export async function dismissAttentionItem(baseUrl: string, id: string, revision: string): Promise<void> {
  const resp = await apiFetch(baseUrl, `/api/attention/${encodeURIComponent(id)}/dismiss`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ expected_revision: revision }),
  })
  if (!resp.ok && resp.status !== 204) throw new Error(await resp.text())
}
