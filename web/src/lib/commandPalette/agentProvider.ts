import type { AgentInfo } from "../agentWire"
import { agentKindLabel } from "../agentKind"
import { glanceLabels, glanceSection, glanceUrgency, stageLabel, type GlanceSection } from "../agentStage"
import { tokenizeQuery } from "./highlight"
import type { PaletteMatch, PaletteProvider, PaletteResult, PaletteSection } from "./types"

// Optional backend fields that may be surfaced on AgentInfo in future builds
// (model, worker instance) without changing the search engine.
type AgentWithOptionalMeta = AgentInfo & {
  model?: string
  worker?: string
  worker_instance?: string
}

export type AgentStatusKey = GlanceSection | "error"

export function agentDisplayKey(agent: Pick<AgentInfo, "reeve" | "card_task_id" | "task_id">): string {
  if (agent.reeve) return "Reeve"
  return agent.card_task_id || agent.task_id
}

export function agentStatusKey(agent: Pick<AgentInfo, "glance" | "activity" | "status">): AgentStatusKey {
  if (agent.activity === "error") return "error"
  return glanceSection(agent)
}

export function agentStatusLabel(statusKey: AgentStatusKey): string {
  return statusKey === "error" ? "Error" : glanceLabels[statusKey]
}

interface SearchField {
  key: string
  label: string
  value: string
  display?: string
  weight: number
  inline: boolean
}

function searchableFields(agent: AgentWithOptionalMeta): SearchField[] {
  const toolLabel = agentKindLabel(agent.agent_kind)
  const stage = stageLabel(agent.stage)
  const statusLabel = agentStatusLabel(agentStatusKey(agent))
  const worker = agent.worker_instance || agent.worker || ""
  const key = agentDisplayKey(agent)

  return [
    { key: "key", label: "Task", value: key, weight: 100, inline: true },
    { key: "title", label: "Title", value: agent.task_title || "", weight: 80, inline: true },
    { key: "tool", label: "Tool", value: `${toolLabel} ${agent.agent_kind}`, display: toolLabel, weight: 72, inline: true },
    { key: "repo", label: "Repo", value: agent.clone?.repo || "", weight: 65, inline: true },
    { key: "slot", label: "Slot", value: agent.slot || "", weight: 62, inline: false },
    { key: "task_id", label: "Task ID", value: agent.task_id !== key ? agent.task_id : "", weight: 60, inline: false },
    { key: "stage", label: "Stage", value: `${stage} ${agent.stage_reason || ""}`.trim(), display: stage, weight: 58, inline: true },
    { key: "status", label: "Status", value: `${statusLabel} ${agent.activity} ${agent.status}`.trim(), display: statusLabel, weight: 55, inline: true },
    { key: "branch", label: "Branch", value: agent.clone?.branch || "", weight: 60, inline: false },
    { key: "run_card", label: "For card", value: agent.run_card ? `${agent.run_card.key} ${agent.run_card.title}` : "", weight: 60, inline: false },
    { key: "model", label: "Model", value: agent.model || "", weight: 56, inline: false },
    { key: "workflow", label: "Workflow run", value: agent.workflow_run_id || "", weight: 56, inline: false },
    { key: "worker", label: "Worker", value: worker, weight: 54, inline: false },
    { key: "engram", label: "Engram", value: agent.engram || "", weight: 52, inline: false },
    { key: "working_dir", label: "Folder", value: agent.working_dir || "", weight: 50, inline: false },
    { key: "account", label: "Account", value: agent.account_label || agent.account || "", weight: 46, inline: false },
    { key: "group", label: "Group", value: agent.group || "", weight: 46, inline: false },
    { key: "role", label: "Role", value: agent.role || "", weight: 46, inline: false },
    { key: "execution_id", label: "Execution", value: agent.execution_id || "", weight: 42, inline: false },
    { key: "tmux_session", label: "tmux session", value: agent.tmux_session || "", weight: 40, inline: false },
    { key: "command", label: "Command", value: agent.command || "", weight: 38, inline: false },
  ]
}

function toResult(agent: AgentInfo, score: number, matches: PaletteMatch[], onOpen: (agent: AgentInfo) => void): PaletteResult {
  return {
    id: agent.task_id,
    providerId: "agents",
    score,
    agent,
    matches,
    primaryAction: {
      id: "open-agent",
      label: "Open agent",
      run: () => onOpen(agent),
    },
  }
}

export function createAgentProvider({ onOpen }: { onOpen: (agent: AgentInfo) => void }): PaletteProvider {
  return {
    id: "agents",
    label: "Agents",
    search(query, { agents, recentIds }): PaletteSection[] {
      const running = agents.filter((agent) => agent.status === "running")
      const tokens = tokenizeQuery(query)

      if (tokens.length === 0) {
        const recentOrder = new Map(recentIds.map((id, idx) => [id, idx]))
        const recent = running
          .filter((agent) => recentOrder.has(agent.task_id))
          .sort((a, b) => (recentOrder.get(a.task_id) ?? 0) - (recentOrder.get(b.task_id) ?? 0))
          .map((agent, idx) => toResult(agent, 100 - idx, [], onOpen))

        const rest = running
          .filter((agent) => !recentOrder.has(agent.task_id))
          .sort((a, b) => {
            if (Boolean(a.reeve) !== Boolean(b.reeve)) return a.reeve ? 1 : -1
            return glanceUrgency(b) - glanceUrgency(a)
          })
          .map((agent) => toResult(agent, 50 + glanceUrgency(agent), [], onOpen))

        const sections: PaletteSection[] = []
        if (recent.length > 0) sections.push({ id: "recent", label: "Recent", items: recent })
        if (rest.length > 0) sections.push({ id: "active", label: "Needs you & active", items: rest })
        return sections
      }

      const recentRank = new Map(recentIds.map((id, idx) => [id, recentIds.length - idx]))
      const hits: PaletteResult[] = []

      for (const agent of running) {
        const fields = searchableFields(agent as AgentWithOptionalMeta)
        let totalScore = 0
        let allMatched = true
        const secondaryMatches = new Map<string, PaletteMatch>()

        for (const token of tokens) {
          let bestTokenScore = 0
          let matchedInline = false
          let bestSecondary: { key: string; match: PaletteMatch; score: number } | null = null

          for (const field of fields) {
            if (!field.value) continue
            const lower = field.value.toLowerCase()
            const pos = lower.indexOf(token)
            if (pos === -1) continue

            let score = field.weight
            if (lower === token) score += 50
            else if (pos === 0) score += 25
            else if (/[\s/_-]/.test(lower[pos - 1])) score += 15

            if (score > bestTokenScore) bestTokenScore = score
            if (field.inline) {
              matchedInline = true
            } else if (!bestSecondary || score > bestSecondary.score) {
              bestSecondary = {
                key: field.key,
                match: { field: field.key, label: field.label, value: field.display || field.value },
                score,
              }
            }
          }

          if (bestTokenScore === 0) {
            allMatched = false
            break
          }
          if (!matchedInline && bestSecondary && !secondaryMatches.has(bestSecondary.key)) {
            secondaryMatches.set(bestSecondary.key, bestSecondary.match)
          }
          totalScore += bestTokenScore
        }

        if (allMatched) {
          totalScore += glanceUrgency(agent) * 3 + (recentRank.get(agent.task_id) ?? 0) * 2
          hits.push(toResult(agent, totalScore, Array.from(secondaryMatches.values()).slice(0, 2), onOpen))
        }
      }

      hits.sort((a, b) => b.score - a.score)
      return hits.length > 0 ? [{ id: "agents", label: "Agents", items: hits }] : []
    },
  }
}
