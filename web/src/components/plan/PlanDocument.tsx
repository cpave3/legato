import { createContext, isValidElement, memo, useContext, type ReactNode } from "react"
import ReactMarkdown, { type Components } from "react-markdown"
import remarkGfm from "remark-gfm"
import { MessageSquarePlus } from "lucide-react"
import type { ItemImage } from "../../lib/agentUi"
import type { PlanComment, PlanDesign } from "../../lib/plan"
import { DocumentImage, DocumentImages } from "../DocumentImages"
import { VisualMarkdownPre } from "../VisualMarkdownPre"
import { blockThreads, commentState, remarkOutermostBlocks, sourceBlock, type MarkdownNode, type SelectedBlock } from "./planBlocks"
import { findingFilterLabels, findingFilters, revisionComments, type FindingFilter } from "./planParts"
import { SectionLabel } from "../ui/SectionLabel"
import type { BlockEvents } from "./useBlockSelection"
import { CommentList, CriticFinding } from "./PlanComments"
import { PlanDesignEmbed } from "./PlanDesignEmbed"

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
  // The designs the revision embeds and the origin their frames load from.
  designs: PlanDesign[]
  designOrigin: string
}

const PlanRenderContext = createContext<PlanRenderContextValue | null>(null)

// A block's frame: the accent's tint while selected, the panel's tint while
// it has comments. Threading shows by tint, never by a side stripe. The
// edge is a ring, not a border, so a heading's margin still falls outside.
function frameTone(selected: boolean, commented: boolean) {
  if (selected) return "ring-1 ring-inset ring-lw-accent bg-lw-accent-soft"
  if (commented) return "ring-1 ring-inset ring-lw-line bg-lw-surface"
  return "hover:ring-1 hover:ring-inset hover:ring-lw-line"
}

// BlockFrame is a block that takes comments: its comment button, and beside
// it the comments and findings that start at it.
function BlockFrame({ block, context, children }: { block: SelectedBlock; context: PlanRenderContextValue; children: ReactNode }) {
  const { selectedBlock, events } = context
  const threads = blockThreads(block, context.anchoredComments, context.anchoredFindings)
  const selected = !!selectedBlock && block.start >= selectedBlock.start && block.end <= selectedBlock.end
  const state = commentState(threads.covered)
  const threaded = threads.comments.length + threads.findings.length > 0
  return <div id={`plan-block-${block.start}`} className={`group relative my-1 rounded-lg pl-8 pr-2 transition-[background-color,box-shadow] ${threaded ? "lg:grid lg:grid-cols-[minmax(0,1fr)_18rem] lg:gap-4" : ""} ${frameTone(selected, !!state)}`}>
    <button
      type="button"
      aria-label={block.label}
      aria-pressed={selected}
      data-commented={state}
      onClick={() => events.onSelect(block)}
      onMouseDown={event => events.onDragStart(block, event)}
      onMouseEnter={() => events.onDragEnter(block)}
      onMouseUp={events.onDragEnd}
      className="absolute left-1 top-2 flex size-6 items-center justify-center rounded-md text-lw-text-2 opacity-60 hover:bg-lw-raised hover:text-lw-link focus:opacity-100 group-hover:opacity-100"
    ><MessageSquarePlus size={14} aria-hidden="true"/></button>
    <div className="max-w-[65ch]">{children}</div>
    {threaded && <div className="mb-2 space-y-2 rounded-md bg-lw-raised p-2 lg:my-2" aria-label="Block comment thread">
      <CommentList comments={threads.comments} onUpdate={context.onUpdateComment}/>
      {threads.findings.map(comment => <CriticFinding key={comment.id} comment={comment}/>)}
    </div>}
  </div>
}

// designCodeSource is a `design` fence's text, else null.
function designCodeSource(children: ReactNode) {
  if (!isValidElement<{ className?: string; children?: ReactNode }>(children)) return null
  if (!/^language-design(?:\s|$)/i.test(children.props.className ?? "")) return null
  const source = children.props.children
  return typeof source === "string" ? source : null
}

// PlanPre is a fenced block: a design the plan embeds, else a diagram, a
// mockup or code.
function PlanPre({ children }: { children?: ReactNode }) {
  const context = useContext(PlanRenderContext)
  const design = designCodeSource(children)
  if (design !== null && context) return <PlanDesignEmbed source={design} designs={context.designs} origin={context.designOrigin}/>
  return <VisualMarkdownPre>{children}</VisualMarkdownPre>
}

function PlanMarkdownBlock({ node, kind, children }: { node?: unknown; kind: string; children: ReactNode }) {
  const context = useContext(PlanRenderContext)
  if (!context) throw new Error("PlanMarkdownBlock must be rendered inside PlanRenderContext")
  const block = sourceBlock(context.markdown, node as MarkdownNode | undefined, kind)
  if (!block) return <>{children}</>
  return <BlockFrame block={block} context={context}>{children}</BlockFrame>
}

