import { useRef, type RefObject } from "react"
import { Send, X } from "lucide-react"
import { useMediaQuery } from "../../hooks/useMediaQuery"
import type { DocumentImage } from "../../lib/documentImages"
import type { PlanComment, PlanView } from "../../lib/plan"
import { ReviewMessageBody } from "../ReviewMessageBody"
import { Button } from "../ui/Button"
import { useModalLayer } from "../ui/useModalLayer"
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
  return <><h2 className="text-xs font-semibold uppercase text-zinc-500">Choices</h2><div className="mt-3 space-y-4">
    {view.questions.map(item => <PlanQuestionControl key={item.id} question={item} response={view.responses.find(response => response.question_id === item.id)} disabled={disabled} onRespond={body => feedback.respond(item.key, body)}/>)}
  </div></>
}

// OtherRevisionFindings are the critic's findings raised against other
// revisions, each with the words it was about and how it was resolved.
function OtherRevisionFindings({ findings }: { findings: PlanComment[] }) {
  if (findings.length === 0) return null
  return <div className="mt-4 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">Findings on other revisions ({findings.length})</h2><div className="mt-2 space-y-2">{findings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></div>
}

function PriorRevisionFeedback({ comments }: { comments: PlanComment[] }) {
  if (comments.length === 0) return null
  return <details className="mt-4 text-sm text-zinc-400"><summary className="cursor-pointer text-xs font-semibold uppercase text-zinc-500">Prior revision feedback ({comments.length})</summary><div className="mt-2 space-y-2">
    {comments.map(item => <div key={item.id} className="rounded border border-zinc-800 p-2"><blockquote className="line-clamp-2 border-l border-zinc-700 pl-2 text-xs text-zinc-500">{item.selected_text}</blockquote><p className="mt-1">{item.body}</p></div>)}
  </div></details>
}

// CommentBox adds a draft comment on the selected block or range, else on
// the whole plan.
function CommentBox({ feedback, selectedBlock, onClearSelection, input, priorComments }: { feedback: PlanFeedback; selectedBlock: SelectedBlock | null; onClearSelection: () => void; input: RefObject<HTMLTextAreaElement | null>; priorComments: PlanComment[] }) {
  const submit = () => {
    if (feedback.canComment) void feedback.submitComment()
  }
  return <div className="mt-4 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">{selectedBlock ? selectionName(selectedBlock) : "General comment"}</h2>
    {selectedBlock && <div className="mt-2 rounded bg-indigo-950/40 p-2 text-xs text-indigo-200"><span className="line-clamp-3">{selectedBlock.text}</span><button aria-label="Clear selected block" onClick={onClearSelection} className="mt-1 flex items-center gap-1 text-zinc-400"><X size={12}/> Clear</button></div>}
    <textarea ref={input} aria-label={selectedBlock ? selectionName(selectedBlock) : "General plan comment"} value={feedback.comment} onChange={event => feedback.setComment(event.target.value)} onKeyDown={event => submitOnModEnter(event, submit)} placeholder={selectedBlock ? "Comment on this block…" : "Leave general feedback…"} className="mt-2 w-full rounded border border-zinc-700 bg-zinc-900 p-2 text-sm"/>
    <Button size="sm" disabled={!feedback.canComment} onClick={submit} className="mt-2">{feedback.busy ? "Saving…" : "Add draft comment"}</Button>
    <PriorRevisionFeedback comments={priorComments}/>
  </div>
}

// Conversation is the questions put to the plan's agent and its answers.
function Conversation({ view, feedback }: { view: PlanView; feedback: PlanFeedback }) {
  const ask = () => {
    if (feedback.canAsk) void feedback.ask()
  }
  return <div className="mt-6 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">Questions &amp; answers</h2>
    <div className="my-3 space-y-2">{view.messages.map(message => <div key={message.id} className={`rounded p-2 ${message.author === "user" ? "bg-indigo-950/40" : "bg-zinc-900"}`}><ReviewMessageBody body={message.body} images={view.message_images?.[message.id] ?? NO_IMAGES}/></div>)}</div>
    <div className="flex gap-2"><textarea aria-label="Question for plan agent" value={feedback.question} onChange={event => feedback.setQuestion(event.target.value)} onKeyDown={event => submitOnModEnter(event, ask)} className="min-w-0 flex-1 rounded border border-zinc-700 bg-zinc-900 p-2 text-sm" placeholder="Ask the agent…"/><Button variant="secondary" size="icon" aria-label="Ask plan agent" disabled={!feedback.canAsk} onClick={ask}><Send size={15}/></Button></div>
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
  return <aside ref={panel} role={modal ? "dialog" : undefined} aria-modal={modal || undefined} aria-label="Plan feedback" tabIndex={-1} className={`${open ? "fixed inset-2 z-50 flex shadow-2xl" : "hidden"} min-h-0 flex-col overflow-y-auto rounded-lg border border-zinc-800 bg-zinc-950 p-4 lg:static lg:flex lg:rounded-none lg:border-y-0 lg:border-r-0`}>
    <div className="-mx-4 -mt-4 mb-4 flex min-h-14 shrink-0 items-center justify-between border-b border-zinc-800 px-4 lg:hidden">
      <h2 className="text-sm font-semibold text-zinc-200">Plan feedback</h2>
      <button aria-label="Close feedback" onClick={onClose} className="flex h-11 w-11 items-center justify-center rounded text-zinc-400 hover:bg-zinc-900 hover:text-zinc-200"><X size={18}/></button>
    </div>
    <Choices view={view} feedback={feedback} disabled={feedback.busy || !viewingLatest}/>
    <OtherRevisionFindings findings={otherRevisionFindings(feedback.comments, revisionID, findingFilter)}/>
    {viewingLatest && <CommentBox feedback={feedback} selectedBlock={selectedBlock} onClearSelection={onClearSelection} input={commentInput} priorComments={priorRevisionComments(feedback.comments, revisionID)}/>}
    <Conversation view={view} feedback={feedback}/>
  </aside>
}
