import { memo, type ReactNode } from "react"
import { BookOpen, Plug } from "lucide-react"
import { useKeptState, useWholeCall } from "./feedContext"
import { ReadImageRow } from "./ReadImageRow"
import { Chip } from "./ui/Chip"
import { Button } from "./ui/Button"
import { DisclosureIcon } from "./ui/DisclosureIcon"
import { isImagePath } from "../lib/agentImage"
import { mcpToolName } from "../lib/mcpToolName"
import type { NativeToolItem as ToolCallItem } from "../lib/nativeAgentSync"
import { sentenceCase } from "../lib/sentenceCase"
import { bashView, editView, patchLineClass, patchLines, patchView, readView, toolCallParts, writeView } from "../lib/toolCallView"

// What every kind of tool call card is given: the call, whether it shares a
// border with others, and whether it is open.
interface ToolCardProps {
  agentId: string
  tool: ToolCallItem
  grouped: boolean
  expanded: boolean
  onToggle: () => void
}

// One tool call in the conversation, drawn by the card for its kind of tool.
export const ToolCallCard = memo(function ToolCallCard({ agentId, tool, grouped }: { agentId: string; tool: ToolCallItem; grouped: boolean }) {
  // An edit opens its diff unasked only when it stands alone; in a group every
  // call starts as one line. A click overrides either default.
  const [override, setExpanded] = useKeptState<boolean | null>(`${tool.key}:open`, null)
  const expanded = override ?? ((tool.toolName === "edit" || tool.toolName === "patch") && !grouped)
  const whole = useWholeCall(tool, expanded)
  return (
    <>
      {toolCard({ agentId, tool: whole.tool, grouped, expanded, onToggle: () => setExpanded(!expanded) })}
      {whole.loading && <p role="status" className="px-3 pb-2 text-xs text-lw-text-2">Loading the rest…</p>}
      {whole.error !== null && (
        <div role="alert" className="flex flex-wrap items-center gap-2 px-3 pb-2 text-xs text-lw-error">
          <span className="min-w-0 break-words">Could not load the rest: {whole.error}</span>
          <Button size="sm" variant="outline" onClick={whole.retry}>Try again</Button>
        </div>
      )}
    </>
  )
})

// The card for a call's kind of tool.
function toolCard(props: ToolCardProps): ReactNode {
  switch (props.tool.toolName) {
    case "edit": return <EditToolCard {...props} />
    case "patch": return <PatchToolCard {...props} />
    case "write": return <WriteToolCard {...props} />
    case "bash": return <BashToolCard {...props} />
    case "read": return <ReadToolCard {...props} />
    default: return <OtherToolCard {...props} />
  }
}

// The line a call is drawn as, which opens to what it did. The header is the
// call's own badge and details; its time and the arrow follow.
function ToolCardFrame({ grouped, expanded, onToggle, durationMs, title, header, bodyClass = "border-t border-lw-line px-3 py-2", children }: {
  grouped: boolean
  expanded: boolean
  onToggle: () => void
  durationMs?: number
  title?: string
  header: ReactNode
  bodyClass?: string
  children: ReactNode
}) {
  return (
    <div>
      <button
        aria-expanded={expanded}
        className={`flex w-full items-center gap-2 px-3 text-left ${grouped ? "py-1" : "py-1.5"}`}
        title={title}
        onClick={onToggle}
      >
        {header}
        {durationMs !== undefined && <span className="font-lw-mono text-xs tabular-nums text-lw-text-2">{durationMs}ms</span>}
        <DisclosureIcon open={expanded} className="ml-auto" />
      </button>
      {expanded && (
        <div className={bodyClass}>
          {children}
        </div>
      )}
    </div>
  )
}

