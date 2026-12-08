import { Check, Circle, CircleStop, Crown, Diamond, MessageSquare, TriangleAlert, type LucideIcon } from "lucide-react"
import type { AgentInfo } from "../../lib/agentWire"
import { agentKindLabel, agentKindTone } from "../../lib/agentKind"
import { formatAgentTime, stateSeconds } from "../../lib/agentList"
import { glanceLabels, glanceSection, stageLabel, type GlanceSection } from "../../lib/agentStage"
import type { PaletteResult } from "../../lib/commandPalette/types"
import { cn } from "../../lib/utils"
import { StageTrack } from "../StageTrack"
import { HighlightedText } from "./HighlightedText"

type StatusKey = GlanceSection | "error"

const statusMeta: Record<StatusKey, { label: string; icon: LucideIcon; tone: string }> = {
  "needs-you": { label: glanceLabels["needs-you"], icon: Diamond, tone: "bg-lw-needs-soft text-lw-needs" },
  "your-turn": { label: glanceLabels["your-turn"], icon: MessageSquare, tone: "bg-lw-needs-soft text-lw-needs" },
  working: { label: glanceLabels.working, icon: Circle, tone: "bg-lw-live-soft text-lw-live" },
  finished: { label: glanceLabels.finished, icon: Check, tone: "bg-lw-done-soft text-lw-done" },
  error: { label: "Error", icon: TriangleAlert, tone: "bg-lw-error-soft text-lw-error" },
  ended: { label: glanceLabels.ended, icon: CircleStop, tone: "bg-lw-idle-soft text-lw-text-2" },
}

function statusKeyOf(agent: AgentInfo): StatusKey {
  if (agent.activity === "error") return "error"
  return glanceSection(agent)
}

function displayKey(agent: AgentInfo): string {
  if (agent.reeve) return "Reeve"
  return agent.card_task_id || agent.task_id
}

interface AgentResultRowProps {
  result: PaletteResult
  optionId: string
  selected: boolean
  tokens: string[]
  onHover: () => void
  onSelect: () => void
}

export function AgentResultRow({ result, optionId, selected, tokens, onHover, onSelect }: AgentResultRowProps) {
  const agent = result.agent
  if (!agent) return null

  const key = displayKey(agent)
  const title = agent.task_title || agent.command || agent.task_id
  const toolLabel = agentKindLabel(agent.agent_kind)
  const stage = stageLabel(agent.stage)
  const status = statusMeta[statusKeyOf(agent)]
  const StatusIcon = status.icon
  const repo = agent.clone?.repo || ""
  const time = formatAgentTime(stateSeconds(agent))
  const slot = agent.slot && agent.slot !== "main" ? agent.slot : ""
  const worker = (agent as AgentInfo & { worker_instance?: string; worker?: string }).worker_instance
    || (agent as AgentInfo & { worker?: string }).worker
    || ""

  return (
    <div
      id={optionId}
      role="option"
      aria-selected={selected}
      onMouseMove={onHover}
      onClick={onSelect}
      className={cn(
        "flex min-h-14 cursor-pointer flex-col gap-1 rounded-lg border px-2.5 py-2 transition-colors md:min-h-0",
        selected
          ? "border-lw-accent/50 bg-lw-selected text-lw-text"
          : "border-transparent text-lw-text hover:bg-lw-raised",
      )}
    >
      {/* Top line: on desktop key + slot + title + tool + status; on phone key + slot + tool */}
      <div className="flex min-w-0 items-center gap-2">
        {agent.reeve && (
          <Crown size={12} aria-hidden="true" className="shrink-0 text-[var(--theme-keyword,#a78bfa)]" />
        )}
        <span className="shrink-0 font-lw-mono text-xs font-medium text-lw-text-2">
          <HighlightedText text={key} tokens={tokens} />
        </span>
        {slot && (
          <span className="inline-flex shrink-0 items-center rounded-sm border border-lw-line bg-lw-raised px-1.5 py-0.5 text-xs font-medium leading-4 text-lw-text-2">
            <HighlightedText text={slot} tokens={tokens} />
          </span>
        )}
        <span className="hidden min-w-0 flex-1 truncate text-sm font-medium text-lw-text md:inline">
          <HighlightedText text={title} tokens={tokens} />
        </span>
        <div className="ml-auto flex shrink-0 items-center gap-1.5">
          <span
            className={cn(
              "inline-flex shrink-0 items-center rounded-sm border px-1.5 py-0.5 text-xs font-medium leading-4",
              agentKindTone(agent.agent_kind),
            )}
          >
            <span>
              <HighlightedText text={toolLabel} tokens={tokens} />
            </span>
          </span>
          <span
            className={cn(
              "hidden shrink-0 items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs font-medium leading-4 md:inline-flex",
              status.tone,
            )}
          >
            <StatusIcon size={12} aria-hidden="true" className="shrink-0" />
            <span>
              <HighlightedText text={status.label} tokens={tokens} />
            </span>
          </span>
        </div>
      </div>

      {/* Phone-only full-width title line */}
      <div className="truncate text-sm font-medium text-lw-text md:hidden">
        <HighlightedText text={title} tokens={tokens} />
      </div>

      {/* Second line: status (phone), repo, stage, worker, time */}
      <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-lw-text-2">
        <span
          className={cn(
            "inline-flex shrink-0 items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs font-medium leading-4 md:hidden",
            status.tone,
          )}
        >
          <StatusIcon size={12} aria-hidden="true" className="shrink-0" />
          <span>
            <HighlightedText text={status.label} tokens={tokens} />
          </span>
        </span>
        {repo && (
          <span className="max-w-52 truncate font-lw-mono text-xs text-lw-text-2">
            <HighlightedText text={repo} tokens={tokens} />
          </span>
        )}
        {stage && (
          <span className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap">
            <StageTrack stage={agent.stage} size="sm" label="" />
            <span>
              <HighlightedText text={stage} tokens={tokens} />
            </span>
          </span>
        )}
        {worker && (
          <span className="font-lw-mono text-xs text-lw-text-2">
            <HighlightedText text={worker} tokens={tokens} />
          </span>
        )}
        {time && <span className="ml-auto shrink-0 tabular-nums">{time}</span>}
      </div>

      {/* Secondary field match evidence pills (branch, folder, slot, workflow run, model, engram, etc.) */}
      {result.matches.length > 0 && (
        <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
          {result.matches.map((match) => (
            <span
              key={match.field}
              className="inline-flex max-w-full items-center gap-1.5 rounded-sm border border-lw-line bg-lw-ground px-1.5 py-0.5 text-xs text-lw-text-2"
            >
              <span className="shrink-0">{match.label}</span>
              <span className="truncate font-lw-mono text-lw-text">
                <HighlightedText text={match.value} tokens={tokens} />
              </span>
            </span>
          ))}
        </div>
      )}
    </div>
  )
}
