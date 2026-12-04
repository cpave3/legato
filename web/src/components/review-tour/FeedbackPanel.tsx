import type { RefObject } from "react"
import { Flag, Send, X } from "lucide-react"
import { askReviewQuestion, createReviewFinding, requestFollowUpPlan, type DiffSelection, type ReviewFinding, type ReviewMessage, type ReviewStep, type ReviewTourView } from "../../lib/review"
import { cn } from "../../lib/utils"
import { ReviewMessageBody } from "../ReviewMessageBody"
import { VoiceRecorder } from "../VoiceRecorder"
import { Button } from "../ui/Button"
import { NO_IMAGES, sentNotice } from "./tourParts"
import type { TourActions } from "./useTourActions"
import type { PhonePanel, QAResize } from "./useTourLayout"
import type { FeedbackDrafts } from "./useTourStep"

// What the reviewer's feedback is about: the step under review and the
// lines selected in its diff, which a question or a change sent uses up.
type Subject = {
  step: ReviewStep | undefined
  selection: DiffSelection | null
  setSelection: (selection: DiffSelection | null) => void
}

type FeedbackProps = Subject & {
  panel: PhonePanel
  panelRef: RefObject<HTMLElement | null>
  resize: QAResize
  data: ReviewTourView
  actions: TourActions
  drafts: FeedbackDrafts
  findings: ReviewFinding[]
  messages: ReviewMessage[]
  voiceEnabled: boolean
}

// FeedbackPanel is what the reviewer says back: changes to request, and
// questions to the agent with its answers.
export function FeedbackPanel({ panel, panelRef, resize, data, actions, drafts, findings, messages, voiceEnabled, ...subject }: FeedbackProps) {
  return <aside ref={panelRef} role={panel.modal ? "dialog" : undefined} aria-modal={panel.modal || undefined} aria-label="Review feedback" tabIndex={-1} className={`${panel.open ? "fixed inset-2 z-50 flex rounded-lg border shadow-2xl" : "hidden"} min-h-0 flex-col border-zinc-800 bg-zinc-950 p-3 lg:relative lg:flex lg:rounded-none lg:border-y-0 lg:border-r-0 lg:border-l`}>
    <div className="-mx-3 -mt-3 mb-4 flex min-h-14 shrink-0 items-center justify-between border-b border-zinc-800 px-3 lg:hidden">
      <h2 className="text-sm font-semibold text-zinc-200">Review feedback</h2>
      <button aria-label="Close notes" onClick={() => panel.setOpen(false)} className="flex h-11 w-11 items-center justify-center rounded text-zinc-400 hover:bg-zinc-900 hover:text-zinc-200"><X size={18}/></button>
    </div>
    <div
      role="separator"
      aria-label="Resize questions and answers"
      aria-orientation="vertical"
      aria-valuemin={352}
      aria-valuemax={640}
      aria-valuenow={Math.round(resize.widthRem * 16)}
      tabIndex={0}
      onPointerDown={resize.onPointerDown}
      onKeyDown={resize.onKeyDown}
      className="absolute inset-y-0 -left-1.5 z-30 hidden w-3 cursor-col-resize touch-none focus:bg-indigo-500/30 focus:outline-none lg:block"
    />
    <RequestedChanges actions={actions} drafts={drafts} findings={findings} {...subject} />
    <h3 className="px-1 text-xs font-semibold uppercase tracking-wide text-zinc-500">Questions &amp; answers</h3>
    <div className="mt-3 min-h-0 flex-1 space-y-2 overflow-y-auto">
      {messages.length === 0 && <p className="px-1 text-xs text-zinc-600">No questions on this step yet.</p>}
      {messages.map((message) => (
        <div key={message.id} className={cn("rounded p-2 text-sm", message.author === "user" ? "bg-indigo-950/40 text-indigo-200" : "bg-zinc-900 text-zinc-300")}>
          <div className="mb-1 text-[10px] uppercase text-zinc-600">{message.author}</div><ReviewMessageBody body={message.body} images={data.message_images?.[message.id] ?? NO_IMAGES} />
        </div>
      ))}
    </div>
    {subject.selection && <SelectedLines selection={subject.selection} onClear={() => subject.setSelection(null)} />}
    <QuestionComposer actions={actions} drafts={drafts} voiceEnabled={voiceEnabled} {...subject} />
  </aside>
}

