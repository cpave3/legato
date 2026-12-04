import { SpawnEphemeralModal } from "../SpawnEphemeralModal"
import { StartSwarmModal } from "../StartSwarmModal"
import type { Launch } from "./useLaunch"

export function SpawnDialog({ launch, onSpawned }: { launch: Launch; onSpawned: () => void }) {
  return <SpawnEphemeralModal open={launch.spawnOpen} onClose={launch.closeSpawn} onSpawned={onSpawned} />
}

// onStarted hears of a swarm started on the swarm that was in view.
export function StartSwarmDialog({ launch, onStarted }: { launch: Launch; onStarted?: (parentId: string) => void }) {
  const { preselect } = launch
  return (
    <StartSwarmModal
      open={launch.swarmOpen}
      onClose={launch.closeSwarm}
      preSelectedParentId={preselect}
      onStarted={onStarted && (() => {
        if (preselect) onStarted(preselect)
      })}
    />
  )
}
