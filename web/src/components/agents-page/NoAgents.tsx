import { InterruptedAgents } from "../InterruptedAgents"
import { PreparingAgents } from "../PreparingAgents"
import { SessionHistoryLink } from "../SessionHistoryLink"
import { UsageStrip } from "../UsageStrip"

// The page with no agent running. onStartSwarm is absent where there are no
// swarms.
export function NoAgents({ mobile, onSpawn, onStartSwarm }: { mobile: boolean; onSpawn: () => void; onStartSwarm?: () => void }) {
  return (
    <>
      <InterruptedAgents className="w-full max-w-sm" />
      <PreparingAgents className="w-full max-w-sm" />
      <p className="text-lw-text-2">No active agents</p>
      {mobile ? <UsageStrip compact /> : <UsageStrip className="w-full max-w-sm" />}
      <SessionHistoryLink />
      <button
        onClick={onSpawn}
        className="rounded bg-lw-accent px-4 py-2 text-sm font-medium text-[var(--theme-canvas,#fff)] transition-colors hover:bg-indigo-500"
      >
        Start an agent
      </button>
      {onStartSwarm && <button
        onClick={onStartSwarm}
        className="rounded border border-indigo-900 bg-lw-selected px-4 py-2 text-sm font-medium text-lw-link transition-colors hover:bg-lw-selected"
      >
        Start Swarm
      </button>}
    </>
  )
}
