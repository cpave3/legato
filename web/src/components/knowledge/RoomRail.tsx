import { Bot, Link2Off, Play, Plus, Users } from "lucide-react"
import { useEffect, useState } from "react"
import { Link } from "react-router-dom"
import { NativeAgentPanel } from "../NativeAgentPanel"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { fetchPairableAgents, pairKnowledgeRoom, resumeRoomAgent, startRoomAgent, unpairKnowledgeRoom, type KnowledgeRoom, type KnowledgeRoomState, type RoomAgentChoice } from "../../lib/knowledgeRooms"

interface RoomRailProps {
  baseUrl: string
  room: KnowledgeRoom
  state: KnowledgeRoomState
}

// RoomRail is a room's side: the conversation of the agent the room is
// paired with, which is that agent's own conversation (the same as on its
// page), or the ways to pair one: a running agent, a new one, or the one
// that ended, resumed.
export function RoomRail({ baseUrl, room, state }: RoomRailProps) {
  const [picking, setPicking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  const act = async (what: string, run: () => Promise<unknown>) => {
    setBusy(true)
    setError("")
    try {
      await run()
      setPicking(false)
    } catch (err) {
      setError(`Could not ${what}: ${(err as Error).message}`)
    } finally {
      setBusy(false)
    }
  }
  const pair = (taskId: string) => act("pair the agent", () => pairKnowledgeRoom(baseUrl, room.id, taskId))
  const start = () => act("start an agent", async () => {
    const taskId = await startRoomAgent(baseUrl, `Refine ${room.title}`)
    await pairKnowledgeRoom(baseUrl, room.id, taskId)
  })

  const actions = <div className="flex flex-wrap gap-2">
    <Button variant="outline" size="sm" onClick={() => setPicking(p => !p)} aria-expanded={picking} disabled={busy}><Users size={14} aria-hidden="true" />Pair with…</Button>
    <Button variant="outline" size="sm" onClick={() => void start()} disabled={busy}><Plus size={14} aria-hidden="true" />Start an agent</Button>
  </div>

  return <aside aria-label="The room's agent" className="flex h-full min-h-0 flex-col bg-lw-surface">
    <div className="flex flex-wrap items-center gap-2 border-b border-lw-line px-4 py-2">
      <Bot size={16} aria-hidden="true" className="text-lw-text-2" />
      {state.paired_task
        ? <Link to={`/agents?task=${encodeURIComponent(state.paired_task)}`} className="min-w-0 flex-1 truncate text-sm font-medium text-lw-text hover:text-lw-link">{state.paired_title || state.paired_task}</Link>
        : <span className="flex-1 text-sm text-lw-text-2">No agent</span>}
      {state.paired_task && <>
        <Button variant="ghost" size="sm" onClick={() => setPicking(p => !p)} aria-expanded={picking} disabled={busy}>Pair with…</Button>
        <Button variant="ghost" size="icon-sm" aria-label="Unpair the agent" title="Unpair the agent" onClick={() => void act("unpair the agent", () => unpairKnowledgeRoom(baseUrl, room.id))} disabled={busy}><Link2Off size={14} aria-hidden="true" /></Button>
      </>}
    </div>
    {error && <InlineNotice variant="error" className="m-3">{error}</InlineNotice>}
    {picking && <AgentPicker baseUrl={baseUrl} current={state.paired_task} onPick={id => void pair(id)} onStart={() => void start()} busy={busy} />}
    {!picking && state.paired_task && state.paired_running &&
      <div className="min-h-0 flex-1">
        <NativeAgentPanel key={state.paired_task} agentId={state.paired_task} agentKind={state.paired_kind} title={state.paired_title} />
      </div>}
    {!picking && state.paired_task && !state.paired_running &&
      <div className="flex flex-col gap-3 p-4 text-sm">
        <p className="m-0 text-lw-text-2">The agent paired with this room has ended. Your edits are kept; start it again to go on with it, or pair another.</p>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" onClick={() => void act("resume the agent", async () => { await resumeRoomAgent(baseUrl, state.paired_task!); await pairKnowledgeRoom(baseUrl, room.id, state.paired_task!) })} disabled={busy}><Play size={14} aria-hidden="true" />Resume</Button>
        </div>
        {actions}
      </div>}
    {!picking && !state.paired_task &&
      <div className="flex flex-col gap-3 p-4 text-sm">
        <p className="m-0 text-lw-text-2">Pair an agent with this room to work on the page together: it edits as you watch, and you talk to it here.</p>
        {actions}
      </div>}
  </aside>
}

// AgentPicker lists the running agents to pair the room with.
function AgentPicker({ baseUrl, current, onPick, onStart, busy }: { baseUrl: string; current?: string; onPick: (taskId: string) => void; onStart: () => void; busy: boolean }) {
  const [agents, setAgents] = useState<RoomAgentChoice[] | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let live = true
    fetchPairableAgents(baseUrl)
      .then(list => { if (live) setAgents(list) })
      .catch((err: Error) => { if (live) setError(err.message) })
    return () => { live = false }
  }, [baseUrl])
  return <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto p-3">
    <p className="m-0 text-xs font-medium text-lw-text-2">Pair with a running agent</p>
    {error && <InlineNotice variant="error">Could not list the agents: {error}</InlineNotice>}
    {!agents && !error && <p className="m-0 text-xs text-lw-text-2">Loading the agents…</p>}
    {agents && agents.length === 0 && <p className="m-0 text-xs text-lw-text-2">No agent is running.</p>}
    {agents && agents.length > 0 && <ul className="m-0 flex list-none flex-col gap-1 p-0">
      {agents.map(agent => <li key={agent.task_id}>
        <button type="button" disabled={busy || agent.task_id === current} onClick={() => onPick(agent.task_id)}
          className="flex min-h-11 w-full flex-col items-start rounded-md border border-lw-line px-3 py-2 text-left hover:bg-lw-raised disabled:opacity-60">
          <span className="text-sm text-lw-text">{agent.title || agent.task_id}</span>
          <span className="text-xs text-lw-text-2"><span className="font-lw-mono">{agent.task_id}</span>{agent.activity && <> · {agent.activity}</>}{agent.task_id === current && " · paired now"}</span>
        </button>
      </li>)}
    </ul>}
    <Button variant="outline" size="sm" onClick={onStart} disabled={busy} className="self-start"><Plus size={14} aria-hidden="true" />Start an agent</Button>
  </div>
}
