import { createContext, memo, useContext, type ReactNode } from "react"
import ReactMarkdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"
import { MessageSquarePlus } from "lucide-react"
import type { ItemImage } from "../../lib/agentUi"
import type { PlanComment } from "../../lib/plan"
import { DocumentImage, DocumentImages } from "../DocumentImages"
import { VisualMarkdownPre } from "../VisualMarkdownPre"
import { blockThreads, commentState, remarkOutermostBlocks, sourceBlock, type MarkdownNode, type SelectedBlock } from "./planBlocks"
import { findingFilters, revisionComments, type FindingFilter } from "./planParts"
import type { BlockEvents } from "./useBlockSelection"
import { CommentList, CriticFinding } from "./PlanComments"

type UpdateComment = (comment: PlanComment, body: string) => Promise<void>

type PlanRenderContextValue = {
  markdown: string
  anchoredComments: PlanComment[]
  // anchoredFindings are a critic's, shown on the block their quote starts in.
  anchoredFindings: PlanComment[]
  selectedBlock: SelectedBlock | null
  // onUpdateComment is missing where comments are read-only (an earlier revision).
  onUpdateComment?: UpdateComment
  events: BlockEvents
}

const PlanRenderContext = createContext<PlanRenderContextValue | null>(null)

function frameTone(selected: boolean, commented: boolean) {
  if (selected) return "border-indigo-400 bg-indigo-950/35"
  if (commented) return "border-amber-500/70 bg-amber-950/15"
  return "border-transparent hover:border-zinc-700 hover:bg-zinc-900/40"
}

// BlockFrame is a block that takes comments: its comment button, and beside
// it the comments and findings that start at it.
function BlockFrame({ block, context, children }: { block: SelectedBlock; context: PlanRenderContextValue; children: ReactNode }) {
  const { selectedBlock, events } = context
  const threads = blockThreads(block, context.anchoredComments, context.anchoredFindings)
  const selected = !!selectedBlock && block.start >= selectedBlock.start && block.end <= selectedBlock.end
  const state = commentState(threads.covered)
  const threaded = threads.comments.length + threads.findings.length > 0
  return <div id={`plan-block-${block.start}`} className={`group relative my-1 rounded border-l-2 pl-7 pr-2 transition-colors ${threaded ? "lg:grid lg:grid-cols-[minmax(0,1fr)_18rem] lg:gap-4" : ""} ${frameTone(selected, !!state)}`}>
    <button
      type="button"
      aria-label={block.label}
      aria-pressed={selected}
      data-commented={state}
      onClick={() => events.onSelect(block)}
      onMouseDown={event => events.onDragStart(block, event)}
      onMouseEnter={() => events.onDragEnter(block)}
      onMouseUp={events.onDragEnd}
      className="absolute left-1 top-2 rounded p-1 text-zinc-600 opacity-60 hover:bg-zinc-800 hover:text-indigo-300 focus:opacity-100 group-hover:opacity-100"
    ><MessageSquarePlus size={14}/></button>
    <div>{children}</div>
    {threaded && <div className="mb-3 space-y-2 border-l border-indigo-700/60 pl-3 lg:my-2" aria-label="Block comment thread">
      <CommentList comments={threads.comments} onUpdate={context.onUpdateComment}/>
      {threads.findings.map(comment => <CriticFinding key={comment.id} comment={comment}/>)}
    </div>}
  </div>
}

function PlanMarkdownBlock({ node, kind, children }: { node?: unknown; kind: string; children: ReactNode }) {
  const context = useContext(PlanRenderContext)
  if (!context) throw new Error("PlanMarkdownBlock must be rendered inside PlanRenderContext")
  const block = sourceBlock(context.markdown, node as MarkdownNode | undefined, kind)
  if (!block) return <>{children}</>
  return <BlockFrame block={block} context={context}>{children}</BlockFrame>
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

function FindingFilterButtons({ count, filter, onFilter }: { count: number; filter: FindingFilter; onFilter: (filter: FindingFilter) => void }) {
  return <div role="group" aria-label="Show the critic's findings" className="mb-3 flex flex-wrap items-center gap-1 text-xs">
    <span className="mr-1 text-zinc-500">Critic's findings ({count}):</span>
    {findingFilters.map(item => <button key={item} type="button" aria-pressed={filter === item} onClick={() => onFilter(item)} className={`min-h-8 rounded px-2 capitalize ${filter === item ? "bg-amber-700/60 text-amber-50" : "bg-zinc-800 text-zinc-400 hover:text-zinc-200"}`}>{item}</button>)}
  </div>
}

// PlanDocument is one revision's Markdown with its comments and findings.
// It is memoised: typing in the side panel must not draw it again.
export const PlanDocument = memo(function PlanDocument({ markdown, images, revisionID, comments, findingFilter, onFindingFilter, selectedBlock, onUpdateComment, events }: {
  markdown: string
  images: ItemImage[]
  revisionID: string
  comments: PlanComment[]
  findingFilter: FindingFilter
  onFindingFilter: (filter: FindingFilter) => void
  selectedBlock: SelectedBlock | null
  // onUpdateComment is missing where comments are read-only (an earlier revision).
  onUpdateComment?: UpdateComment
  events: BlockEvents
}) {
  const shown = revisionComments(comments, revisionID, findingFilter)
  const renderContext = { markdown, anchoredComments: shown.anchored, anchoredFindings: shown.anchoredFindings, selectedBlock, onUpdateComment, events }

  return <PlanRenderContext.Provider value={renderContext}><main data-plan-document className="overflow-y-auto p-3 md:p-6"><div className="mx-auto max-w-4xl">
    {shown.findingCount > 0 && <FindingFilterButtons count={shown.findingCount} filter={findingFilter} onFilter={onFindingFilter}/>}
    <article className="rounded border border-zinc-800 bg-zinc-950 p-5 leading-7">
      <DocumentImages images={images}><ReactMarkdown remarkPlugins={[remarkGfm, remarkOutermostBlocks]} components={planMarkdownComponents}>{markdown}</ReactMarkdown></DocumentImages>
    </article>
    {shown.generalFindings.length > 0 && <section role="region" aria-label="Critic's findings on the whole document" className="mt-6 rounded border border-amber-900/50 bg-zinc-950 p-5"><h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-amber-300/80">Findings on the whole document</h2><div className="space-y-2">{shown.generalFindings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></section>}
    {shown.general.length > 0 && <section role="region" aria-label="General feedback" className="mt-6 rounded border border-zinc-800 bg-zinc-950 p-5"><h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-zinc-400">General feedback</h2><div className="space-y-2"><CommentList comments={shown.general} onUpdate={onUpdateComment}/></div></section>}
  </div></main></PlanRenderContext.Provider>
})
