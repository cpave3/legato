import { useState } from "react"
import { reasonText } from "../../lib/nativeAgentView"
import type { PlanComment } from "../../lib/plan"
import { submitOnModEnter } from "../design/commentHelpers"
import { findingOpen, resolutionLabel } from "./planParts"

const commentBox = "rounded bg-indigo-950/35 p-2 text-sm text-zinc-200"

// EditableComment is one of the operator's comments. Without onSave it is
// read-only, as on an earlier revision.
export function EditableComment({ comment, onSave }: { comment: PlanComment; onSave?: (body: string) => Promise<void> }) {
  const [editing, setEditing] = useState(false)
  const [body, setBody] = useState(comment.body)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const blocked = saving || !body.trim()

  async function save() {
    if (blocked) return
    setSaving(true)
    setError(null)
    try {
      await onSave?.(body.trim())
      setEditing(false)
    } catch (cause) {
      setError(reasonText(cause))
    } finally {
      setSaving(false)
    }
  }

  function cancel() {
    setBody(comment.body)
    setError(null)
    setEditing(false)
  }

  if (editing) return <div className={commentBox}>
    <textarea aria-label="Edit comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={event => submitOnModEnter(event, () => void save())} className="w-full rounded border border-zinc-700 bg-zinc-900 p-2"/>
    {error && <p role="alert" className="mt-1 text-xs text-red-300">{error}</p>}
    <div className="mt-2 flex gap-2"><button disabled={blocked} onClick={() => void save()} className="text-xs text-indigo-300">{saving ? "Saving…" : "Save"}</button><button disabled={saving} onClick={cancel} className="text-xs text-zinc-400">Cancel</button></div>
  </div>
  return <div className={commentBox}>
    <p>{comment.body}</p>
    <div className="mt-1 flex items-center justify-between"><span className="text-[10px] font-semibold uppercase tracking-wide text-indigo-300">{comment.submitted_at ? "Submitted" : "Draft"}</span>{onSave && <button aria-label="Edit comment" onClick={() => setEditing(true)} className="text-xs text-zinc-400 hover:text-indigo-300">Edit</button>}</div>
  </div>
}

// CriticFinding is a critic's finding (LEG-766): read-only, styled apart
// from the operator's comments, with its severity, round and how the author
// resolved it.
export function CriticFinding({ comment, showQuote = false }: { comment: PlanComment; showQuote?: boolean }) {
  const blocking = comment.severity === "blocking"
  const open = findingOpen(comment)
  return <div data-critic-finding className="rounded border border-amber-800/50 bg-amber-950/20 p-2 text-sm text-zinc-200">
    <div className="flex flex-wrap items-center gap-2 text-[10px] font-semibold uppercase tracking-wide">
      <span className={`rounded px-1.5 py-0.5 ${blocking ? "bg-red-900/60 text-red-200" : "bg-zinc-800 text-zinc-300"}`}>{comment.severity || "finding"}</span>
      <span className="text-amber-300/80">Critic{comment.round ? ` · round ${comment.round}` : ""}</span>
      <span className={`ml-auto rounded px-1.5 py-0.5 ${open ? "bg-zinc-800 text-zinc-400" : "bg-emerald-900/50 text-emerald-200"}`}>{resolutionLabel(comment.resolution)}</span>
    </div>
    <p className="mt-1 font-medium">{comment.title || comment.body}</p>
    {comment.detail && comment.detail !== comment.title && <p className="mt-1 text-zinc-300">{comment.detail}</p>}
    {showQuote && comment.selected_text && <blockquote className="mt-1 line-clamp-3 border-l border-amber-700/60 pl-2 text-xs text-zinc-400">{comment.selected_text}</blockquote>}
    {comment.resolution_quote && <p className="mt-1 text-xs text-emerald-200/80">Resolved with: “{comment.resolution_quote}”</p>}
  </div>
}

// The operator's comments, editable through onUpdate unless it is missing.
export function CommentList({ comments, onUpdate }: { comments: PlanComment[]; onUpdate?: (comment: PlanComment, body: string) => Promise<void> }) {
  return <>{comments.map(comment => <EditableComment key={comment.id} comment={comment} onSave={onUpdate && (body => onUpdate(comment, body))}/>)}</>
}