// An edit, as the diff of what it replaced.
function EditToolCard({ tool, grouped, expanded, onToggle }: ToolCardProps) {
  const { path, filename, oldStr, newStr, replacements } = editView(tool)
  return (
    <ToolCardFrame grouped={grouped} expanded={expanded} onToggle={onToggle} durationMs={tool.durationMs} header={<>
      <Chip>edit</Chip>
      <span className="text-xs font-lw-mono text-lw-text truncate">{filename}</span>
      {replacements !== undefined && (
        <span className="shrink-0 text-xs text-lw-text-2">({replacements} replacement{replacements !== 1 ? "s" : ""})</span>
      )}
    </>}>
      {path !== filename && <div className="text-xs text-lw-text-2 mb-1">{path}</div>}
      <div className="font-lw-mono text-xs whitespace-pre">
        {oldStr.split("\n").map((line, i) => (
          <div key={`old-${i}`} className={`px-2 ${patchLineClass("-")}`}>
            - {line}
          </div>
        ))}
        {newStr.split("\n").map((line, i) => (
          <div key={`new-${i}`} className={`px-2 ${patchLineClass("+")}`}>
            + {line}
          </div>
        ))}
      </div>
    </ToolCardFrame>
  )
}

// A change to one or more files, as the diff of each.
function PatchToolCard({ tool, grouped, expanded, onToggle }: ToolCardProps) {
  const { summary, changes, failure } = patchView(tool)
  return (
    <ToolCardFrame grouped={grouped} expanded={expanded} onToggle={onToggle} durationMs={tool.durationMs} bodyClass="space-y-2 border-t border-lw-line px-3 py-2" header={<>
      <Chip>patch</Chip>
      <span className="text-xs font-lw-mono text-lw-text truncate">{summary || changes.map((change) => change.path.split("/").pop()).join(", ")}</span>
      {failure && <span className="shrink-0 text-xs text-lw-error">not applied</span>}
    </>}>
      {failure && <div className="text-xs text-lw-error">{failure}</div>}
      {changes.map((change) => (
        <div key={change.path}>
          <div className="mb-1 flex min-w-0 flex-wrap gap-x-2 text-xs text-lw-text-2">
            <span className="font-medium">{sentenceCase(change.kind)}</span>
            <span className="min-w-0 break-all">{change.path}</span>
            {change.movePath && <span className="min-w-0 break-all">→ {change.movePath}</span>}
          </div>
          <div className="font-lw-mono text-xs whitespace-pre overflow-x-auto">
            {patchLines(change).map((line, i) => (
              <div key={i} className={`px-2 ${patchLineClass(line)}`}>{line}</div>
            ))}
          </div>
        </div>
      ))}
    </ToolCardFrame>
  )
}

// A file written whole: its path, and what went into it.
function WriteToolCard({ tool, grouped, expanded, onToggle }: ToolCardProps) {
  const { path, filename, content, bytesWritten, created } = writeView(tool)
  return (
    <ToolCardFrame grouped={grouped} expanded={expanded} onToggle={onToggle} durationMs={tool.durationMs} header={<>
      <Chip>write</Chip>
      <span className="text-xs font-lw-mono text-lw-text truncate">{filename}</span>
      {created && <span className="text-xs text-lw-live">created</span>}
      {bytesWritten !== undefined && <span className="text-xs text-lw-text-2">{bytesWritten}B</span>}
    </>}>
      {path !== filename && <div className="text-xs text-lw-text-2 mb-1">{path}</div>}
      <pre className="font-lw-mono text-xs text-lw-text whitespace-pre-wrap max-h-60 overflow-y-auto">{content}</pre>
    </ToolCardFrame>
  )
}

