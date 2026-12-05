// What the plan page reads from a plan's comments and choices: pure, so
// each part of the page reads them the same way.
import { isCriticComment, type PlanComment, type PlanOption, type PlanQuestion, type PlanView } from "../../lib/plan"

// A critic's finding (LEG-766) is shown under one of these filters.
export type FindingFilter = "all" | "blocking" | "open"
export const findingFilters: FindingFilter[] = ["all", "blocking", "open"]
export const findingFilterLabels: Record<FindingFilter, string> = { all: "All", blocking: "Blocking", open: "Open" }

const resolutionLabels: Record<string, string> = { open: "Open", edited: "Edited", out_of_scope: "Out of scope" }

export function resolutionLabel(resolution?: string) {
  if (!resolution) return "Open"
  return resolutionLabels[resolution] ?? resolution.replace(/_/g, " ")
}

export function findingOpen(comment: PlanComment) {
  return !comment.resolution || comment.resolution === "open"
}

export function findingShown(comment: PlanComment, filter: FindingFilter) {
  switch (filter) {
    case "blocking": return comment.severity === "blocking"
    case "open": return findingOpen(comment)
    default: return true
  }
}

// revisionComments are one revision's comments as its document draws them:
// the operator's on their blocks or under the document, the critic's
// findings (those the filter shows) likewise.
export function revisionComments(comments: PlanComment[], revisionID: string, filter: FindingFilter) {
  const ofRevision = comments.filter(item => item.revision_id === revisionID)
  const operator = ofRevision.filter(item => !isCriticComment(item))
  const allFindings = ofRevision.filter(isCriticComment)
  const findings = allFindings.filter(item => findingShown(item, filter))
  return {
    findingCount: allFindings.length,
    anchored: operator.filter(item => item.selection_start !== undefined && item.selection_end !== undefined),
    general: operator.filter(item => !item.selected_text),
    anchoredFindings: findings.filter(item => item.selection_start !== undefined),
    generalFindings: findings.filter(item => item.selection_start === undefined),
  }
}

// otherRevisionFindings are the critic's findings raised against other
// revisions: what a revision answered.
export function otherRevisionFindings(comments: PlanComment[], revisionID: string, filter: FindingFilter) {
  return comments.filter(item => item.revision_id !== revisionID && isCriticComment(item) && findingShown(item, filter))
}

// priorRevisionComments are the operator's comments on blocks of other
// revisions.
export function priorRevisionComments(comments: PlanComment[], revisionID: string) {
  return comments.filter(item => item.revision_id !== revisionID && item.selected_text && !isCriticComment(item))
}

export function unansweredCount(view: PlanView) {
  return view.questions.filter(item => item.required && !view.responses.some(response => response.question_id === item.id)).length
}

export function questionOptions(question: PlanQuestion) {
  return JSON.parse(question.options_json || "[]") as PlanOption[]
}

export function chosenValues(response?: { values_json: string }) {
  return response ? JSON.parse(response.values_json || "[]") as string[] : []
}

// toggledValues are a choice's values once an option is clicked: the one
// option of a single choice, else the option added or taken away.
export function toggledValues(question: PlanQuestion, selected: string[], option: string) {
  if (question.kind === "single_choice") return [option]
  return selected.includes(option) ? selected.filter(value => value !== option) : [...selected, option]
}
