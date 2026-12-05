import { useRef, type RefObject } from "react"
import { Send, X } from "lucide-react"
import { useId } from "react"
import { useMediaQuery } from "../../hooks/useMediaQuery"
import type { DocumentImage } from "../../lib/documentImages"
import type { PlanComment, PlanView } from "../../lib/plan"
import { ReviewMessageBody } from "../ReviewMessageBody"
import { Button } from "../ui/Button"
import { SectionLabel } from "../ui/SectionLabel"
import { useModalLayer } from "../ui/useModalLayer"
import { fieldClass } from "../document/fields"
import { selectionName, type SelectedBlock } from "./planBlocks"
import { submitOnModEnter } from "../design/commentHelpers"
import { otherRevisionFindings, priorRevisionComments, type FindingFilter } from "./planParts"
import { CriticFinding } from "./PlanComments"
import { PlanQuestionControl } from "./PlanQuestionControl"
import type { PlanFeedback } from "./usePlanFeedback"

// A message with no image files: one list, so that what is drawn from it
// keeps its identity.
const NO_IMAGES: DocumentImage[] = []

function Choices({ view, feedback, disabled }: { view: PlanView; feedback: PlanFeedback; disabled: boolean }) {
  if (view.questions.length === 0) return null
  return <><SectionLabel>Choices</SectionLabel><div className="mt-3 space-y-4">
    {view.questions.map(item => <PlanQuestionControl key={item.id} question={item} response={view.responses.find(response => response.question_id === item.id)} disabled={disabled} onRespond={body => feedback.respond(item.key, body)}/>)}
  </div></>
}

