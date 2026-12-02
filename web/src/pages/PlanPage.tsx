import { useModalLayer } from "../components/ui/useModalLayer"
import { createContext, memo, useCallback, useContext, useEffect, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react"
import { useMediaQuery } from "../hooks/useMediaQuery"
import type { ItemImage } from "../lib/agentUi"
import type { DocumentImage as NamedImage } from "../lib/documentImages"
import { DocumentImage, DocumentImages } from "../components/DocumentImages"
import { useDocumentImages } from "../hooks/useDocumentImages"
import ReactMarkdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"
import { ArrowLeft, MessageSquarePlus, PanelRight, Send, X } from "lucide-react"
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom"
import { usePlan, usePlanRevisions } from "../hooks/usePlan"
import { useServer } from "../hooks/useServer"
import { addPlanComment, askPlanQuestion, isCriticComment, planAction, respondToPlanQuestion, updatePlanComment, type PlanComment, type PlanOption, type PlanQuestion, type PlanRevision } from "../lib/plan"
import { textFileDiff } from "../lib/textDiff"
import { DiffView } from "../components/DiffView"
import { ReviewMessageBody } from "../components/ReviewMessageBody"
import { GoToAgentButton } from "../components/GoToAgentButton"
import { Button } from "../components/ui/Button"
import { InlineNotice } from "../components/ui/InlineNotice"
import { VisualMarkdownPre } from "../components/VisualMarkdownPre"
import { LoadingState } from "../components/ui/LoadingState"

type SourcePosition = { start?: { offset?: number }; end?: { offset?: number } }
type SelectedBlock = { start: number; end: number; characterStart: number; characterEnd: number; text: string; label: string }

type MarkdownNode = { position?: SourcePosition; properties?: Record<string, unknown> }
type MdastNode = { data?: { hProperties?: Record<string, unknown> } }
type Root = { children?: MdastNode[] }

function remarkOutermostBlocks() {
  return (tree: Root) => {
    for (const node of tree.children ?? []) {
      node.data ??= {}
      node.data.hProperties ??= {}
      node.data.hProperties["data-plan-outer"] = "true"
    }
  }
}

function keyboardSubmit(event: KeyboardEvent<HTMLTextAreaElement>, submit: () => void, disabled: boolean) {
  if (event.key !== "Enter" || (!event.metaKey && !event.ctrlKey) || disabled) return
  event.preventDefault()
  submit()
}

function byteOffset(source: string, characterOffset: number) {
  return new TextEncoder().encode(source.slice(0, characterOffset)).length
}

function sourceBlock(markdown: string, node?: MarkdownNode, kind = "block"): SelectedBlock | null {
  const start = node?.position?.start?.offset
  const end = node?.position?.end?.offset
  if (start === undefined || end === undefined || end <= start) return null
  const text = markdown.slice(start, end)
  const outermost = node?.properties?.dataPlanOuter === "true" || node?.properties?.["data-plan-outer"] === "true"
  const fencedCode = kind === "code block" && /^(?:```|~~~)/.test(text)
  if (!outermost && !fencedCode) return null
  const excerpt = text.replace(/^#{1,6}\s+/, "").replace(/^[-*>+\d.)\s]+/, "").replace(/\s+/g, " ").trim().slice(0, 72)
  // A block that is one image is named by what the image shows, not by the
  // Markdown that places it.
  const image = /^!\[([^\]]*)\]\([^)]*\)$/.exec(text.trim())
  const label = image ? `Comment on image ${image[1] || "with no description"}` : `Comment on ${kind} beginning ${excerpt}`
  return { start: byteOffset(markdown, start), end: byteOffset(markdown, end), characterStart: start, characterEnd: end, text, label }
}

function commentState(comments: PlanComment[]) {
  if (comments.some(comment => comment.submitted_at)) return "submitted"
  if (comments.length > 0) return "draft"
  return undefined
}

function EditableComment({ comment, onSave }: { comment: PlanComment; onSave?: (body: string) => Promise<void> }) {
  const [editing, setEditing] = useState(false)
  const [body, setBody] = useState(comment.body)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  async function save() {
    if (!body.trim() || saving) return
    setSaving(true)
    setError(null)
    try {
      await onSave?.(body.trim())
      setEditing(false)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setSaving(false)
    }
  }

  if (editing) return <div className="rounded bg-indigo-950/35 p-2 text-sm text-zinc-200">
    <textarea aria-label="Edit comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={event => keyboardSubmit(event, () => void save(), saving || !body.trim())} className="w-full rounded border border-zinc-700 bg-zinc-900 p-2"/>
    {error && <p role="alert" className="mt-1 text-xs text-red-300">{error}</p>}
    <div className="mt-2 flex gap-2"><button disabled={saving || !body.trim()} onClick={() => void save()} className="text-xs text-indigo-300">{saving ? "Saving…" : "Save"}</button><button disabled={saving} onClick={() => { setBody(comment.body); setError(null); setEditing(false) }} className="text-xs text-zinc-400">Cancel</button></div>
  </div>
  return <div className="rounded bg-indigo-950/35 p-2 text-sm text-zinc-200">
    <p>{comment.body}</p>
    <div className="mt-1 flex items-center justify-between"><span className="text-[10px] font-semibold uppercase tracking-wide text-indigo-300">{comment.submitted_at ? "Submitted" : "Draft"}</span>{onSave && <button aria-label="Edit comment" onClick={() => setEditing(true)} className="text-xs text-zinc-400 hover:text-indigo-300">Edit</button>}</div>
  </div>
}

// A critic's finding (LEG-766): read-only, styled apart from the operator's
// comments, with its severity, round and how the author resolved it.
type FindingFilter = "all" | "blocking" | "open"

const resolutionLabels: Record<string, string> = { open: "Open", edited: "Edited", out_of_scope: "Out of scope" }

function resolutionLabel(resolution?: string) {
  if (!resolution) return "Open"
  return resolutionLabels[resolution] ?? resolution.replace(/_/g, " ")
}

function findingShown(comment: PlanComment, filter: FindingFilter) {
  if (filter === "blocking") return comment.severity === "blocking"
  if (filter === "open") return !comment.resolution || comment.resolution === "open"
  return true
}

function CriticFinding({ comment, showQuote = false }: { comment: PlanComment; showQuote?: boolean }) {
  const blocking = comment.severity === "blocking"
  const open = !comment.resolution || comment.resolution === "open"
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

function BlockFrame({ block, selected, comments, findings = [], coveredComments, onUpdateComment, onSelect, onDragStart, onDragEnter, onDragEnd, children }: {
  block: SelectedBlock | null
  selected: boolean
  comments: PlanComment[]
  findings?: PlanComment[]
  coveredComments: PlanComment[]
  // onUpdateComment is missing where comments are read-only (an earlier revision).
  onUpdateComment?: (comment: PlanComment, body: string) => Promise<void>
  onSelect: (block: SelectedBlock) => void
  onDragStart: (block: SelectedBlock, event: MouseEvent) => void
  onDragEnter: (block: SelectedBlock) => void
  onDragEnd: () => void
  children: ReactNode
}) {
  if (!block) return <>{children}</>
  const state = commentState(coveredComments)
  const threaded = comments.length + findings.length > 0
  return <div id={`plan-block-${block.start}`} className={`group relative my-1 rounded border-l-2 pl-7 pr-2 transition-colors ${threaded ? "lg:grid lg:grid-cols-[minmax(0,1fr)_18rem] lg:gap-4" : ""} ${selected ? "border-indigo-400 bg-indigo-950/35" : state ? "border-amber-500/70 bg-amber-950/15" : "border-transparent hover:border-zinc-700 hover:bg-zinc-900/40"}`}>
    <button
      type="button"
      aria-label={block.label}
      aria-pressed={selected}
      data-commented={state}
      onClick={() => onSelect(block)}
      onMouseDown={event => onDragStart(block, event)}
      onMouseEnter={() => onDragEnter(block)}
      onMouseUp={onDragEnd}
      className="absolute left-1 top-2 rounded p-1 text-zinc-600 opacity-60 hover:bg-zinc-800 hover:text-indigo-300 focus:opacity-100 group-hover:opacity-100"
    ><MessageSquarePlus size={14}/></button>
    <div>{children}</div>
    {threaded && <div className="mb-3 space-y-2 border-l border-indigo-700/60 pl-3 lg:my-2" aria-label="Block comment thread">
      {comments.map(comment => <EditableComment key={comment.id} comment={comment} onSave={onUpdateComment && (body => onUpdateComment(comment, body))}/>)}
      {findings.map(comment => <CriticFinding key={comment.id} comment={comment}/>)}
    </div>}
  </div>
}

type PlanRenderContextValue = {
  markdown: string
  anchoredComments: PlanComment[]
  // anchoredFindings are a critic's, shown on the block their quote starts in.
  anchoredFindings: PlanComment[]
  selectedBlock: SelectedBlock | null
  // onUpdateComment is missing where comments are read-only (an earlier revision).
  onUpdateComment?: (comment: PlanComment, body: string) => Promise<void>
  onSelect: (block: SelectedBlock) => void
  onDragStart: (block: SelectedBlock, event: MouseEvent) => void
  onDragEnter: (block: SelectedBlock) => void
  onDragEnd: () => void
}

const PlanRenderContext = createContext<PlanRenderContextValue | null>(null)

function PlanMarkdownBlock({ node, kind, children }: { node?: unknown; kind: string; children: ReactNode }) {
  const context = useContext(PlanRenderContext)
  if (!context) throw new Error("PlanMarkdownBlock must be rendered inside PlanRenderContext")
  const anchor = sourceBlock(context.markdown, node as MarkdownNode | undefined, kind)
  const selected = !!anchor && !!context.selectedBlock && anchor.start >= context.selectedBlock.start && anchor.end <= context.selectedBlock.end
  const comments = anchor ? context.anchoredComments.filter(item => item.selection_start === anchor.start) : []
  const coveredComments = anchor ? context.anchoredComments.filter(item => item.selection_start !== undefined && item.selection_end !== undefined && item.selection_start <= anchor.start && item.selection_end >= anchor.end) : []
  const findings = anchor ? context.anchoredFindings.filter(item => item.selection_start !== undefined && item.selection_start >= anchor.start && item.selection_start < anchor.end) : []
  return <BlockFrame block={anchor} selected={selected} comments={comments} findings={findings} coveredComments={coveredComments} onUpdateComment={context.onUpdateComment} onSelect={context.onSelect} onDragStart={context.onDragStart} onDragEnter={context.onDragEnter} onDragEnd={context.onDragEnd}>{children}</BlockFrame>
}

const planMarkdownComponents: Components = {
  h1: props => <PlanMarkdownBlock node={props.node} kind="heading"><h1 className="mb-5 mt-1 text-2xl font-bold">{props.children}</h1></PlanMarkdownBlock>,
  h2: props => <PlanMarkdownBlock node={props.node} kind="heading"><h2 className="mb-3 mt-6 text-xl font-semibold">{props.children}</h2></PlanMarkdownBlock>,
  h3: props => <PlanMarkdownBlock node={props.node} kind="heading"><h3 className="mb-2 mt-5 text-lg font-semibold">{props.children}</h3></PlanMarkdownBlock>,
  h4: props => <PlanMarkdownBlock node={props.node} kind="heading"><h4 className="mb-2 mt-4 font-semibold">{props.children}</h4></PlanMarkdownBlock>,
  h5: props => <PlanMarkdownBlock node={props.node} kind="heading"><h5 className="mb-2 mt-4 text-sm font-semibold">{props.children}</h5></PlanMarkdownBlock>,
  h6: props => <PlanMarkdownBlock node={props.node} kind="heading"><h6 className="mb-2 mt-4 text-xs font-semibold uppercase">{props.children}</h6></PlanMarkdownBlock>,
  p: props => <PlanMarkdownBlock node={props.node} kind="paragraph"><p className="my-3 text-zinc-300">{props.children}</p></PlanMarkdownBlock>,
  li: ({ children }) => <li className="ml-5 list-item">{children}</li>,
  blockquote: props => <PlanMarkdownBlock node={props.node} kind="blockquote"><blockquote className="my-3 border-l-2 border-zinc-700 pl-3 text-zinc-400">{props.children}</blockquote></PlanMarkdownBlock>,
  pre: props => <PlanMarkdownBlock node={props.node} kind="code block"><VisualMarkdownPre>{props.children}</VisualMarkdownPre></PlanMarkdownBlock>,
  tr: ({ children }) => <div role="row" className="grid grid-flow-col border-b border-zinc-800">{children}</div>,
  ul: props => <PlanMarkdownBlock node={props.node} kind="list"><ul className="my-3 list-disc">{props.children}</ul></PlanMarkdownBlock>,
  ol: props => <PlanMarkdownBlock node={props.node} kind="list"><ol className="my-3 list-decimal">{props.children}</ol></PlanMarkdownBlock>,
  table: props => <PlanMarkdownBlock node={props.node} kind="table"><div role="table" className="my-4 overflow-x-auto">{props.children}</div></PlanMarkdownBlock>,
  thead: ({ children }) => <div role="rowgroup" className="font-semibold">{children}</div>,
  tbody: ({ children }) => <div role="rowgroup">{children}</div>,
  th: ({ children }) => <div role="columnheader" className="p-2 text-left">{children}</div>,
  td: ({ children }) => <div role="cell" className="p-2">{children}</div>,
  code: ({ children }) => <code className="rounded bg-[var(--theme-surface,rgba(0,0,0,0.4))] px-1 font-mono text-sm">{children}</code>,
  img: ({ src, alt }) => <DocumentImage src={src} alt={alt} />,
}

// A plan or a message with no image files: one list, so that what is drawn
// from it keeps its identity.
const NO_IMAGES: NamedImage[] = []

const PlanDocument = memo(function PlanDocument({ markdown, images, revisionID, comments, findingFilter, onFindingFilter, selectedBlock, onUpdateComment, onSelect, onDragStart, onDragEnter, onDragEnd }: {
  markdown: string
  images: ItemImage[]
  revisionID: string
  comments: PlanComment[]
  findingFilter: FindingFilter
  onFindingFilter: (filter: FindingFilter) => void
  selectedBlock: SelectedBlock | null
  // onUpdateComment is missing where comments are read-only (an earlier revision).
  onUpdateComment?: (comment: PlanComment, body: string) => Promise<void>
  onSelect: (block: SelectedBlock) => void
  onDragStart: (block: SelectedBlock, event: MouseEvent) => void
  onDragEnter: (block: SelectedBlock) => void
  onDragEnd: () => void
}) {
  const revisionComments = comments.filter(item => item.revision_id === revisionID)
  const currentComments = revisionComments.filter(item => !isCriticComment(item))
  const revisionFindings = revisionComments.filter(isCriticComment)
  const findings = revisionFindings.filter(item => findingShown(item, findingFilter))
  const anchoredComments = currentComments.filter(item => item.selection_start !== undefined && item.selection_end !== undefined)
  const generalComments = currentComments.filter(item => !item.selected_text)
  const anchoredFindings = findings.filter(item => item.selection_start !== undefined)
  const generalFindings = findings.filter(item => item.selection_start === undefined)
  const renderContext = { markdown, anchoredComments, anchoredFindings, selectedBlock, onUpdateComment, onSelect, onDragStart, onDragEnter, onDragEnd }

  return <PlanRenderContext.Provider value={renderContext}><main data-plan-document className="overflow-y-auto p-3 md:p-6"><div className="mx-auto max-w-4xl">
    {revisionFindings.length > 0 && <div role="group" aria-label="Show the critic's findings" className="mb-3 flex flex-wrap items-center gap-1 text-xs">
      <span className="mr-1 text-zinc-500">Critic's findings ({revisionFindings.length}):</span>
      {(["all", "blocking", "open"] as FindingFilter[]).map(filter => <button key={filter} type="button" aria-pressed={findingFilter === filter} onClick={() => onFindingFilter(filter)} className={`min-h-8 rounded px-2 capitalize ${findingFilter === filter ? "bg-amber-700/60 text-amber-50" : "bg-zinc-800 text-zinc-400 hover:text-zinc-200"}`}>{filter}</button>)}
    </div>}
    <article className="rounded border border-zinc-800 bg-zinc-950 p-5 leading-7">
      <DocumentImages images={images}><ReactMarkdown remarkPlugins={[remarkGfm, remarkOutermostBlocks]} components={planMarkdownComponents}>{markdown}</ReactMarkdown></DocumentImages>
    </article>
    {generalFindings.length > 0 && <section role="region" aria-label="Critic's findings on the whole document" className="mt-6 rounded border border-amber-900/50 bg-zinc-950 p-5"><h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-amber-300/80">Findings on the whole document</h2><div className="space-y-2">{generalFindings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></section>}
    {generalComments.length > 0 && <section role="region" aria-label="General feedback" className="mt-6 rounded border border-zinc-800 bg-zinc-950 p-5"><h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-zinc-400">General feedback</h2><div className="space-y-2">{generalComments.map(item => <EditableComment key={item.id} comment={item} onSave={onUpdateComment && (body => onUpdateComment(item, body))}/>)}</div></section>}
  </div></main></PlanRenderContext.Provider>
})

// useRevisionParams reads and sets ?revision= and ?compare=.
function useRevisionParams() {
  const [search, setSearch] = useSearchParams()
  const setParam = (name: string, value?: number) => {
    const next = new URLSearchParams(search)
    if (value) next.set(name, String(value))
    else next.delete(name)
    setSearch(next, { replace: true })
  }
  return { askedRevision: Number(search.get("revision")) || undefined, compareWith: Number(search.get("compare")) || undefined, setParam }
}

// OtherRevisionFindings are the critic's findings raised against other
// revisions, each with the words it was about and how it was resolved.
function OtherRevisionFindings({ comments, revisionID, filter }: { comments: PlanComment[]; revisionID: string; filter: FindingFilter }) {
  const findings = comments.filter(item => item.revision_id !== revisionID && isCriticComment(item) && findingShown(item, filter))
  if (findings.length === 0) return null
  return <div className="mt-4 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">Findings on other revisions ({findings.length})</h2><div className="mt-2 space-y-2">{findings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></div>
}

function PlanTitle({ title, kind }: { title: string; kind?: string }) {
  return <h1 className="mt-1 text-lg font-semibold">{title}{kind && kind !== "plan" && <span data-plan-kind className="ml-2 rounded bg-zinc-800 px-1.5 py-0.5 align-middle text-[10px] font-semibold uppercase tracking-wide text-zinc-300">{kind}</span>}</h1>
}

// RevisionControls choose the revision read and the one compared with it.
function RevisionControls({ latest, shown, compareWith, status, onChange }: { latest: number; shown: number; compareWith?: number; status: string; onChange: (name: string, value?: number) => void }) {
  const numbers = Array.from({ length: latest }, (_, index) => latest - index)
  const select = "rounded border border-zinc-700 bg-zinc-900 px-1 py-0.5 text-zinc-200"
  const statusLabel = <span>· {status.replace("_", " ")}</span>
  if (latest <= 1) return <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-500"><span>revision {shown}</span>{statusLabel}</div>
  return <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-500">
    <label className="flex items-center gap-1">Revision<select aria-label="Revision" value={shown} onChange={event => onChange("revision", Number(event.target.value) === latest ? undefined : Number(event.target.value))} className={select}>{numbers.map(number => <option key={number} value={number}>{number}{number === latest ? " (latest)" : ""}</option>)}</select></label>
    <label className="flex items-center gap-1">Compare with<select aria-label="Compare with revision" value={compareWith ?? ""} onChange={event => onChange("compare", Number(event.target.value) || undefined)} className={select}><option value="">none</option>{numbers.filter(number => number !== shown).map(number => <option key={number} value={number}>{number}</option>)}</select></label>
    {statusLabel}
  </div>
}

// RevisionDiff is what changed between the revision read and another,
// the older first.
function RevisionDiff({ shown, markdown, compareWith, revisions, error }: { shown: number; markdown: string; compareWith: number; revisions: PlanRevision[] | null; error: string | null }) {
  const compared = revisions?.find(item => item.revision === compareWith)
  let body: ReactNode
  if (error) body = <InlineNotice variant="error">{error}</InlineNotice>
  else if (!compared) body = <LoadingState label="Loading the revisions…" />
  else {
    const [from, to] = compareWith < shown ? [compared.markdown, markdown] : [markdown, compared.markdown]
    const diff = textFileDiff(`revision ${Math.min(shown, compareWith)} → ${Math.max(shown, compareWith)}`, from, to)
    body = diff.hunks.length ? <DiffView files={[diff]}/> : <p className="text-sm text-zinc-500">The two revisions have the same text.</p>
  }
  return <main data-plan-diff className="overflow-y-auto p-3 md:p-6"><div className="mx-auto max-w-5xl">
    <h2 className="mb-3 text-sm font-semibold text-zinc-300">Changes from revision {compareWith} to revision {shown}</h2>
    {body}
  </div></main>
}

export function PlanPage() {
  const { planId = "" } = useParams()
  const id = decodeURIComponent(planId)
  const { baseUrl } = useServer()
  // ?revision=N shows an earlier revision, read-only; ?compare=M shows the
  // diff from revision M to it.
  const { askedRevision, compareWith, setParam: setRevisionParam } = useRevisionParams()
  const { data, loading, error, refresh } = usePlan(id, askedRevision)
  const revisions = usePlanRevisions(id, Boolean(compareWith))
  const [findingFilter, setFindingFilter] = useState<FindingFilter>("all")
  const images = useDocumentImages(data?.images)
  const navigate = useNavigate()
  const commentInput = useRef<HTMLTextAreaElement>(null)
  const dragAnchor = useRef<SelectedBlock | null>(null)
  const suppressClick = useRef(false)
  const [selectedBlock, setSelectedBlock] = useState<SelectedBlock | null>(null)
  const [localComments, setLocalComments] = useState<PlanComment[]>([])
  const [comment, setComment] = useState("")
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const phone = useMediaQuery("(max-width: 1023px)")
  const feedbackRef = useRef<HTMLElement>(null)
  const feedbackModal = phone && feedbackOpen && !!data
  useModalLayer({ open: feedbackModal, onClose: () => setFeedbackOpen(false), containerRef: feedbackRef })
  const [question, setQuestion] = useState("")
  const [cleanupAfterImplementation, setCleanupAfterImplementation] = useState(false)
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [notice, setNotice] = useState<{ message: string; variant: "success" | "warning" } | null>(null)

  useEffect(() => {
    if (data) setLocalComments(data.comments)
  }, [data])

  async function run(action: () => Promise<void>) {
    setBusy(true)
    setActionError(null)
    try {
      await action()
      await refresh()
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setBusy(false)
    }
  }

  const selectBlock = useCallback((block: SelectedBlock) => {
    if (suppressClick.current) {
      suppressClick.current = false
      return
    }
    setSelectedBlock(block)
    requestAnimationFrame(() => commentInput.current?.focus())
  }, [])

  const selectRange = useCallback((first: SelectedBlock, last: SelectedBlock) => {
    const start = Math.min(first.start, last.start)
    const end = Math.max(first.end, last.end)
    const characterStart = Math.min(first.characterStart, last.characterStart)
    const characterEnd = Math.max(first.characterEnd, last.characterEnd)
    setSelectedBlock({ start, end, characterStart, characterEnd, text: data?.revision.markdown.slice(characterStart, characterEnd) ?? "", label: "Comment on selected blocks" })
  }, [data?.revision.markdown])

  const startDrag = useCallback((block: SelectedBlock, event: MouseEvent) => {
    if (event.button !== 0) return
    event.preventDefault()
    dragAnchor.current = block
    selectRange(block, block)
  }, [selectRange])

  const extendDrag = useCallback((block: SelectedBlock) => {
    if (!dragAnchor.current) return
    if (block.start !== dragAnchor.current.start) suppressClick.current = true
    selectRange(dragAnchor.current, block)
  }, [selectRange])

  const endDrag = useCallback(() => {
    if (!dragAnchor.current) return
    dragAnchor.current = null
    requestAnimationFrame(() => commentInput.current?.focus())
  }, [])

  async function submitComment() {
    if (!comment.trim()) return
    setBusy(true)
    setActionError(null)
    try {
      const created = await addPlanComment(baseUrl, id, {
        body: comment.trim(),
        ...(selectedBlock ? {
          selection_start: selectedBlock.start,
          selection_end: selectedBlock.end,
          selected_text: selectedBlock.text,
        } : {}),
      })
      setLocalComments(current => [...current, created])
      setComment("")
      setSelectedBlock(null)
      await refresh()
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setBusy(false)
    }
  }

  const editComment = useCallback(async (existing: PlanComment, body: string) => {
    const updated = await updatePlanComment(baseUrl, id, existing.id, body)
    setLocalComments(current => current.map(item => item.id === updated.id ? updated : item))
    await refresh()
  }, [baseUrl, id, refresh])

  async function verdict(action: "request-changes" | "approve" | "reject" | "reopen") {
    await run(async () => {
      await planAction(baseUrl, id, action, action === "approve" ? { cleanup_after_implementation: cleanupAfterImplementation } : undefined)
      if (action !== "reopen") navigate("/plans")
    })
  }

  async function ask() {
    if (!question.trim()) return
    await run(async () => {
      const result = await askPlanQuestion(baseUrl, id, question.trim())
      setQuestion("")
      setNotice(result.warning
        ? { message: result.warning, variant: "warning" }
        : { message: "Question sent", variant: "success" })
    })
  }

  if (loading && !data) return <LoadingState label="Loading the plan…" />
  if (error && !data) return <div className="p-6 text-red-300">{error}</div>
  if (!data) return null

  const unanswered = data.questions.filter(item => item.required && !data.responses.some(response => response.question_id === item.id)).length
  const priorRevisionComments = localComments.filter(item => item.revision_id !== data.revision.id && item.selected_text && !isCriticComment(item))
  // The findings raised against other revisions, each with how it was
  // resolved: what a revision answered.
  const latest = data.plan.latest_revision
  const shown = data.revision.revision
  const viewingLatest = shown === latest
  const setParam = (name: string, value?: number) => {
    setSelectedBlock(null)
    setRevisionParam(name, value)
  }

  return <div className="flex h-full min-h-0 flex-col bg-[var(--theme-canvas,#0a0a0f)] text-zinc-200">
    <header data-plan-header className="flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 px-3 py-2 md:px-5 md:py-3">
      <div><Link to="/plans" className="flex items-center gap-1 text-xs text-zinc-500"><ArrowLeft size={13}/> Plan queue</Link><PlanTitle title={data.plan.title} kind={data.plan.kind}/>
        <RevisionControls latest={latest} shown={shown} compareWith={compareWith} status={data.plan.status} onChange={setParam}/></div>
      <div data-plan-actions className="flex w-full flex-wrap items-center gap-2 md:w-auto md:flex-nowrap"><Button variant="outline" size="sm" onClick={() => setFeedbackOpen(true)} className="min-h-11 lg:hidden"><PanelRight size={15}/> Feedback</Button><GoToAgentButton taskId={data.plan.task_id} />{data.plan.status === "proposed" && viewingLatest && <><label className="mr-2 flex min-h-11 w-full items-center gap-2 text-xs text-zinc-400 md:w-auto md:max-w-52" title="Remove the editable plan bundle after successful implementation; collaboration history is retained"><input type="checkbox" checked={cleanupAfterImplementation} disabled={busy} onChange={event => setCleanupAfterImplementation(event.target.checked)} className="accent-indigo-500"/>Clean up plan files after implementation</label><Button variant="destructive" size="sm" disabled={busy} onClick={() => void verdict("reject")} className="min-h-11 md:min-h-9">Reject</Button><Button variant="warning" size="sm" disabled={busy} onClick={() => void verdict("request-changes")} className="min-h-11 md:min-h-9">Request changes</Button><Button variant="success" size="sm" title={unanswered ? "Answer required choices first" : "Approve plan"} disabled={busy || unanswered > 0} onClick={() => void verdict("approve")} className="min-h-11 md:min-h-9">Approve</Button></>}{data.plan.status === "rejected" && <Button size="sm" onClick={() => void verdict("reopen")}>Reopen</Button>}</div>
    </header>
    {actionError && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">{actionError}</InlineNotice>}
    {notice && <InlineNotice variant={notice.variant} className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">{notice.message}</InlineNotice>}
    {!viewingLatest && <InlineNotice variant="warning" className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">You are reading revision {shown} of {latest}. <button className="underline" onClick={() => setParam("revision")}>Read the latest</button> to comment.</InlineNotice>}
    <div className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[minmax(0,1fr)_25rem]">
      {compareWith
        ? <RevisionDiff shown={shown} markdown={data.revision.markdown} compareWith={compareWith} revisions={revisions.data} error={revisions.error}/>
        : <PlanDocument markdown={data.revision.markdown} images={images} revisionID={data.revision.id} comments={localComments} findingFilter={findingFilter} onFindingFilter={setFindingFilter} selectedBlock={selectedBlock} onUpdateComment={viewingLatest ? editComment : undefined} onSelect={viewingLatest ? selectBlock : () => undefined} onDragStart={viewingLatest ? startDrag : () => undefined} onDragEnter={extendDrag} onDragEnd={endDrag}/>}
      <aside ref={feedbackRef} role={feedbackModal ? "dialog" : undefined} aria-modal={feedbackModal || undefined} aria-label="Plan feedback" tabIndex={-1} className={`${feedbackOpen ? "fixed inset-2 z-50 flex shadow-2xl" : "hidden"} min-h-0 flex-col overflow-y-auto rounded-lg border border-zinc-800 bg-zinc-950 p-4 lg:static lg:flex lg:rounded-none lg:border-y-0 lg:border-r-0`}>
        <div className="-mx-4 -mt-4 mb-4 flex min-h-14 shrink-0 items-center justify-between border-b border-zinc-800 px-4 lg:hidden">
          <h2 className="text-sm font-semibold text-zinc-200">Plan feedback</h2>
          <button aria-label="Close feedback" onClick={() => setFeedbackOpen(false)} className="flex h-11 w-11 items-center justify-center rounded text-zinc-400 hover:bg-zinc-900 hover:text-zinc-200"><X size={18}/></button>
        </div>
        {data.questions.length > 0 && <><h2 className="text-xs font-semibold uppercase text-zinc-500">Choices</h2><div className="mt-3 space-y-4">{data.questions.map(item => <PlanQuestionControl key={item.id} question={item} response={data.responses.find(response => response.question_id === item.id)} disabled={busy || !viewingLatest} onRespond={body => run(() => respondToPlanQuestion(baseUrl, id, item.key, body))}/>)}</div></>}
        <OtherRevisionFindings comments={localComments} revisionID={data.revision.id} filter={findingFilter}/>
        {viewingLatest && <div className="mt-4 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">{selectedBlock ? (selectedBlock.label === "Comment on selected blocks" ? "Comment on selected blocks" : "Comment on selected block") : "General comment"}</h2>
          {selectedBlock && <div className="mt-2 rounded bg-indigo-950/40 p-2 text-xs text-indigo-200"><span className="line-clamp-3">{selectedBlock.text}</span><button aria-label="Clear selected block" onClick={() => setSelectedBlock(null)} className="mt-1 flex items-center gap-1 text-zinc-400"><X size={12}/> Clear</button></div>}
          <textarea ref={commentInput} aria-label={selectedBlock ? (selectedBlock.label === "Comment on selected blocks" ? "Comment on selected blocks" : "Comment on selected block") : "General plan comment"} value={comment} onChange={event => setComment(event.target.value)} onKeyDown={event => keyboardSubmit(event, () => void submitComment(), busy || !comment.trim())} placeholder={selectedBlock ? "Comment on this block…" : "Leave general feedback…"} className="mt-2 w-full rounded border border-zinc-700 bg-zinc-900 p-2 text-sm"/>
          <Button size="sm" disabled={busy || !comment.trim()} onClick={() => void submitComment()} className="mt-2">{busy ? "Saving…" : "Add draft comment"}</Button>
          {priorRevisionComments.length > 0 && <details className="mt-4 text-sm text-zinc-400"><summary className="cursor-pointer text-xs font-semibold uppercase text-zinc-500">Prior revision feedback ({priorRevisionComments.length})</summary><div className="mt-2 space-y-2">{priorRevisionComments.map(item => <div key={item.id} className="rounded border border-zinc-800 p-2"><blockquote className="line-clamp-2 border-l border-zinc-700 pl-2 text-xs text-zinc-500">{item.selected_text}</blockquote><p className="mt-1">{item.body}</p></div>)}</div></details>}
        </div>}
        <div className="mt-6 border-t border-zinc-800 pt-4"><h2 className="text-xs font-semibold uppercase text-zinc-500">Questions & answers</h2><div className="my-3 space-y-2">{data.messages.map(message => <div key={message.id} className={`rounded p-2 ${message.author === "user" ? "bg-indigo-950/40" : "bg-zinc-900"}`}><ReviewMessageBody body={message.body} images={data.message_images?.[message.id] ?? NO_IMAGES}/></div>)}</div><div className="flex gap-2"><textarea aria-label="Question for plan agent" value={question} onChange={event => setQuestion(event.target.value)} onKeyDown={event => keyboardSubmit(event, () => void ask(), busy || !question.trim())} className="min-w-0 flex-1 rounded border border-zinc-700 bg-zinc-900 p-2 text-sm" placeholder="Ask the agent…"/><Button variant="secondary" size="icon" aria-label="Ask plan agent" disabled={busy || !question.trim()} onClick={() => void ask()}><Send size={15}/></Button></div></div>
      </aside>
    </div>
  </div>
}

function PlanQuestionControl({ question, response, disabled, onRespond }: { question: PlanQuestion; response?: { values_json: string; text: string }; disabled: boolean; onRespond: (body: { values?: string[]; text?: string }) => Promise<void> }) {
  const options = JSON.parse(question.options_json || "[]") as PlanOption[]
  const selected = response ? JSON.parse(response.values_json || "[]") as string[] : []
  const [text, setText] = useState(response?.text ?? "")
  if (question.kind === "free_text") return <div><label className="text-sm text-zinc-200">{question.prompt}{question.required && <span className="text-amber-400"> *</span>}<textarea value={text} onChange={event => setText(event.target.value)} onKeyDown={event => keyboardSubmit(event, () => void onRespond({ text }), disabled || !text.trim())} className="mt-2 w-full rounded border border-zinc-700 bg-zinc-900 p-2 text-sm"/></label><button disabled={disabled || !text.trim()} onClick={() => void onRespond({ text })} className="mt-1 text-xs text-indigo-300">Save answer</button></div>
  return <fieldset><legend className="text-sm">{question.prompt}{question.required && <span className="text-amber-400"> *</span>}</legend><div className="mt-2 space-y-1">{options.map(option => <label key={option.id} className="flex gap-2 text-sm text-zinc-400"><input type={question.kind === "single_choice" ? "radio" : "checkbox"} name={question.id} checked={selected.includes(option.id)} disabled={disabled} onChange={() => void onRespond({ values: question.kind === "single_choice" ? [option.id] : selected.includes(option.id) ? selected.filter(value => value !== option.id) : [...selected, option.id] })}/><span>{option.label}{option.description && <small className="block text-zinc-600">{option.description}</small>}</span></label>)}</div></fieldset>
}
