import { memo } from "react"
import ReactMarkdown from "react-markdown"
import remarkGfm from "remark-gfm"
import type { ItemImage } from "../lib/agentUi"
import { cn } from "../lib/utils"
import { CopyablePre } from "./CopyablePre"
import { DocumentImage, DocumentImages } from "./DocumentImages"
import { MermaidMarkdownPre } from "./MermaidDiagram"
import { VisualMarkdownPre } from "./VisualMarkdownPre"

interface MarkdownBodyProps {
  body: string
  disableImages?: boolean
  skipHtml?: boolean
  renderMermaid?: boolean
  renderPlanVisuals?: boolean
  // The image files the Markdown names, for a plan or a review: each is
  // drawn from Legato's copy and opens full size. Without the list, images
  // are left to the browser.
  images?: ItemImage[]
}

const compactPreClassName = "my-2 max-w-full overflow-x-auto rounded border border-zinc-700 bg-[var(--theme-canvas,rgba(0,0,0,0.4))] p-2 font-mono text-xs leading-5 text-zinc-200"

export const MarkdownBody = memo(function MarkdownBody({ body, disableImages = false, skipHtml = false, renderMermaid = false, renderPlanVisuals = false, images }: MarkdownBodyProps) {
  const drawn = (
    <div className="min-w-0 break-words text-sm leading-5">
      <ReactMarkdown
        skipHtml={skipHtml}
        remarkPlugins={[remarkGfm]}
        components={{
          ...(disableImages
            ? { img: ({ alt }: { alt?: string }) => <>{alt}</> }
            : images
              ? { img: ({ src, alt }: { src?: string; alt?: string }) => <DocumentImage src={src} alt={alt} /> }
              : {}),
          p: ({ children }) => <p className="my-2 first:mt-0 last:mb-0">{children}</p>,
          h1: ({ children }) => <h1 className="mb-1 mt-3 text-base font-semibold text-zinc-100 first:mt-0">{children}</h1>,
          h2: ({ children }) => <h2 className="mb-1 mt-3 text-sm font-semibold text-zinc-100 first:mt-0">{children}</h2>,
          h3: ({ children }) => <h3 className="mb-1 mt-3 text-sm font-semibold text-zinc-100 first:mt-0">{children}</h3>,
          ul: ({ children }) => <ul className="my-2 list-disc space-y-1 pl-5">{children}</ul>,
          ol: ({ children }) => <ol className="my-2 list-decimal space-y-1 pl-5">{children}</ol>,
          blockquote: ({ children }) => <blockquote className="my-2 border-l-2 border-zinc-600 pl-3 text-zinc-400">{children}</blockquote>,
          a: ({ children, href }) => <a href={href} target="_blank" rel="noreferrer" className="text-indigo-300 underline decoration-indigo-500/60 underline-offset-2">{children}</a>,
          pre: ({ children }) => renderPlanVisuals
            ? <VisualMarkdownPre fallbackClassName={compactPreClassName}>{children}</VisualMarkdownPre>
            : renderMermaid
              ? <MermaidMarkdownPre fallbackClassName={compactPreClassName} copyable>{children}</MermaidMarkdownPre>
              : <CopyablePre className={compactPreClassName}>{children}</CopyablePre>,
          code: ({ children, className, ...props }) => (
            <code {...props} className={cn(className, !className && "rounded bg-[var(--theme-surface,rgba(0,0,0,0.3))] px-1 py-0.5 font-mono text-[0.9em] text-zinc-100")}>{children}</code>
          ),
          table: ({ children }) => <div className="my-2 overflow-x-auto"><table className="w-full border-collapse text-xs">{children}</table></div>,
          th: ({ children }) => <th className="border border-zinc-700 bg-zinc-900 px-2 py-1 text-left">{children}</th>,
          td: ({ children }) => <td className="border border-zinc-700 px-2 py-1 align-top">{children}</td>,
        }}
      >
        {body}
      </ReactMarkdown>
    </div>
  )
  return images && !disableImages ? <DocumentImages images={images}>{drawn}</DocumentImages> : drawn
})
