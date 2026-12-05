import { Bot, Plus } from "lucide-react"
import { InterruptedAgents } from "../InterruptedAgents"
import { PreparingAgents } from "../PreparingAgents"
import { SessionHistoryLink } from "../SessionHistoryLink"
import { UsageStrip } from "../UsageStrip"
import { PageHeader } from "../shell/PageHeader"
import { Button } from "../ui/Button"
import { EmptyState } from "../ui/EmptyState"

// The page with no agent running: the page's header, the agents being
// prepared or interrupted, and the empty state with Start an agent.
// onStartSwarm is absent where there are no swarms.
export function NoAgents({ mobile, onSpawn, onStartSwarm }: { mobile: boolean; onSpawn: () => void; onStartSwarm?: () => void }) {
  return (
    <div className="flex min-h-0 w-full flex-1 flex-col">
      <PageHeader
        title="Agents"
        actions={<>
          <SessionHistoryLink className="min-h-9 text-sm" />
          {onStartSwarm && <Button variant="outline" size="sm" onClick={onStartSwarm}>Start swarm</Button>}
        </>}
      />
      <div className="flex min-h-0 flex-1 flex-col items-center gap-4 overflow-y-auto p-4">
        <InterruptedAgents className="w-full max-w-sm" />
        <PreparingAgents className="w-full max-w-sm" />
        <EmptyState
          icon={Bot}
          title="No agents running"
          action={<Button onClick={onSpawn}><Plus size={16} aria-hidden="true" />Start an agent</Button>}
        />
        {mobile ? <UsageStrip compact /> : <UsageStrip className="w-full max-w-sm" />}
      </div>
    </div>
  )
}
