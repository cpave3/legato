import { useState } from "react"
import { cn } from "../../lib/utils"
import type { DesignComment, DesignFrame } from "../../lib/design"
import { Button } from "../ui/Button"
import { orderComments, submitOnModEnter } from "./commentHelpers"
import { useAction } from "../../hooks/useAction"

const HINT_SHOWN = 120

function clip(text: string, max: number) {
  return text.length > max ? `${text.slice(0, max)}…` : text
}

/**
 * What a frame said is at a pin: a selector and the element's text. It is
 * the frame's own word, so it is plain text here, clipped, and nothing more.
 */
export function DesignHintText({ selector, text }: { selector?: string; text?: string }) {
  const parts = [selector && clip(selector, HINT_SHOWN), text && `“${clip(text, HINT_SHOWN)}”`].filter(Boolean)
  if (parts.length === 0) return null
  return <p className="mt-1 truncate font-lw-mono text-[11px] text-lw-faint" title={[selector, text].filter(Boolean).join(" · ")}>{parts.join(" · ")}</p>
}

/** How a comment stands beside the shown revision. */
export interface CommentPlace {
  number?: number
  frameName?: string
  frameGone: boolean
  // The revision it was made on, when that is not the one shown.
  otherRevision?: number
}

function PinNumber({ number, other }: { number?: number; other: boolean }) {
  if (number === undefined) return <span className="font-semibold uppercase tracking-wide text-lw-faint">General</span>
  return <span className={cn("flex size-5 items-center justify-center rounded-full font-lw-mono text-[11px] font-semibold", other ? "border border-dashed border-lw-accent text-lw-accent-text" : "bg-lw-accent text-lw-ground")}>{number}</span>
}

function CommentHeader({ comment, place }: { comment: DesignComment; place: CommentPlace }) {
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-lw-text-2">
      <PinNumber number={place.number} other={place.otherRevision !== undefined} />
      {place.frameName && <span>{place.frameName}</span>}
      {place.frameGone && <span className="font-lw-mono">{comment.frame_id}</span>}
      {place.otherRevision !== undefined && <span className="text-lw-faint">from revision {place.otherRevision}</span>}
      {place.frameGone && <span className="text-lw-needs">frame not in this revision</span>}
      {comment.resolved_at && <span className="text-lw-live">Resolved</span>}
      <span className="ml-auto text-[10px] uppercase tracking-wide text-lw-faint">{comment.submitted_at ? "Sent" : "Draft"}</span>
    </div>
  )
}

function CommentEditor({ initial, onSave, onDone }: { initial: string; onSave: (body: string) => Promise<void>; onDone: () => void }) {
  const [body, setBody] = useState(initial)
  const { busy, error, run } = useAction()
  const save = async () => { if (body.trim() && await run(() => onSave(body.trim()))) onDone() }
  return (
    <div className="mt-2">
      <textarea aria-label="Edit comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={event => submitOnModEnter(event, () => void save())} className="w-full rounded border border-lw-line-strong bg-lw-ground p-2 text-sm text-lw-text" />
      {error && <p role="alert" className="mt-1 text-xs text-lw-error">{error}</p>}
      <div className="mt-1 flex gap-3">
        <button type="button" disabled={busy || !body.trim()} onClick={() => void save()} className="text-xs text-lw-link">{busy ? "Saving…" : "Save"}</button>
        <button type="button" disabled={busy} onClick={onDone} className="text-xs text-lw-text-2">Cancel</button>
      </div>
    </div>
  )
}

function CommentText({ body, onSelect }: { body: string; onSelect?: () => void }) {
  if (!onSelect) return <p className="mt-1 whitespace-pre-wrap text-lw-text">{body}</p>
  return <button type="button" onClick={onSelect} title="Show on the canvas" className="mt-1 block w-full cursor-pointer whitespace-pre-wrap text-left text-lw-text hover:text-lw-link">{body}</button>
}

function CommentActions({ resolved, onEdit, onResolve }: { resolved: boolean; onEdit: () => void; onResolve: (resolved: boolean) => Promise<void> }) {
  const { busy, error, run } = useAction()
  return (
    <>
      {error && <p role="alert" className="mt-1 text-xs text-lw-error">{error}</p>}
      <div className="mt-2 flex gap-3 text-xs">
        <button type="button" aria-label="Edit comment" onClick={onEdit} className="text-lw-text-2 hover:text-lw-link">Edit</button>
        <button type="button" disabled={busy} aria-label={resolved ? "Reopen comment" : "Resolve comment"} onClick={() => void run(() => onResolve(!resolved))} className="text-lw-text-2 hover:text-lw-link">{resolved ? "Reopen" : "Resolve"}</button>
      </div>
    </>
  )
}

