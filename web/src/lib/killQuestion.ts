// What is asked before an agent is killed: a conductor's agent ends its swarm.
export function killQuestion(role?: string): { title: string; message: string; confirmLabel: string; destructive: boolean } {
  const swarm = role === "conductor"
  return {
    title: swarm ? "Cancel swarm" : "Kill agent",
    message: swarm ? "Cancel this swarm? This kills the conductor and all workers." : "Kill this agent session?",
    confirmLabel: swarm ? "Cancel swarm" : "Kill agent",
    destructive: true,
  }
}
