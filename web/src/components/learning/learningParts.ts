// What the Learning pages read from a learning: pure, so the list, the
// detail page and its form read them the same way.
import type { Learning } from "../../lib/learning"

// splitTags reads a comma-separated tag field, dropping empty entries.
export function splitTags(text: string): string[] {
  return text.split(",").map(value => value.trim()).filter(Boolean)
}

// offersPrompt says whether a learning can be given to agents' prompts:
// only an accepted one can.
export function offersPrompt(status: string): boolean {
  return status === "validated" || status === "incorporated"
}

export interface LearningDraft {
  claim: string
  rationale: string
  scope: string
  projectKey: string
  category: string
  tags: string
}

export function draftFrom(learning: Learning): LearningDraft {
  return {
    claim: learning.claim,
    rationale: learning.rationale ?? "",
    scope: learning.scope,
    projectKey: learning.project_key ?? "",
    category: learning.category ?? "",
    tags: learning.tags?.join(", ") ?? "",
  }
}

// editBody is what an edit submits: a user learning has no project key,
// whatever the field held before the scope changed.
export function editBody(draft: LearningDraft, revision: number) {
  return {
    revision,
    claim: draft.claim,
    rationale: draft.rationale,
    scope: draft.scope,
    project_key: draft.scope === "project" ? draft.projectKey : "",
    category: draft.category,
    tags: splitTags(draft.tags),
  }
}

export function refreshLabel(loading: boolean, needsRefresh: boolean): string {
  if (loading) return "Refreshing…"
  if (needsRefresh) return "Refresh latest"
  return "Refresh"
}

export function promptReach(learning: Learning): string {
  if (learning.scope === "user") return "Applies to new agents in every repository."
  return `Applies only when the task resolves to ${learning.project_key}.`
}
