import { CheckCheck, CircleDot, OctagonAlert } from "lucide-react"
import { useState } from "react"
import { reasonText } from "../../lib/nativeAgentView"
import type { PlanComment } from "../../lib/plan"
import { submitOnModEnter } from "../design/commentHelpers"
import { Button } from "../ui/Button"
import { Chip } from "../ui/Chip"
import { fieldClass } from "./fields"
import { findingOpen, resolutionLabel } from "./planParts"

// The operator's own comments wear the accent's tint.
const commentBox = "rounded-md bg-lw-accent-soft p-2 text-sm text-lw-text"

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
    <textarea aria-label="Edit comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={event => submitOnModEnter(event, () => void save())} className={fieldClass}/>
    {error && <p role="alert" className="mt-1 text-xs text-lw-error">{error}</p>}
    <div className="mt-2 flex gap-2"><Button size="sm" disabled={blocked} onClick={() => void save()}>{saving ? "Saving…" : "Save"}</Button><Button variant="ghost" size="sm" disabled={saving} onClick={cancel}>Cancel</Button></div>
  </div>
  return <div className={commentBox}>
    <p>{comment.body}</p>
    <div className="mt-1 flex items-center justify-between"><Chip>{comment.submitted_at ? "Submitted" : "Draft"}</Chip>{onSave && <button type="button" aria-label="Edit comment" onClick={() => setEditing(true)} className="min-h-6 rounded-md px-1 text-xs text-lw-text-2 hover:text-lw-link">Edit</button>}</div>
  </div>
}

function sentence(word: string) {
  return word.charAt(0).toUpperCase() + word.slice(1)
}

// CriticFinding is a critic's finding (LEG-766): read-only, styled apart
// from the operator's comments, with its severity, round and how the author
// resolved it.
export function CriticFinding({ comment, showQuote = false }: { comment: PlanComment; showQuote?: boolean }) {
  const blocking = comment.severity === "blocking"
  const open = findingOpen(comment)
  return <div data-critic-finding className="rounded-md border border-lw-line bg-lw-surface p-2 text-sm text-lw-text">
    <div className="flex flex-wrap items-center gap-2 text-xs">
      <Chip tone={blocking ? "error" : "neutral"} icon={blocking ? OctagonAlert : undefined}>{sentence(comment.severity || "finding")}</Chip>
      <span className="text-lw-text-2">Critic{comment.round ? `, round ${comment.round}` : ""}</span>
      <Chip tone={open ? "idle" : "done"} icon={open ? CircleDot : CheckCheck} className="ml-auto">{resolutionLabel(comment.resolution)}</Chip>
    </div>
    <p className="mt-1 font-medium">{comment.title || comment.body}</p>
    {comment.detail && comment.detail !== comment.title && <p className="mt-1 text-lw-text-2">{comment.detail}</p>}
    {showQuote && comment.selected_text && <blockquote className="mt-1 line-clamp-3 border-l-2 border-lw-line-strong pl-2 text-xs text-lw-text-2">{comment.selected_text}</blockquote>}
    {comment.resolution_quote && <p className="mt-1 text-xs text-lw-text-2">Resolved with: “{comment.resolution_quote}”</p>}
  </div>
}

// The operator's comments, editable through onUpdate unless it is missing.
export function CommentList({ comments, onUpdate }: { comments: PlanComment[]; onUpdate?: (comment: PlanComment, body: string) => Promise<void> }) {
  return <>{comments.map(comment => <EditableComment key={comment.id} comment={comment} onSave={onUpdate && (body => onUpdate(comment, body))}/>)}</>
}
