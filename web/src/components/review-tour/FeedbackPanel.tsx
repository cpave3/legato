import type { RefObject } from "react"
import { Flag, Send, X } from "lucide-react"
import { askReviewQuestion, createReviewFinding, requestFollowUpPlan, type DiffSelection, type ReviewFinding, type ReviewMessage, type ReviewStep, type ReviewTourView } from "../../lib/review"
import { cn } from "../../lib/utils"
import { ReviewMessageBody } from "../ReviewMessageBody"
import { VoiceRecorder } from "../VoiceRecorder"
import { Button } from "../ui/Button"
import { SectionLabel } from "../ui/SectionLabel"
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
  return <aside ref={panelRef} role={panel.modal ? "dialog" : undefined} aria-modal={panel.modal || undefined} aria-label="Review feedback" tabIndex={-1} className={`${panel.open ? "fixed inset-2 z-50 flex rounded-xl border shadow-[var(--shadow-lw-overlay)]" : "hidden"} min-h-0 flex-col border-lw-line bg-lw-surface p-3 lg:relative lg:flex lg:rounded-none lg:border-y-0 lg:border-r-0 lg:border-l lg:shadow-none`}>
    <div className="-mx-3 -mt-3 mb-4 flex min-h-14 shrink-0 items-center justify-between border-b border-lw-line px-3 lg:hidden">
      <h3 className="text-sm font-semibold text-lw-text">Review feedback</h3>
      <button type="button" aria-label="Close notes" onClick={() => panel.setOpen(false)} className="flex h-11 w-11 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><X aria-hidden size={18}/></button>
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
      className="absolute inset-y-0 -left-1.5 z-30 hidden w-3 cursor-col-resize touch-none hover:bg-lw-accent-soft focus-visible:bg-lw-accent-soft focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] lg:block"
    />
    <RequestedChanges actions={actions} drafts={drafts} findings={findings} {...subject} />
    <SectionLabel as="h3" className="px-1">Questions &amp; answers</SectionLabel>
    <div className="mt-3 min-h-0 flex-1 space-y-2 overflow-y-auto">
      {messages.length === 0 && <p className="px-1 text-xs text-lw-text-2">No questions on this step yet.</p>}
      {messages.map((message) => (
        <div key={message.id} className={cn("rounded-lg p-2 text-sm text-lw-text", message.author === "user" ? "bg-lw-accent-soft" : "bg-lw-raised")}>
          <div className="mb-1 text-xs font-medium text-lw-text-2">{message.author === "user" ? "You" : "Agent"}</div><ReviewMessageBody body={message.body} images={data.message_images?.[message.id] ?? NO_IMAGES} />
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

  return <section className="mb-4 border-b border-lw-line pb-4">
    <SectionLabel as="h3" className="px-1">Requested changes</SectionLabel>
    <div className="mt-2 space-y-2">
      {findings.map((item) => <label key={item.id} className="flex gap-2 rounded-lg bg-lw-raised p-2 text-sm text-lw-text">
        <input type="checkbox" className="accent-lw-accent" disabled={item.status !== "open"} checked={chosenFindings.includes(item.id)} onChange={(event) => choose(item.id, event.target.checked)} />
        <span><span className={item.status === "resolved" ? "text-lw-text-2 line-through" : ""}>{item.body}</span>{item.file_path && <span className="mt-1 block font-lw-mono text-xs text-lw-text-2">{item.file_path}</span>}</span>
      </label>)}
      <textarea aria-label="Requested change" rows={2} value={finding} onChange={(event) => setFinding(event.target.value)} placeholder={selection ? "Describe the change for selected lines…" : "Describe a required change…"} className="w-full rounded-md border border-lw-line-strong bg-lw-ground text-lw-text placeholder:text-lw-text-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] p-2 text-sm" />
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" disabled={busy || !step || !finding.trim()} onClick={flag}><Flag aria-hidden size={14}/> Flag change</Button>
        <Button size="sm" disabled={busy || chosenFindings.length === 0} onClick={requestPlan}>Request follow-up plan</Button>
      </div>
    </div>
  </section>
}

function SelectedLines({ selection, onClear }: { selection: DiffSelection; onClear: () => void }) {
  const count = selection.end - selection.start + 1
  return <div className="mt-3 flex items-center justify-between gap-2 rounded-lg border border-lw-accent-ring bg-lw-accent-soft px-2 py-1.5 text-xs text-lw-accent-text">
    <span className="truncate">{count} selected {count === 1 ? "line" : "lines"} in {selection.file_path}</span>
    <Button variant="ghost" size="sm" onClick={onClear} className="min-h-7 px-2">Clear</Button>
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

  return <div className="mt-3 flex shrink-0 items-end gap-2 border-t border-lw-line pt-3">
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
      className="w-full rounded-md border border-lw-line-strong bg-lw-ground text-lw-text placeholder:text-lw-text-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] min-h-20 min-w-0 flex-1 resize-y px-3 py-2 text-sm"
    />
    <div className="flex shrink-0 flex-col gap-2">
      {voiceEnabled && <VoiceRecorder baseUrl={baseUrl} transcriptionOnly onTranscription={(text) => setQuestion((current) => current ? `${current}\n${text}` : text)} />}
      <Button variant="secondary" size="icon" aria-label="Ask agent" title="Send question (Ctrl+Enter)" disabled={busy || !question.trim()} onClick={ask}><Send aria-hidden size={16} /></Button>
    </div>
  </div>
}
