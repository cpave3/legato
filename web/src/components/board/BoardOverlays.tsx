import { useServer } from "../../hooks/useServer"
import { useSettings } from "../../hooks/useSettings"
import { useToast } from "../../hooks/useToast"
import { useVoiceEnabled } from "../../hooks/useVoiceEnabled"
import type { ImportedTask } from "../../lib/board"
import type { Workspace } from "../../lib/board-types"
import type { RepositoryPreset } from "../RepositoryPresetSelect"
import { WorkflowTriggerInputModal } from "../WorkflowTriggerInputModal"
import { ArchiveDoneModal } from "./ArchiveDoneModal"
import { ArchivedTasksModal } from "./ArchivedTasksModal"
import { noOverlay, overlayCard, type Overlay } from "./boardOverlay"
import { CancelSwarmModal } from "./CancelSwarmModal"
import { CreateTaskModal } from "./CreateTaskModal"
import { DeleteTaskModal } from "./DeleteTaskModal"
import { EditDescriptionModal } from "./EditDescriptionModal"
import { EditTitleModal } from "./EditTitleModal"
import { HandOffModal } from "./HandOffModal"
import { HelpModal } from "./HelpModal"
import { ImportRemoteModal } from "./ImportRemoteModal"
import { LinkPRModal } from "./LinkPRModal"
import { MoveTaskModal } from "./MoveTaskModal"
import { OpenURLPicker } from "./OpenURLPicker"
import { SearchModal } from "./SearchModal"
import { WorktreeModal } from "./WorktreeModal"
import type { BoardChanges } from "./useBoardChanges"
import type { TaskDetail } from "./useTaskDetail"

// importedMessage says where an imported ticket's task landed.
function importedMessage(task: ImportedTask): string {
  if (!task.status) return `Imported ${task.id}`
  return `Imported ${task.id} to ${task.status}${task.workspace_name ? ` · ${task.workspace_name}` : ""}`
}

interface BoardOverlaysProps {
  overlay: Overlay
  setOverlay: (overlay: Overlay) => void
  board: {
    columnNames: string[]
    // The column a new task starts in.
    newTaskColumn: string
    workspaces: Workspace[]
    workspaceFilter: string
    // A new card's workspace: the selected project, null for
    // Unassigned, or the configured default when All is shown.
    defaultWorkspaceId: number | null
    doneCount: number
    refresh: () => Promise<void>
  }
  changes: BoardChanges
  detail: TaskDetail
  // The cursor goes with a card that was handed off.
  follow: (cardId: string) => void
  // Goes to a card found by searching.
  onFound: (cardId: string) => void
}

// The board's dialogs. Each is mounted while closed, as they reset themselves
// when they open, but for those that act on what they were opened with.
export function BoardOverlays(props: BoardOverlaysProps) {
  const { overlay, setOverlay, board, changes, detail, onFound } = props
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const settings = useSettings()
  const voiceEnabled = useVoiceEnabled(baseUrl)
  const close = () => setOverlay(noOverlay)
  const { columnNames, workspaces, refresh } = board

  return (
    <>
      <CreateTaskModal
        open={overlay.kind === "create"}
        columns={columnNames}
        currentColumn={board.newTaskColumn}
        workspaces={workspaces}
        baseUrl={baseUrl}
        voiceEnabled={voiceEnabled}
        defaultWorkspaceId={board.defaultWorkspaceId}
        onClose={close}
        onSubmit={changes.create}
        loading={changes.pending === "create"}
      />
      <CardChangeModals {...props} onClose={close} />
      <ArchiveDoneModal
        open={overlay.kind === "archive"}
        count={board.doneCount}
        onClose={close}
        onConfirm={changes.archive}
        loading={changes.pending === "archive"}
      />
      <ArchivedTasksModal open={overlay.kind === "archived"} onClose={close} onRestored={() => { refresh(); addToast("Task restored", "success") }} />
      <SearchModal open={overlay.kind === "search"} onClose={close} onSelect={(card) => { close(); onFound(card.id) }} />
      <ImportRemoteModal
        open={overlay.kind === "import"}
        workspaces={workspaces}
        view={board.workspaceFilter}
        defaultWorkspaceId={settings.data?.default_import_workspace_id ?? null}
        columns={columnNames}
        onClose={close}
        onImported={(task) => {
          close()
          refresh()
          addToast(importedMessage(task), "success")
        }}
      />
      <EditDescriptionModal
        open={overlay.kind === "editDescription"}
        currentDescription={detail.card?.local_description_md || ""}
        providerBacked={Boolean(detail.card?.provider)}
        baseUrl={baseUrl}
        voiceEnabled={voiceEnabled}
        onClose={close}
        onSave={changes.saveDescription}
        loading={changes.pending === "description"}
      />
      <HelpModal open={overlay.kind === "help"} onClose={close} />
      <OpenURLModal overlay={overlay} onClose={close} />
      <RepositoryOverlays {...props} onClose={close} />
    </>
  )
}