// OtherRevisionFindings are the critic's findings raised against other
// revisions, each with the words it was about and how it was resolved.
function OtherRevisionFindings({ findings }: { findings: PlanComment[] }) {
  if (findings.length === 0) return null
  return <div className="mt-4 border-t border-lw-line pt-4"><SectionLabel>Findings on other revisions ({findings.length})</SectionLabel><div className="mt-2 space-y-2">{findings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></div>
}

function PriorRevisionFeedback({ comments }: { comments: PlanComment[] }) {
  if (comments.length === 0) return null
  return <details className="mt-4 text-sm text-lw-text-2"><summary className="min-h-6 cursor-pointer text-xs font-medium">Prior revision feedback ({comments.length})</summary><div className="mt-2 space-y-2">
    {comments.map(item => <div key={item.id} className="rounded-md border border-lw-line p-2"><blockquote className="line-clamp-2 border-l-2 border-lw-line-strong pl-2 text-xs">{item.selected_text}</blockquote><p className="mt-1 text-lw-text">{item.body}</p></div>)}
  </div></details>
}

// CommentBox adds a draft comment on the selected block or range, else on
// the whole plan.
function CommentBox({ feedback, selectedBlock, onClearSelection, input, priorComments }: { feedback: PlanFeedback; selectedBlock: SelectedBlock | null; onClearSelection: () => void; input: RefObject<HTMLTextAreaElement | null>; priorComments: PlanComment[] }) {
  const field = useId()
  const submit = () => {
    if (feedback.canComment) void feedback.submitComment()
  }
  // The field's visible label names what the comment is on.
  return <div className="mt-4 border-t border-lw-line pt-4"><label htmlFor={field} className="text-xs font-medium text-lw-text-2">{selectedBlock ? selectionName(selectedBlock) : "General comment"}</label>
    {selectedBlock && <div className="mt-2 rounded-md bg-lw-accent-soft p-2 text-xs text-lw-accent-text"><span className="line-clamp-3">{selectedBlock.text}</span><button type="button" aria-label="Clear selected block" onClick={onClearSelection} className="mt-1 flex min-h-6 items-center gap-1 text-lw-text-2 hover:text-lw-text"><X size={12} aria-hidden="true"/> Clear</button></div>}
    <textarea id={field} ref={input} value={feedback.comment} onChange={event => feedback.setComment(event.target.value)} onKeyDown={event => submitOnModEnter(event, submit)} placeholder={selectedBlock ? "Comment on this block…" : "Leave general feedback…"} className={`mt-2 ${fieldClass}`}/>
    <Button variant="secondary" size="sm" disabled={!feedback.canComment} onClick={submit} className="mt-2">{feedback.busy ? "Saving…" : "Add draft comment"}</Button>
    <PriorRevisionFeedback comments={priorComments}/>
  </div>
}

// Conversation is the questions put to the plan's agent and its answers.
function Conversation({ view, feedback }: { view: PlanView; feedback: PlanFeedback }) {
  const field = useId()
  const ask = () => {
    if (feedback.canAsk) void feedback.ask()
  }
  return <div className="mt-6 border-t border-lw-line pt-4"><SectionLabel>Questions &amp; answers</SectionLabel>
    {view.messages.length > 0 && <div className="mt-3 space-y-2">{view.messages.map(message => <div key={message.id} className={`rounded-md p-2 text-sm ${message.author === "user" ? "bg-lw-accent-soft" : "bg-lw-raised"}`}><ReviewMessageBody body={message.body} images={view.message_images?.[message.id] ?? NO_IMAGES}/></div>)}</div>}
    <label htmlFor={field} className="mt-3 block text-xs font-medium text-lw-text-2">Ask the agent</label>
    <div className="mt-2 flex items-start gap-2"><textarea id={field} value={feedback.question} onChange={event => feedback.setQuestion(event.target.value)} onKeyDown={event => submitOnModEnter(event, ask)} className={`min-w-0 flex-1 ${fieldClass}`} placeholder="Why this approach?"/><Button variant="outline" size="sm" disabled={!feedback.canAsk} onClick={ask} className="min-h-11 md:min-h-9"><Send size={14} aria-hidden="true"/>Send</Button></div>
  </div>
}

// PlanFeedbackPanel is the side panel: choices, findings on other
// revisions, the comment box (on the latest revision only) and the
// conversation. On a phone it opens as a dialog over the plan.
export function PlanFeedbackPanel({ view, feedback, viewingLatest, findingFilter, selectedBlock, onClearSelection, commentInput, open, onClose }: {
  view: PlanView
  feedback: PlanFeedback
  viewingLatest: boolean
  findingFilter: FindingFilter
  selectedBlock: SelectedBlock | null
  onClearSelection: () => void
  commentInput: RefObject<HTMLTextAreaElement | null>
  open: boolean
  onClose: () => void
}) {
  const phone = useMediaQuery("(max-width: 1023px)")
  const panel = useRef<HTMLElement>(null)
  const modal = phone && open
  useModalLayer({ open: modal, onClose, containerRef: panel })
  const revisionID = view.revision.id
  return <aside ref={panel} role={modal ? "dialog" : undefined} aria-modal={modal || undefined} aria-label="Plan feedback" tabIndex={-1} className={`${open ? "fixed inset-2 z-50 flex shadow-[var(--shadow-lw-overlay)]" : "hidden"} min-h-0 flex-col overflow-y-auto rounded-xl border border-lw-line bg-lw-surface p-4 text-lw-text lg:static lg:flex lg:rounded-none lg:border-y-0 lg:border-r-0 lg:bg-lw-ground lg:shadow-none`}>
    <div className="-mx-4 -mt-4 mb-4 flex min-h-14 shrink-0 items-center justify-between border-b border-lw-line px-4 lg:hidden">
      <h2 className="text-base font-semibold">Plan feedback</h2>
      <button type="button" aria-label="Close feedback" onClick={onClose} className="flex size-11 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><X size={18} aria-hidden="true"/></button>
    </div>
    <Choices view={view} feedback={feedback} disabled={feedback.busy || !viewingLatest}/>
    <OtherRevisionFindings findings={otherRevisionFindings(feedback.comments, revisionID, findingFilter)}/>
    {viewingLatest && <CommentBox feedback={feedback} selectedBlock={selectedBlock} onClearSelection={onClearSelection} input={commentInput} priorComments={priorRevisionComments(feedback.comments, revisionID)}/>}
    <Conversation view={view} feedback={feedback}/>
  </aside>
}
