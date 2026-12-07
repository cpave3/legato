import { agentKindTone, agentToolLabel } from "../lib/agentKind"
import { cn } from "../lib/utils"

interface AgentKindBadgeProps {
  kind: string | undefined
  // The engram the agent runs as, named after the tool.
  engram?: string
  accountLabel?: string
  // Driven through its native endpoint rather than its terminal.
  isNative: boolean
  className?: string
}

// Which agent tool a session runs and how Legato is connected to it. Chimera
// and Claude Code share the native panel, so the panel alone does not say.
export function AgentKindBadge({ kind, engram, accountLabel, isNative, className }: AgentKindBadgeProps) {
  const tool = agentToolLabel(kind, engram)
  const label = kind === "claude-code" && accountLabel ? accountLabel : tool
  const identity = label === tool ? label : `${label}, ${tool}`
  const connection = isNative ? "native" : "terminal"
  return (
    <span
      aria-label={`${identity}, ${connection} session`}
      title={`${identity} · ${connection} session`}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium leading-none",
        agentKindTone(kind),
        className,
      )}
    >
      <span className="min-w-0 max-w-36 truncate">{label}</span>
      <span className="opacity-60">{connection}</span>
    </span>
  )
}