// The dialogs that change the task they name.
function CardChangeModals({ overlay, board, changes, detail, onClose }: BoardOverlaysProps & { onClose: () => void }) {
  const { addToast } = useToast()
  const moving = overlayCard(overlay, "move")
  const deleting = overlayCard(overlay, "delete")
  const renaming = overlayCard(overlay, "editTitle")
  const linking = overlayCard(overlay, "linkPR")
  const cancelling = overlayCard(overlay, "cancelSwarm")
  return (
    <>
      <MoveTaskModal
        open={moving !== null}
        taskId={moving?.id ?? ""}
        taskTitle={moving?.title ?? ""}
        columns={board.columnNames}
        currentColumn={moving?.status ?? ""}
        workspaces={board.workspaces}
        currentWorkspaceId={moving ? moving.workspace_id : null}
        onClose={onClose}
        onMoveColumn={changes.move}
        onMoveWorkspace={changes.moveWorkspace}
        loading={changes.pending === "move"}
      />
      <DeleteTaskModal
        open={deleting !== null}
        taskId={deleting?.id ?? ""}
        taskTitle={deleting?.title ?? ""}
        isRemote={Boolean(deleting?.provider)}
        onClose={onClose}
        onConfirm={changes.remove}
        loading={changes.pending === "delete"}
      />
      <EditTitleModal
        open={renaming !== null}
        currentTitle={renaming?.title ?? ""}
        onClose={onClose}
        onSave={changes.saveTitle}
        loading={changes.pending === "title"}
      />
      <LinkPRModal
        open={linking !== null}
        taskId={linking?.id ?? ""}
        onClose={onClose}
        onLinked={() => {
          onClose()
          board.refresh()
          addToast("Pull request linked", "success")
          void detail.reread("PR linked, but task details could not be refreshed")
        }}
      />
      <CancelSwarmModal
        taskId={cancelling?.id ?? ""}
        taskTitle={cancelling?.title ?? ""}
        isOpen={cancelling !== null}
        onClose={onClose}
        onConfirm={() => {
          onClose()
          detail.close()
          board.refresh()
          addToast("Swarm cancelled", "success")
        }}
      />
    </>
  )
}

function OpenURLModal({ overlay, onClose }: { overlay: Overlay; onClose: () => void }) {
  const choice = overlay.kind === "openURL" ? overlay : { providerURL: "", provider: "", prURL: "" }
  return (
    <OpenURLPicker
      open={overlay.kind === "openURL"}
      providerURL={choice.providerURL}
      provider={choice.provider}
      prURL={choice.prURL}
      onSelect={(url) => {
        window.open(url, "_blank")
        onClose()
      }}
      onClose={onClose}
    />
  )
}

// The dialogs that start work in a repository.
function RepositoryOverlays({ overlay, setOverlay, board, detail, follow, onClose }: BoardOverlaysProps & { onClose: () => void }) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const settings = useSettings()
  const repositories = (settings.data?.repositories ?? []) as RepositoryPreset[]
  const { card } = detail
  return (
    <>
      <WorktreeModal
        open={overlay.kind === "worktree"}
        taskId={card?.id ?? ""}
        defaultPrimaryDir={settings.data?.working_dir ?? ""}
        repositories={repositories}
        onClose={onClose}
        onCreated={async () => {
          onClose()
          await board.refresh()
          if (card) await detail.open(card.id)
          addToast("Worktree created", "success")
        }}
      />
      {overlay.kind === "workflowInput" && (
        <WorkflowTriggerInputModal
          baseUrl={baseUrl}
          request={overlay.request}
          repositories={repositories}
          onClose={onClose}
          onStarted={(next) => {
            if (next.status === "waiting_confirmation") {
              setOverlay({ kind: "workflowInput", request: next })
              return
            }
            onClose()
            addToast("Workflow started", "success")
          }}
        />
      )}
      {overlay.kind === "handoff" && (
        <HandOffModal
          baseUrl={baseUrl}
          open
          card={overlay.card}
          repositories={repositories}
          onClose={onClose}
          onHandedOff={(away) => {
            follow(overlay.card.id)
            addToast(`Handed ${overlay.card.title} off to ${away.worker}`, "success")
            void board.refresh()
          }}
        />
      )}
    </>
  )
}
