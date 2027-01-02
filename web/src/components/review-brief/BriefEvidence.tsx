import { useState } from "react"
import { ChevronRight, ExternalLink } from "lucide-react"
import { cn } from "../../lib/utils"
import type { ReviewBriefAnchor, ReviewBriefItem } from "../../lib/review"

// An item's evidence: one line per anchor (pull request, file:lines as a
// GitHub link, how many lines), its excerpt opened on demand and capped,
// and where the item came from.

const excerptCap = 12

const sourceWord: Record<string, string> = {
  diff: "From the diff", finding: "Finding", triage: "Triage", plan: "Plan", path_rule: "Path rule", test: "Test", requirements: "Requirements", check: "Check",
}

function sourceLabel(source: ReviewBriefItem["source"]): string {
  if (!source?.type) return ""
  const parts = [sourceWord[source.type] ?? source.type]
  if (source.ref) parts.push(source.ref)
  const head = parts.join(" · ")
  return source.text ? `${head}, “${source.text}”` : head
}

function blobURL(repo: string | undefined, sha: string | undefined, path: string, start: number, end: number): string | undefined {
  if (!repo || !sha) return undefined
  return `https://github.com/${repo}/blob/${sha}/${path}#L${start}-L${end}`
}

function Anchor({ anchor, repo }: { anchor: ReviewBriefAnchor; repo?: string }) {
  const [open, setOpen] = useState(false)
  const [all, setAll] = useState(false)
  const where = `${anchor.path}:${anchor.start_line}–${anchor.end_line}`
  const href = blobURL(repo, anchor.head_sha, anchor.path, anchor.start_line, anchor.end_line)
  const span = Math.max(1, anchor.end_line - anchor.start_line + 1)
  const lines = anchor.excerpt ? anchor.excerpt.replace(/\n$/, "").split("\n") : []
  const shown = all ? lines : lines.slice(0, excerptCap)
  return (
    <li className="min-w-0">
      <div className="flex min-w-0 items-center gap-2 py-1 text-xs">
        {lines.length > 0 ? (
          <button type="button" aria-expanded={open} aria-label={`${open ? "Hide" : "Show"} the lines of ${where}`} onClick={() => setOpen(!open)}
            className="flex size-6 shrink-0 items-center justify-center rounded text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">
            <ChevronRight size={13} className={cn("transition-transform", open && "rotate-90")} />
          </button>
        ) : <span className="size-6 shrink-0" />}
        <span className="shrink-0 font-mono text-lw-text-2">#{anchor.pr}</span>
        {href ? (
          <a href={href} target="_blank" rel="noreferrer" className="inline-flex min-w-0 items-center gap-1 font-mono text-lw-link hover:underline">
            <span className="truncate">{where}</span><ExternalLink size={11} className="shrink-0" />
          </a>
        ) : <span className="min-w-0 truncate font-mono text-lw-text">{where}</span>}
        <span className="ml-auto shrink-0 pl-2 text-lw-text-2">{span === 1 ? "1 line" : `${span} lines`}</span>
      </div>
      {open && (
        <div className="mb-2 ml-8 overflow-hidden rounded-md border border-lw-line bg-lw-ground">
          <pre className="overflow-x-auto py-2 font-lw-mono text-xs leading-5 text-lw-text">
            {shown.map((line, i) => (
              <div key={i} className="flex">
                <span aria-hidden className="w-10 shrink-0 select-none pr-3 text-right text-lw-text-2">{anchor.start_line + i}</span>
                <span className="whitespace-pre pr-3">{line || " "}</span>
              </div>
            ))}
          </pre>
          {lines.length > excerptCap && (
            <button type="button" onClick={() => setAll(!all)} className="w-full border-t border-lw-line px-3 py-1.5 text-left text-xs text-lw-link hover:bg-lw-surface">
              {all ? "Show fewer" : `Show all ${lines.length} lines`}
            </button>
          )}
        </div>
      )}
    </li>
  )
}

export function BriefEvidence({ item, repo }: { item: ReviewBriefItem; repo?: string }) {
  const source = sourceLabel(item.source)
  if (item.anchors.length === 0 && !source) return null
  return (
    <section aria-label="Evidence" className="mt-4 border-t border-lw-line pt-3">
      <div className="mb-1 flex flex-wrap items-baseline justify-between gap-x-4 text-xs text-lw-text-2">
        <h4 className="font-normal">Evidence</h4>
        {source && <span className="min-w-0 text-right">{source}</span>}
      </div>
      {item.anchors.length > 0 && <ul>{item.anchors.map((anchor) => <Anchor key={`${anchor.pr}:${anchor.path}:${anchor.start_line}`} anchor={anchor} repo={repo} />)}</ul>}
    </section>
  )
}