export function CommentItem({ comment, place, selected, onSelect, onSave, onResolve }: {
  comment: DesignComment
  place: CommentPlace
  selected: boolean
  onSelect?: () => void
  onSave: (body: string) => Promise<void>
  onResolve: (resolved: boolean) => Promise<void>
}) {
  const [editing, setEditing] = useState(false)
  return (
    <article data-comment-id={comment.id} className={cn("rounded-lg border bg-lw-surface p-3 text-[13px]", selected ? "border-lw-accent" : "border-lw-line", comment.resolved_at && "opacity-60")}>
      <CommentHeader comment={comment} place={place} />
      <DesignHintText selector={comment.hint_selector} text={comment.hint_text} />
      {editing
        ? <CommentEditor initial={comment.body} onSave={onSave} onDone={() => setEditing(false)} />
        : <><CommentText body={comment.body} onSelect={onSelect} /><CommentActions resolved={!!comment.resolved_at} onEdit={() => setEditing(true)} onResolve={onResolve} /></>}
    </article>
  )
}

export function GeneralCommentForm({ onAdd }: { onAdd: (body: string) => Promise<void> }) {
  const [body, setBody] = useState("")
  const { busy, error, run } = useAction()
  const add = async () => { if (body.trim() && !busy && await run(() => onAdd(body.trim()))) setBody("") }
  return (
    <div>
      <h2 className="text-xs font-semibold uppercase tracking-wide text-lw-faint">General comment</h2>
      <textarea aria-label="General design comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={event => submitOnModEnter(event, () => void add())} placeholder="Feedback on the whole design…" className="mt-2 w-full rounded border border-lw-line-strong bg-lw-ground p-2 text-sm text-lw-text" />
      {error && <p role="alert" className="mt-1 text-xs text-lw-error">{error}</p>}
      <Button size="sm" disabled={busy || !body.trim()} onClick={() => void add()} className="mt-1">{busy ? "Saving…" : "Add comment"}</Button>
    </div>
  )
}

function placeOf(comment: DesignComment, names: Map<string, string>, numbers: Map<string, number>, shownRevision: number): CommentPlace {
  const frameId = comment.frame_id
  return {
    number: numbers.get(comment.id),
    frameName: frameId ? names.get(frameId) : undefined,
    frameGone: !!frameId && !names.has(frameId),
    otherRevision: comment.revision !== shownRevision ? comment.revision : undefined,
  }
}

export function DesignComments({ comments, frames, numbers, shownRevision, selected, onSelect, onSave, onResolve, onAddGeneral }: {
  comments: DesignComment[]
  frames: DesignFrame[]
  numbers: Map<string, number>
  shownRevision: number
  selected: string | null
  onSelect: (comment: DesignComment) => void
  onSave: (comment: DesignComment, body: string) => Promise<void>
  onResolve: (comment: DesignComment, resolved: boolean) => Promise<void>
  onAddGeneral: (body: string) => Promise<void>
}) {
  const names = new Map(frames.map(frame => [frame.id, frame.name]))
  return (
    <section role="region" aria-label="Design comments" className="flex flex-col gap-3">
      <GeneralCommentForm onAdd={onAddGeneral} />
      <h2 className="text-xs font-semibold uppercase tracking-wide text-lw-faint">Comments ({comments.length})</h2>
      {comments.length === 0 && <p className="text-xs text-lw-faint">No comments yet. Turn on Pin and click a frame to pin one.</p>}
      {orderComments(comments).map(comment => {
        const place = placeOf(comment, names, numbers, shownRevision)
        // A pin on a frame that is shown can be found on the canvas.
        const findable = place.number !== undefined && !place.frameGone
        return (
          <CommentItem
            key={`${comment.id}:${comment.body}`}
            comment={comment}
            place={place}
            selected={selected === comment.id}
            onSelect={findable ? () => onSelect(comment) : undefined}
            onSave={next => onSave(comment, next)}
            onResolve={resolved => onResolve(comment, resolved)}
          />
        )
      })}
    </section>
  )
}
