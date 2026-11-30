import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { apiFetch } from "../../lib/api"
import type { AwayOn, CardDetail } from "../../lib/board-types"
import { moveDetail, openTaskURL, type Overlay } from "./boardOverlay"
import { DetailPanel } from "./DetailPanel"
import type { TaskDetail } from "./useTaskDetail"

// The details of the open task, over the board. The dialogs it opens go over
// it; suspended is while one is open.
export function TaskDetails({ card, detail, away, suspended, worktreesEnabled, setOverlay, refresh }: {
  card: CardDetail
  detail: TaskDetail
  away: AwayOn | undefined
  suspended: boolean
  worktreesEnabled: boolean
  setOverlay: (overlay: Overlay) => void
  refresh: () => Promise<void>
}) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const task = { id: card.id, title: card.title }

  // Asks GitHub about the task's pull requests again.
  const readPRs = async (route: string, done: string) => {
    const response = await apiFetch(baseUrl, `/api/tasks/${encodeURIComponent(card.id)}/${route}`, { method: "POST" })
    if (!response.ok) {
      addToast(await response.text(), "error")
      return
    }
    await refresh()
    await detail.open(card.id)
    addToast(done, "success")
  }

  return (
    <DetailPanel
      suspended={suspended}
      card={card}
      away={away}
      onClose={detail.close}
      onEditTitle={() => { if (!card.provider) setOverlay({ kind: "editTitle", card: task }) }}
      onEditDescription={() => setOverlay({ kind: "editDescription", card: task })}
      onMove={() => setOverlay(moveDetail(card))}
      onDelete={() => setOverlay({ kind: "delete", card: task })}
      onLinkPR={() => setOverlay({ kind: "linkPR", card: task })}
      onRefreshPR={() => readPRs("refresh-pr", "PR refreshed")}
      onRediscoverPR={() => readPRs("rediscover-pr", "PR rediscovered")}
      onCopyDescription={() => { void detail.copyDescription(true) }}
      onCopyFull={() => { void detail.copyFull(true) }}
      onOpenURL={() => openTaskURL(card, setOverlay)}
      onCancelSwarm={() => setOverlay({ kind: "cancelSwarm", card: task })}
      worktreesEnabled={worktreesEnabled}
      onCreateWorktree={() => setOverlay({ kind: "worktree" })}
    />
  )
}
