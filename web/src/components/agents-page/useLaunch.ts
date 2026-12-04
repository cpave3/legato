import { useCallback, useState } from "react"

// The dialogs that start agents: one agent, or a swarm, which starts out on
// the swarm in view. Starting a swarm is offered only while swarms are on.
export function useLaunch(swarmParentId: string | null, swarmEnabled: boolean) {
  const [spawnOpen, setSpawnOpen] = useState(false)
  const [swarmOpen, setSwarmOpen] = useState(false)
  const [preselect, setPreselect] = useState<string | undefined>(undefined)

  const spawn = useCallback(() => setSpawnOpen(true), [])
  const openSwarm = useCallback(() => {
    setPreselect(swarmParentId ?? undefined)
    setSwarmOpen(true)
  }, [swarmParentId])

  return {
    spawnOpen,
    swarmOpen,
    preselect,
    spawn,
    startSwarm: swarmEnabled ? openSwarm : undefined,
    closeSpawn: () => setSpawnOpen(false),
    closeSwarm: () => setSwarmOpen(false),
  }
}

export type Launch = ReturnType<typeof useLaunch>