// RequestedChanges lists the pass's requested changes, flags another, and
// asks for a follow-up plan for those chosen.
function RequestedChanges({ actions, drafts, findings, step, selection, setSelection }: Subject & { actions: TourActions; drafts: FeedbackDrafts; findings: ReviewFinding[] }) {
  const { finding, setFinding, chosenFindings, setChosenFindings } = drafts
  const { baseUrl, tourId, busy } = actions

  function flag() {
    if (!step || !finding.trim()) return
    void actions.run(async () => {
      const flagged = await createReviewFinding(baseUrl, tourId, finding.trim(), step.id, selection)
      setFinding("")
      setSelection(null)
      setChosenFindings((current) => [...current, flagged.id])
      return { message: "Change flagged", variant: "success" }
    })
  }

  function requestPlan() {
    if (chosenFindings.length === 0) return
    void actions.run(async () => {
      const warning = await requestFollowUpPlan(baseUrl, tourId, chosenFindings)
      setChosenFindings([])
      return sentNotice(warning, "Follow-up plan requested")
    })
  }

  const choose = (id: string, chosen: boolean) => setChosenFindings((current) => chosen ? [...current, id] : current.filter((other) => other !== id))

  return <section className="mb-4 border-b border-zinc-800 pb-4">
    <h3 className="px-1 text-xs font-semibold uppercase tracking-wide text-zinc-500">Requested changes</h3>
    <div className="mt-2 space-y-2">
      {findings.map((item) => <label key={item.id} className="flex gap-2 rounded bg-zinc-900 p-2 text-xs text-zinc-300">
        <input type="checkbox" disabled={item.status !== "open"} checked={chosenFindings.includes(item.id)} onChange={(event) => choose(item.id, event.target.checked)} />
        <span><span className={item.status === "resolved" ? "line-through text-zinc-600" : ""}>{item.body}</span>{item.file_path && <span className="mt-1 block font-mono text-[10px] text-zinc-600">{item.file_path}</span>}</span>
      </label>)}
      <textarea aria-label="Requested change" rows={2} value={finding} onChange={(event) => setFinding(event.target.value)} placeholder={selection ? "Describe the change for selected lines…" : "Describe a required change…"} className="w-full rounded border border-zinc-700 bg-zinc-900 p-2 text-xs" />
      <div className="flex gap-2">
        <Button variant="warning" size="sm" disabled={busy || !step || !finding.trim()} onClick={flag}><Flag size={12}/> Flag change</Button>
        <Button size="sm" disabled={busy || chosenFindings.length === 0} onClick={requestPlan}>Request follow-up plan</Button>
      </div>
    </div>
  </section>
}

function SelectedLines({ selection, onClear }: { selection: DiffSelection; onClear: () => void }) {
  const count = selection.end - selection.start + 1
  return <div className="mt-3 flex items-center justify-between gap-2 rounded border border-indigo-800 bg-indigo-950/30 px-2 py-1.5 text-xs text-indigo-200">
    <span className="truncate">{selection.file_path} · {count} selected {count === 1 ? "line" : "lines"}</span>
    <button type="button" onClick={onClear} className="shrink-0 text-indigo-400 hover:text-indigo-200">Clear</button>
  </div>
}

// QuestionComposer asks the agent about the step, or the lines selected in
// it; Ctrl/Cmd+Enter sends, and dictation adds to the draft.
function QuestionComposer({ actions, drafts, voiceEnabled, step, selection, setSelection }: Subject & { actions: TourActions; drafts: FeedbackDrafts; voiceEnabled: boolean }) {
  const { question, setQuestion } = drafts
  const { baseUrl, tourId, busy } = actions

  function ask() {
    if (!step || !question.trim()) return
    const text = question.trim()
    void actions.run(async () => {
      const warning = await askReviewQuestion(baseUrl, tourId, step.id, text, selection)
      setQuestion("")
      setSelection(null)
      return sentNotice(warning, "Question sent")
    })
  }

  return <div className="mt-3 flex shrink-0 items-end gap-2 border-t border-zinc-800 pt-3">
    <textarea
      aria-label="Question for agent"
      rows={3}
      value={question}
      onChange={(event) => setQuestion(event.target.value)}
      onKeyDown={(event) => {
        if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
          event.preventDefault()
          ask()
        }
      }}
      placeholder={selection ? "Ask about selected lines…" : "Ask about this step…"}
      className="min-h-20 min-w-0 flex-1 resize-y rounded border border-zinc-700 bg-zinc-900 px-3 py-2 text-sm outline-none focus:border-indigo-600"
    />
    <div className="flex shrink-0 flex-col gap-2">
      {voiceEnabled && <VoiceRecorder baseUrl={baseUrl} transcriptionOnly onTranscription={(text) => setQuestion((current) => current ? `${current}\n${text}` : text)} />}
      <Button variant="secondary" size="icon" aria-label="Ask agent" title="Send question (Ctrl+Enter)" disabled={busy || !question.trim()} onClick={ask}><Send size={15} /></Button>
    </div>
  </div>
}