const planMarkdownComponents: Components = {
  // The page's h1 is the rail word and the plan's title its h2, so the
  // document's headings start at h3: its own title is never a second h1.
  h1: props => <PlanMarkdownBlock node={props.node} kind="heading"><h3 className="mb-4 mt-1 text-2xl font-semibold leading-8">{props.children}</h3></PlanMarkdownBlock>,
  h2: props => <PlanMarkdownBlock node={props.node} kind="heading"><h4 className="mb-3 mt-6 text-lg font-semibold">{props.children}</h4></PlanMarkdownBlock>,
  h3: props => <PlanMarkdownBlock node={props.node} kind="heading"><h5 className="mb-2 mt-5 text-base font-semibold">{props.children}</h5></PlanMarkdownBlock>,
  h4: props => <PlanMarkdownBlock node={props.node} kind="heading"><h6 className="mb-2 mt-4 text-base font-semibold">{props.children}</h6></PlanMarkdownBlock>,
  h5: props => <PlanMarkdownBlock node={props.node} kind="heading"><h6 className="mb-2 mt-4 text-sm font-semibold">{props.children}</h6></PlanMarkdownBlock>,
  h6: props => <PlanMarkdownBlock node={props.node} kind="heading"><h6 className="mb-2 mt-4 text-sm font-semibold text-lw-text-2">{props.children}</h6></PlanMarkdownBlock>,
  p: props => <PlanMarkdownBlock node={props.node} kind="paragraph"><p className="my-3 text-lw-text">{props.children}</p></PlanMarkdownBlock>,
  li: ({ children }) => <li className="ml-5 list-item">{children}</li>,
  blockquote: props => <PlanMarkdownBlock node={props.node} kind="blockquote"><blockquote className="my-3 border-l-2 border-lw-line-strong pl-3 text-lw-text-2">{props.children}</blockquote></PlanMarkdownBlock>,
  pre: props => <PlanMarkdownBlock node={props.node} kind="code block"><PlanPre>{props.children}</PlanPre></PlanMarkdownBlock>,
  tr: ({ children }) => <div role="row" className="grid grid-flow-col border-b border-lw-line">{children}</div>,
  ul: props => <PlanMarkdownBlock node={props.node} kind="list"><ul className="my-3 list-disc">{props.children}</ul></PlanMarkdownBlock>,
  ol: props => <PlanMarkdownBlock node={props.node} kind="list"><ol className="my-3 list-decimal">{props.children}</ol></PlanMarkdownBlock>,
  table: props => <PlanMarkdownBlock node={props.node} kind="table"><div role="table" className="my-4 overflow-x-auto">{props.children}</div></PlanMarkdownBlock>,
  thead: ({ children }) => <div role="rowgroup" className="font-semibold">{children}</div>,
  tbody: ({ children }) => <div role="rowgroup">{children}</div>,
  th: ({ children }) => <div role="columnheader" className="p-2 text-left">{children}</div>,
  td: ({ children }) => <div role="cell" className="p-2">{children}</div>,
  code: ({ children }) => <code className="rounded-sm bg-lw-raised px-1 font-lw-mono text-sm">{children}</code>,
  img: ({ src, alt }) => <DocumentImage src={src} alt={alt} />,
}

const noDesigns: PlanDesign[] = []

function FindingFilterButtons({ count, filter, onFilter }: { count: number; filter: FindingFilter; onFilter: (filter: FindingFilter) => void }) {
  return <div role="group" aria-label="Show the critic's findings" className="mb-4 flex flex-wrap items-center gap-1 text-xs">
    <span className="mr-1 text-lw-text-2">Critic's findings ({count})</span>
    {findingFilters.map(item => <button key={item} type="button" aria-pressed={filter === item} onClick={() => onFilter(item)} className={`min-h-8 rounded-md px-2 font-medium transition-colors ${filter === item ? "bg-lw-selected text-lw-text shadow-[inset_0_0_0_1px] shadow-lw-accent-ring" : "text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"}`}>{findingFilterLabels[item]}</button>)}
  </div>
}

// PlanDocument is one revision's Markdown with its comments and findings.
// It is memoised: typing in the side panel must not draw it again.
export const PlanDocument = memo(function PlanDocument({ markdown, images, designs = noDesigns, designOrigin = "", revisionID, comments, findingFilter, onFindingFilter, selectedBlock, onUpdateComment, events }: {
  markdown: string
  images: ItemImage[]
  // designs are those the revision's design blocks embed, pinned at submit
  // (LEG-1051); their frames load from designOrigin, the content origin.
  designs?: PlanDesign[]
  designOrigin?: string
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
  const renderContext = { markdown, anchoredComments: shown.anchored, anchoredFindings: shown.anchoredFindings, selectedBlock, onUpdateComment, events, designs, designOrigin }

  return <PlanRenderContext.Provider value={renderContext}><div data-plan-document>
    {shown.findingCount > 0 && <FindingFilterButtons count={shown.findingCount} filter={findingFilter} onFilter={onFindingFilter}/>}
    <article className="text-base leading-relaxed">
      <DocumentImages images={images}><ReactMarkdown remarkPlugins={[remarkGfm, remarkOutermostBlocks]} components={planMarkdownComponents}>{markdown}</ReactMarkdown></DocumentImages>
    </article>
    {shown.generalFindings.length > 0 && <section role="region" aria-label="Critic's findings on the whole document" className="mt-8 border-t border-lw-line pt-4"><SectionLabel as="h3" className="mb-3">Findings on the whole document</SectionLabel><div className="space-y-2">{shown.generalFindings.map(item => <CriticFinding key={item.id} comment={item} showQuote/>)}</div></section>}
    {shown.general.length > 0 && <section role="region" aria-label="General feedback" className="mt-8 border-t border-lw-line pt-4"><SectionLabel as="h3" className="mb-3">General feedback</SectionLabel><div className="space-y-2"><CommentList comments={shown.general} onUpdate={onUpdateComment}/></div></section>}
  </div></PlanRenderContext.Provider>
})