// A shell command, and what it printed.
function BashToolCard({ tool, grouped, expanded, onToggle }: ToolCardProps) {
  const { command, stdout, stderr, exitCode } = bashView(tool)
  return (
    <ToolCardFrame grouped={grouped} expanded={expanded} onToggle={onToggle} durationMs={tool.durationMs} header={<>
      <Chip>bash</Chip>
      <span className="text-xs font-lw-mono text-lw-text truncate">{command.slice(0, 80)}{command.length > 80 ? "…" : ""}</span>
      {exitCode !== undefined && (
        <span className={`shrink-0 text-xs ${exitCode === 0 ? "text-lw-live" : "text-lw-error"}`}>exit {exitCode}</span>
      )}
    </>}>
      <div className="font-lw-mono text-xs text-lw-text-2 mb-1">$ {command}</div>
      {stdout && <pre className="font-lw-mono text-xs text-lw-text whitespace-pre-wrap max-h-60 overflow-y-auto">{stdout}</pre>}
      {stderr && <pre className="font-lw-mono text-xs text-lw-error whitespace-pre-wrap max-h-40 overflow-y-auto">{stderr}</pre>}
    </ToolCardFrame>
  )
}

// A file read, as one line with its name.
function ReadToolCard({ agentId, tool, grouped }: ToolCardProps) {
  const { path, filename } = readView(tool)
  // The agent saw an image; the person can open it from the row.
  if (isImagePath(path)) return <ReadImageRow agentId={agentId} path={path} callId={tool.key} grouped={grouped} />
  return (
    <div className={`text-xs text-lw-text-2 ${grouped ? "px-3 py-1" : "px-1 py-0.5"}`}>
      <div className="flex items-center gap-2">
        <Chip>read</Chip>
        <span className="truncate font-lw-mono">{filename}</span>
      </div>
      {tool.skillName && (
        <div className="ml-12 mt-0.5 flex items-center gap-1.5 text-lw-text">
          <BookOpen aria-hidden="true" size={12} className="shrink-0 text-lw-text-2" />
          <span>Skill: {tool.skillName}</span>
        </div>
      )}
    </div>
  )
}

// Any other tool: its name and summary, opening to its arguments and result.
function OtherToolCard({ tool, grouped, expanded, onToggle }: ToolCardProps) {
  const name = tool.toolName
  const { args, result, summary } = toolCallParts(tool)
  // An MCP server's tool: the server as the badge, with a plug to mark it
  // as MCP, then the tool in words. The raw name is in the tooltip and the
  // expanded view.
  const mcp = mcpToolName(name)
  return (
    <ToolCardFrame grouped={grouped} expanded={expanded} onToggle={onToggle} durationMs={tool.durationMs} title={mcp ? name : undefined} header={<>
      {mcp ? (
        <>
          <span data-mcp="" className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-lw-raised px-1.5 py-0.5 text-xs font-medium text-lw-text-2">
            <Plug size={12} aria-label="MCP" className="shrink-0" />
            {mcp.serverLabel}
          </span>
          <span className="shrink-0 text-xs font-medium text-lw-text">{mcp.toolLabel}</span>
        </>
      ) : (
        <Chip>{name}</Chip>
      )}
      <span className={`text-xs truncate ${mcp ? "text-lw-text-2" : "text-lw-text"}`}>{summary}</span>
    </>}>
      {mcp && (
        <div className="mb-1 text-xs text-lw-text-2">
          MCP tool <span className="font-lw-mono text-lw-text-2 break-all">{name}</span>
        </div>
      )}
      {Object.keys(args).length > 0 && (
        <>
          <div className="text-xs text-lw-text-2 mb-1">Args</div>
          <pre className="font-lw-mono text-xs text-lw-text whitespace-pre-wrap max-h-40 overflow-y-auto">{JSON.stringify(args, null, 2)}</pre>
        </>
      )}
      {Object.keys(result).length > 0 && (
        <>
          <div className="text-xs text-lw-text-2 mt-2 mb-1">Result</div>
          <pre className="font-lw-mono text-xs text-lw-text whitespace-pre-wrap max-h-40 overflow-y-auto">{JSON.stringify(result, null, 2)}</pre>
        </>
      )}
    </ToolCardFrame>
  )
}
