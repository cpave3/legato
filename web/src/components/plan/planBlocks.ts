// The blocks of a plan's Markdown that can take a comment: pure, so the
// document and the comment box read a block the same way.
import { designFenceName } from "../../lib/designEmbed"
import type { PlanComment } from "../../lib/plan"

type SourcePosition = { start?: { offset?: number }; end?: { offset?: number } }
export type MarkdownNode = { position?: SourcePosition; properties?: Record<string, unknown> }
type MdastNode = { data?: { hProperties?: Record<string, unknown> } }
type Root = { children?: MdastNode[] }

// A block's start and end are bytes of the revision, as the server anchors
// comments; the character offsets slice the Markdown here.
export type SelectedBlock = { start: number; end: number; characterStart: number; characterEnd: number; text: string; label: string }

export const RANGE_LABEL = "Comment on selected blocks"

// remarkOutermostBlocks marks the top-level blocks, the only ones that take
// a comment: a list is one block, not one per item.
export function remarkOutermostBlocks() {
  return (tree: Root) => {
    for (const node of tree.children ?? []) {
      node.data ??= {}
      node.data.hProperties ??= {}
      node.data.hProperties["data-plan-outer"] = "true"
    }
  }
}

function byteOffset(source: string, characterOffset: number) {
  return new TextEncoder().encode(source.slice(0, characterOffset)).length
}

function isOutermost(node?: MarkdownNode) {
  return node?.properties?.dataPlanOuter === "true" || node?.properties?.["data-plan-outer"] === "true"
}

function blockLabel(text: string, kind: string) {
  // A block that is one image is named by what the image shows, not by the
  // Markdown that places it.
  const image = /^!\[([^\]]*)\]\([^)]*\)$/.exec(text.trim())
  if (image) return `Comment on image ${image[1] || "with no description"}`
  // A design the plan embeds is named by its design, as an image is by
  // what it shows; the comment is on the block, not a pin on a frame.
  const design = designFenceName(text)
  if (design) return `Comment on design ${design}`
  const excerpt = text.replace(/^#{1,6}\s+/, "").replace(/^[-*>+\d.)\s]+/, "").replace(/\s+/g, " ").trim().slice(0, 72)
  return `Comment on ${kind} beginning ${excerpt}`
}

// sourceBlock is the block a rendered node comes from, or null when it is
// not one that takes a comment.
export function sourceBlock(markdown: string, node: MarkdownNode | undefined, kind: string): SelectedBlock | null {
  const start = node?.position?.start?.offset
  const end = node?.position?.end?.offset
  if (start === undefined || end === undefined || end <= start) return null
  const text = markdown.slice(start, end)
  const fencedCode = kind === "code block" && /^(?:```|~~~)/.test(text)
  if (!isOutermost(node) && !fencedCode) return null
  return { start: byteOffset(markdown, start), end: byteOffset(markdown, end), characterStart: start, characterEnd: end, text, label: blockLabel(text, kind) }
}

// spanBlocks is the range from one block to another, either way round.
export function spanBlocks(markdown: string, first: SelectedBlock, last: SelectedBlock): SelectedBlock {
  const characterStart = Math.min(first.characterStart, last.characterStart)
  const characterEnd = Math.max(first.characterEnd, last.characterEnd)
  return { start: Math.min(first.start, last.start), end: Math.max(first.end, last.end), characterStart, characterEnd, text: markdown.slice(characterStart, characterEnd), label: RANGE_LABEL }
}

export function selectionName(block: SelectedBlock) {
  return block.label === RANGE_LABEL ? RANGE_LABEL : "Comment on selected block"
}

function anchored(comment: PlanComment): comment is PlanComment & { selection_start: number; selection_end: number } {
  return comment.selection_start !== undefined && comment.selection_end !== undefined
}

// blockThreads are a block's comments: those that start at it, those whose
// range covers it (which mark it commented), and the critic's findings that
// start in it.
export function blockThreads(block: SelectedBlock, comments: PlanComment[], findings: PlanComment[]) {
  return {
    comments: comments.filter(item => item.selection_start === block.start),
    covered: comments.filter(anchored).filter(item => item.selection_start <= block.start && item.selection_end >= block.end),
    findings: findings.filter(item => item.selection_start !== undefined && item.selection_start >= block.start && item.selection_start < block.end),
  }
}

export function commentState(comments: PlanComment[]) {
  if (comments.some(comment => comment.submitted_at)) return "submitted"
  if (comments.length > 0) return "draft"
  return undefined
}

// selectionFields are what a new comment says of the block it is on; a
// general comment says nothing.
export function selectionFields(block: SelectedBlock | null) {
  return block ? { selection_start: block.start, selection_end: block.end, selected_text: block.text } : {}
}
