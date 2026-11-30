import { useCallback, useState, type ReactNode } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import { AgentInfoDialog } from "../AgentInfoDialog"
import { RenameAgentDialog } from "../RenameAgentDialog"

// The dialogs that name one agent: renaming it, and what Legato knows about
// it. Render dialogs once.
export function useAgentDialogs(agents: AgentInfo[], onRenamed: () => void): {
  rename: (agent: AgentInfo) => void
  info: (agent: AgentInfo) => void
  dialogs: ReactNode
} {
  const [renaming, setRenaming] = useState<{ taskId: string; title: string } | null>(null)
  // The agent as it was when its info was opened, shown should it leave the
  // list.
  const [infoAgent, setInfoAgent] = useState<AgentInfo | null>(null)
  const rename = useCallback((agent: AgentInfo) => setRenaming({ taskId: agent.task_id, title: agent.task_title || "" }), [])
  const info = useCallback((agent: AgentInfo) => setInfoAgent(agent), [])

  const dialogs = (
    <>
      {infoAgent && (
        <AgentInfoDialog
          agent={agents.find((a) => a.task_id === infoAgent.task_id) ?? infoAgent}
          onClose={() => setInfoAgent(null)}
        />
      )}
      {renaming && (
        <RenameAgentDialog
          taskId={renaming.taskId}
          title={renaming.title}
          onRenamed={onRenamed}
          onClose={() => setRenaming(null)}
        />
      )}
    </>
  )
  return { rename, info, dialogs }
}
