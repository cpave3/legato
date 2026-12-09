import type { ReactNode } from "react"
import { agentKindLabel } from "../../lib/agentKind"
import { AgentToolMark, DefaultAgentMark } from "../agent-tool-mark/AgentToolMark"

// A step's agent: Default, then each tool by its label beside its mark.
export function StepAgentChoice({ name, agents, value, onPick }: { name: string; agents: string[]; value: string; onPick: (agent: string) => void }) {
  return (
    <div role="radiogroup" aria-label={name} className="inline-flex flex-wrap self-start rounded-md border border-lw-line p-0.5">
      <StepAgentOption agent="" label="Default" mark={<DefaultAgentMark />} checked={value === ""} onPick={onPick} />
      {agents.map(agent => <StepAgentOption key={agent} agent={agent} label={agentKindLabel(agent)} mark={<AgentToolMark kind={agent} />} checked={value === agent} onPick={onPick} />)}
    </div>
  )
}

function StepAgentOption({ agent, label, mark, checked, onPick }: { agent: string; label: string; mark: ReactNode; checked: boolean; onPick: (agent: string) => void }) {
  return (
    <button type="button" role="radio" aria-checked={checked} onClick={() => onPick(agent)}
      className={`inline-flex min-h-8 items-center gap-1.5 rounded px-2.5 text-xs ${checked ? "bg-lw-raised text-lw-text" : "text-lw-text-2"}`}>
      {mark}{label}
    </button>
  )
}
