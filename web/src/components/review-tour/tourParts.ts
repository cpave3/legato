// What a review tour's page reads from the tour: pure, so each part of the
// page reads it the same way.
import type { DocumentImage } from "../../lib/documentImages"
import type { FileDiff, ReviewHunkNote, ReviewPassView, ReviewStep, ReviewTourView } from "../../lib/review"

// A step's risk in the ink of the state it asks of the reviewer; the word
// beside it says which.
export const riskColor: Record<string, string> = {
  low: "text-lw-text-2",
  medium: "text-lw-needs",
  high: "text-lw-error",
  unsure: "text-lw-done",
}

// sentence gives a word from the server ("chapter", "ready") in sentence
// case for a label.
export function sentence(word: string): string {
  return word ? word[0].toUpperCase() + word.slice(1) : word
}

// A document with no image files: one list, so that what is drawn from it
// keeps its identity.
export const NO_IMAGES: DocumentImage[] = []

export type TourNotice = { message: string; variant: "success" | "warning" }

// sentNotice says a call went through, or the warning the server gave with
// it (an agent that could not be told yet).
export function sentNotice(warning: string | undefined, success: string): TourNotice {
  return warning ? { message: warning, variant: "warning" } : { message: success, variant: "success" }
}

// A commit step is the history a chapter is cut from: it is listed apart and
// not counted as left to review.
export function isChapter(step: ReviewStep): boolean {
  return step.kind !== "commit"
}

// tourPasses is the tour's passes and the one under review, the newest. A
// tour from before passes has its steps on itself.
export function tourPasses(data: ReviewTourView | null) {
  const passes = data?.passes ?? []
  const activePass: ReviewPassView | undefined = passes[passes.length - 1]
  return { passes, activePass }
}

export function reviewProgress(steps: ReviewStep[]) {
  const chapters = steps.filter(isChapter)
  return { reviewed: chapters.filter((step) => step.reviewed_at).length, reviewable: chapters.length }
}

// stepRecords is what the current pass holds of a step: its questions and
// answers, its hunk notes, and the pass's requested changes.
export function stepRecords(data: ReviewTourView, activePass: ReviewPassView | undefined, step: ReviewStep | undefined) {
  const messages = activePass?.messages ?? data.messages
  const hunkNotes = activePass?.hunk_notes ?? data.hunk_notes
  return {
    messages: step ? messages.filter((message) => message.step_id === step.id) : [],
    hunkNotes: step ? hunkNotes.filter((note) => note.step_id === step.id) : [],
    findings: activePass?.findings ?? [],
  }
}

// unmatchedHunkNotes are the notes whose hunk the step's diff no longer has.
export function unmatchedHunkNotes(diff: FileDiff[], notes: ReviewHunkNote[]): ReviewHunkNote[] {
  const onFile = (note: ReviewHunkNote, file: FileDiff) => note.file_path === file.new_path || note.file_path === file.old_path
  return notes.filter((note) => !diff.some((file) => onFile(note, file) && file.hunks.some((hunk) => hunk.anchor === note.hunk_anchor)))
}
