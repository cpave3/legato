import { memo } from "react"
import type { SubagentNode } from "../lib/agentGlance"
import type { NativeToolItem as ToolCallItem } from "../lib/nativeAgentSync"
import { subagentCallView, subagentCounts, subagentNoActivity, subagentStatusClass } from "../lib/subagentCard"
import { useKeptState } from "./feedContext"
import { SubagentShells } from "./tiles/SubagentParts"
import { Chip } from "./ui/Chip"
import { DisclosureIcon } from "./ui/DisclosureIcon"
import { subagentLive, type SubagentLive } from "./tiles/subagentTiles"

// SubagentCard is a subagent's call in the conversation. While Legato lists
// the subagent among the agent's background jobs it is live, whatever the
// conversation says: waiting on its shells once its own turn has ended.
export const SubagentCard = memo(function SubagentCard({ tool, nodes }: { tool: ToolCallItem; nodes: SubagentNode[] }) {
  const [expanded, setExpanded] = useKeptState(`${tool.key}:open`, true)
  const view = subagentCallView(tool)
  const live = subagentLive(tool, nodes)

  return (
    <div data-testid={`subagent-card-${tool.key}`} className="mx-4 my-2 overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
      <button aria-expanded={expanded} className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={() => setExpanded(!expanded)}>
        <Chip>subagent</Chip>
        <span className="truncate text-sm font-medium text-lw-text">{view.purpose}</span>
        <span className={`ml-auto text-xs ${subagentStatusClass(live.status)}`}>{live.label}</span>
        <DisclosureIcon open={expanded} />
      </button>
      {expanded && <SubagentDetails tool={tool} view={view} live={live} />}
    </div>
  )
})

// The opened card: how the subagent was started, what it has done, and its
// shells.
function SubagentDetails({ tool, view, live }: { tool: ToolCallItem; view: ReturnType<typeof subagentCallView>; live: SubagentLive }) {
  const { status, node } = live
  const activities = tool.subagent?.activities
  const counts = subagentCounts(view.steps, view.toolCalls)
  return (
    <div className="border-t border-lw-line px-3 py-2">
      <div className="mb-2 flex flex-wrap gap-1.5">
        <Chip>Agent <span className="font-lw-mono font-normal text-lw-text">{view.agent}</span></Chip>
        <Chip>Model <span className="font-lw-mono font-normal text-lw-text">{view.model}</span></Chip>
        <Chip>Mode <span className="font-lw-mono font-normal text-lw-text">{view.mode}</span></Chip>
      </div>
      {view.prompt && <div className="mb-2 whitespace-pre-wrap rounded-md bg-lw-ground px-2 py-1.5 text-xs text-lw-text">{view.prompt}</div>}
      {tool.error && <div className="text-xs text-lw-error">{tool.error}</div>}
      {activities?.length ? (
        <div className="space-y-1 border-l border-lw-line pl-3">
          {activities.map((activity) => <div key={activity.key} className="text-xs text-lw-text">{activity.text}</div>)}
        </div>
      ) : (
        <div className="text-xs text-lw-text-2">
          {subagentNoActivity(status)}
        </div>
      )}
      {node && node.shells.length > 0 && <SubagentShells shells={node.shells} />}
      {counts && (
        <div className="mt-2 text-xs text-lw-text-2">
          {counts}
        </div>
      )}
    </div>
  )
}
