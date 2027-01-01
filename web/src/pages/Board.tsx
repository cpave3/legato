import { useState, useEffect, useCallback, useMemo, useRef } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../hooks/useServer"
import { useBoard } from "../hooks/useBoard"
import { createWorkspace, fetchCard, type CreatedWorkspace } from "../lib/board"
import type { BoardCard, BoardColumn, BoardWorker, CardDetail, Workspace } from "../lib/board-types"
import { BoardGrid } from "../components/board/BoardGrid"
import { BoardHeader, MobileBoardHeader } from "../components/board/BoardHeader"
import { BoardOverlays } from "../components/board/BoardOverlays"
import { CreateWorkspaceModal } from "../components/board/CreateWorkspaceModal"
import { noOverlay, type Overlay } from "../components/board/boardOverlay"
import { CardMenus } from "../components/board/CardMenus"
import { MobileBoardList } from "../components/board/MobileBoardList"
import { TaskAgentAction } from "../components/board/TaskAgentAction"
import { TaskDetails } from "../components/board/TaskDetails"
import { BoardTaskPanel } from "../components/board/BoardTaskPanel"
import { useAwayTasks } from "../components/board/useAwayTasks"
import { useBoardChanges } from "../components/board/useBoardChanges"
import { useBoardCursor } from "../components/board/useBoardCursor"
import { useBoardKeys } from "../components/board/useBoardKeys"
import { useCardMenu } from "../components/board/useCardMenu"
import { useProviderSync } from "../components/board/useProviderSync"
import { useShowEmpty } from "../components/board/useShowEmpty"
import { useTaskDetail } from "../components/board/useTaskDetail"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { useSettings } from "../hooks/useSettings"
import { AlertCircle, Columns3, Plus, SquareKanban } from "lucide-react"
import { Button } from "../components/ui/Button"
import { EmptyState } from "../components/ui/EmptyState"
import { LoadingState } from "../components/ui/LoadingState"
import { AwayRowActions } from "../components/board/AwayActions"
import { withAwayLane } from "../lib/away"
import { AskReeve } from "../components/AskReeve"
import { reeveBrief } from "../lib/reeve"

const noWorkers: BoardWorker[] = []

function boardKeys(showEmpty: boolean, canStartAgent: boolean): [string, string][] {
  return [
    ["h/l", "column"],
    ["j/k", "card"],
    ["↵", "open"],
    ...(canStartAgent ? [["s", "start agent"] as [string, string]] : []),
    ["f", "find cards"],
    ["/", "palette"],
    ["z", showEmpty ? "fold empty columns" : "show empty columns"],
    ["?", "keys"],
  ]
}

function filterColumns(columns: BoardColumn[], query: string): BoardColumn[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return columns
  return columns.map((column) => ({
    ...column,
    cards: column.cards.filter((card) => card.title.toLowerCase().includes(needle) || card.id.toLowerCase().includes(needle)),
  }))
}

// What the screen reader is told of the cursor.
function cursorLabel(card: BoardCard | null, column: BoardColumn | undefined): string {
  if (!column) return ""
  return card ? `${card.title}, ${column.name}` : `${column.name}, no cards`
}

// How many tasks the Done column holds, which archiving takes.
function countDone(columns: BoardColumn[]): number {
  return columns.find((column) => !column.away && column.name.toLowerCase() === "done")?.cards.length ?? 0
}

// The workspace filter after this one.
function nextFilter(current: string, workspaces: Workspace[]): string {
  const filters = ["all", "unassigned", ...workspaces.map((workspace) => String(workspace.id))]
  return filters[(filters.indexOf(current) + 1) % filters.length] || "all"
}

// Whether the panel about the selected card was closed, and what it reads of
// the card. A newly selected card shows the panel again.
function useSelectedTask(cardId: string | null) {
  const { baseUrl } = useServer()
  const [hidden, setHidden] = useState(false)
  const [read, setRead] = useState<CardDetail | null>(null)

  useEffect(() => {
    setHidden(false)
  }, [cardId])

  useEffect(() => {
    if (!cardId) return
    let current = true
    fetchCard(baseUrl, cardId)
      .then((card) => { if (current) setRead(card) })
      .catch(() => { if (current) setRead(null) })
    return () => { current = false }
  }, [baseUrl, cardId])

  return { hidden, setHidden, read }
}

// What is in place of the columns: the board being read, or failing to be, or
// having nothing to show.
function BoardNotice({ loading, error, hasColumns, hasCards, onRetry, onOpen }: {
  loading: boolean
  error: string | null
  hasColumns: boolean
  hasCards: boolean
  onRetry: () => void
  onOpen: (overlay: Overlay) => void
}) {
  if (hasColumns) return hasCards ? null : <NoTasks onOpen={onOpen} />
  return (
    <>
      {loading && <LoadingState label="Loading the board…" />}
      {error && (
        <div role="alert" className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
          <p className="m-0 max-w-[65ch] text-sm text-lw-error">{error}</p>
          <Button variant="outline" onClick={onRetry}>Retry</Button>
        </div>
      )}
      {!loading && !error && <EmptyState icon={Columns3} title="No columns" fact="The board has no columns to show." />}
    </>
  )
}

// A board with columns and no cards. Import stays in the header.
function NoTasks({ onOpen }: { onOpen: (overlay: Overlay) => void }) {
  return (
    <section aria-label="No cards yet" className="h-full">
      <EmptyState
        icon={SquareKanban}
        title="No cards yet"
        fact="Make a card and start an agent on it, or import one from your ticket tracker."
        action={<Button variant="outline" onClick={() => onOpen({ kind: "create" })}><Plus size={16} aria-hidden="true" />New card</Button>}
      />
    </section>
  )
}

function SyncFailure({ failure, onDismiss }: { failure: string; onDismiss: () => void }) {
  return (
    <div data-testid="sync-failure" role="status" className="flex flex-wrap items-center gap-2 border-b border-lw-error/40 bg-lw-error-soft px-4 py-2 text-sm text-lw-error sm:px-6">
      <AlertCircle size={16} aria-hidden="true" className="shrink-0" />
      <span className="min-w-0 flex-1">{failure}</span>
      <AskReeve brief={reeveBrief({ what: "a provider sync that failed", error: failure })} />
      <Button variant="ghost" size="sm" onClick={onDismiss} className="max-md:min-h-11">Dismiss</Button>
    </div>
  )
}

// The selected card's agent, on a board with no room for its panel. read is
// the card as it was last read, which may be another's.
function SelectedCardAgent({ card, read }: { card: BoardCard; read: CardDetail | null }) {
  const own = read?.id === card.id ? read : null
  return (
    <>
      <span className="min-w-0 flex-1 truncate">Agent for {card.title}</span>
      <TaskAgentAction
        key={card.id}
        taskId={card.id}
        worktreePath={own?.worktree?.path}
        rememberedWorkingDir={own?.code_context?.working_dir}
        resumableAgentKinds={own?.resumable_agent_kinds}
      />
    </>
  )
}

export function BoardPage() {
  const { baseUrl } = useServer()
  const [workspaceFilter, setWorkspaceFilter] = useState<string>("all")
  const [creatingWorkspace, setCreatingWorkspace] = useState(false)
  const { columns: serverColumns, workspaces, workers = noWorkers, loading, error, refresh } = useBoard(workspaceFilter)
  // Away tasks leave their columns for the Away lane at the board's end,
  // which is there once a worker is paired.
  const boardColumns = useMemo(() => withAwayLane(serverColumns, workers), [serverColumns, workers])
  const canHandOff = workers.length > 0
  const [query, setQuery] = useState("")
  const [showEmpty, setShowEmpty] = useShowEmpty()
  // The columns as the board shows them: every card, or those the filter
  // matches. The cursor moves over these.
  const columns = useMemo(() => filterColumns(boardColumns, query), [boardColumns, query])
  const { cursor, highlightedId } = useBoardCursor(columns, showEmpty, loading)
  const { card: currentCard, column: activeColumn, goTo } = cursor
  const [overlay, setOverlay] = useState<Overlay>(noOverlay)
  const detail = useTaskDetail()
  const { open: openDetail } = detail
  const cardMenu = useCardMenu(boardColumns)
  const providerSync = useProviderSync(refresh)
  const settings = useSettings()
  const worktreesEnabled = Boolean(settings.data?.worktrees_enabled)
  // From this width the selected card is described beside the board; below
  // it a click opens the card's details, as there is no room for both.
  const wide = useMediaQuery("(min-width: 1280px)")
  // Below md the board is MobileBoardList, which shows one column at a time.
  const phone = !useMediaQuery("(min-width: 768px)")
  const [mobileColumn, setMobileColumn] = useState<string | null>(null)
  const boardRef = useRef<HTMLDivElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)

  const columnNames = columns.filter((c) => !c.away).map((c) => c.name)
  const allCards = useMemo(() => boardColumns.flatMap((c) => c.cards), [boardColumns])
  const shownCards = columns.flatMap((c) => c.cards)
  const doneCount = countDone(boardColumns)
  const away = useAwayTasks(allCards)
  const { refuse: refuseAway } = away
  const { hidden: panelHidden, setHidden: setPanelHidden, read: panelDetail } = useSelectedTask(currentCard?.id ?? null)
  const panelCard = wide && !panelHidden ? currentCard : null
  // The card whose agent the board itself can start.
  const startable = currentCard && !currentCard.away ? currentCard : null

  // Focus board on mount
  useEffect(() => {
    boardRef.current?.focus()
  }, [])

  const nextWorkspace = useCallback(() => setWorkspaceFilter(nextFilter(workspaceFilter, workspaces)), [workspaceFilter, workspaces])
  const toggleEmpty = useCallback(() => setShowEmpty((value) => !value), [setShowEmpty])
  useBoardKeys(useMemo(
    () => ({ cursor, overlay, setOverlay, detail, refuseAway, doneCount, nextWorkspace, toggleEmpty, panelRef }),
    [cursor, overlay, detail, refuseAway, doneCount, nextWorkspace, toggleEmpty],
  ))

  const changes = useBoardChanges({ cards: allCards, workspaces, refresh, follow: cursor.follow, overlay, setOverlay, detail, away })

  const handleCardClick = useCallback((col: number, row: number) => {
    goTo({ col, row })
    setPanelHidden(false)
    const card = columns[col]?.cards[row]
    if (card && !wide) openDetail(card.id)
  }, [columns, goTo, openDetail, setPanelHidden, wide])

  const handleCardDoubleClick = useCallback((col: number, row: number) => {
    const card = columns[col]?.cards[row]
    if (card) openDetail(card.id)
  }, [columns, openDetail])

  // A card dropped on the Away lane or its rail opens the Hand off form for
  // it; nothing is handed off until the form is sent. A task already away
  // stays where it is; the form itself says when an agent runs it here.
  const handleDragHandOff = (cardId: string) => {
    const card = allCards.find((candidate) => candidate.id === cardId)
    if (!card || card.away || !canHandOff) return
    setOverlay({ kind: "handoff", card })
  }

  // A card found by searching, which the filter may hide or the archive hold.
  const handleFound = (cardId: string) => {
    const col = columns.findIndex((column) => column.cards.some((card) => card.id === cardId))
    if (col >= 0) goTo({ col, row: columns[col].cards.findIndex((card) => card.id === cardId) })
    openDetail(cardId)
  }

  const handleQuery = (value: string) => {
    setQuery(value)
    cursor.toTop()
  }
  const handleWorkspace = (value: string) => {
    setWorkspaceFilter(value)
    goTo({ col: 0, row: 0 })
  }

  const queryClient = useQueryClient()
  // A workspace just created (or an existing one chosen after a
  // duplicate) is shown at once: switching the filter fetches its
  // empty board and the workspaces list that holds it, so the create
  // and move controls offer it without a reload.
  const handleWorkspaceCreated = (workspace: CreatedWorkspace) => {
    setCreatingWorkspace(false)
    // The board cache is staleTime: Infinity, so every cached
    // workspace view (All included) must be read again, or the
    // picker and Move stay without the new workspace.
    void queryClient.invalidateQueries({ queryKey: [baseUrl, "board"] })
    setWorkspaceFilter(String(workspace.id))
    goTo({ col: 0, row: 0 })
  }

  // A new card's workspace: the project the board shows, over a
  // conflicting global default; Unassigned is an explicit null;
  // All falls back to the configured default. A manual choice in
  // the dialog still wins.
  const filterWorkspaceId = /^\d+$/.test(workspaceFilter) ? Number(workspaceFilter) : null
  const newTaskWorkspaceId =
    workspaceFilter === "unassigned"
      ? null
      : filterWorkspaceId !== null && workspaces.some((workspace) => workspace.id === filterWorkspaceId)
        ? filterWorkspaceId
        : settings.data?.default_workspace_id ?? null

  const showWorkspace = workspaceFilter === "all"
  const header = { count: shownCards.length, query, onQuery: handleQuery, workspaces, workspace: workspaceFilter, onWorkspace: handleWorkspace, onNewWorkspace: () => setCreatingWorkspace(true), onOpen: setOverlay }

  return (
    <div
      ref={boardRef}
      className="flex h-full flex-col overflow-hidden bg-lw-ground font-lw text-[13px] leading-5 text-lw-text outline-none"
      tabIndex={0}
    >
      <div role="status" aria-label="Board cursor" aria-live="polite" aria-atomic="true" className="sr-only">
        {cursorLabel(currentCard, activeColumn)}
      </div>
      <MobileBoardHeader {...header} />
      <BoardHeader {...header} syncing={providerSync.syncing} onSync={providerSync.sync} />

      {providerSync.failure && <SyncFailure failure={providerSync.failure} onDismiss={providerSync.dismissFailure} />}

      <div className="flex min-h-0 flex-1">
        <div className="min-w-0 flex-1 overflow-hidden">
          <BoardNotice
            loading={loading}
            error={error}
            hasColumns={columns.length > 0}
            hasCards={allCards.length > 0}
            onRetry={() => void refresh()}
            onOpen={setOverlay}
          />
          {columns.length > 0 && allCards.length > 0 && (
            <>
              <div className="hidden h-full md:block">
                <BoardGrid
                  columns={columns}
                  cursorCol={cursor.col}
                  cursorRow={cursor.row}
                  showWorkspace={showWorkspace}
                  showEmpty={showEmpty}
                  onToggleEmpty={toggleEmpty}
                  highlightedTaskId={highlightedId}
                  onCardClick={handleCardClick}
                  onCardDoubleClick={handleCardDoubleClick}
                  onCardContextMenu={cardMenu.open}
                  onCardMove={changes.drop}
                  onCardHandOff={handleDragHandOff}
                  workers={workers}
                  baseUrl={baseUrl}
                  onAwayNotice={away.notice}
                />
              </div>
              <div className="h-full md:hidden">
                <MobileBoardList columns={columns} showWorkspace={showWorkspace} highlightedTaskId={highlightedId} onCardClick={handleCardClick} onCardContextMenu={cardMenu.open} onColumnShown={setMobileColumn} workers={workers} baseUrl={baseUrl} onAwayNotice={away.notice} />
              </div>
            </>
          )}
        </div>
        {panelCard && (
          <div ref={panelRef} className="contents">
          <BoardTaskPanel
            card={panelCard}
            column={activeColumn?.name ?? panelCard.status}
            detail={panelDetail}
            onClose={() => setPanelHidden(true)}
            onOpenDetails={() => void openDetail(panelCard.id)}
            onMove={() => setOverlay({ kind: "move", card: panelCard })}
            onOpenURL={(url) => window.open(url, "_blank")}
            onHandOff={canHandOff ? () => setOverlay({ kind: "handoff", card: panelCard }) : undefined}
            awayActions={panelCard.away && <AwayRowActions baseUrl={baseUrl} card={panelCard} onNotice={away.notice} />}
          />
          </div>
        )}
      </div>

      {!panelCard && startable && (
        <div ref={panelRef} className="flex shrink-0 flex-wrap items-center gap-2 border-t border-lw-line px-4 py-2">
          <SelectedCardAgent card={startable} read={panelDetail} />
        </div>
      )}
      <footer data-testid="board-keys" className="hidden gap-4 border-t border-lw-line px-6 py-1.5 text-xs text-lw-text-2 md:flex">
        {boardKeys(showEmpty, startable !== null).map(([key, label]) => (
          <span key={key}><kbd className="font-lw-mono text-lw-text">{key}</kbd> {label}</span>
        ))}
      </footer>

      <CardMenus
        state={cardMenu}
        canHandOff={canHandOff}
        onOpenDetail={(cardId) => void openDetail(cardId)}
        setOverlay={setOverlay}
        onAwayNotice={away.notice}
      />

      <BoardOverlays
        overlay={overlay}
        setOverlay={setOverlay}
        board={{
          columnNames,
          newTaskColumn: (phone && mobileColumn) || activeColumn?.name || (columnNames[0] ?? ""),
          workspaces,
          workspaceFilter,
          defaultWorkspaceId: newTaskWorkspaceId,
          doneCount,
          refresh,
        }}
        changes={changes}
        detail={detail}
        follow={cursor.follow}
        onFound={handleFound}
      />

      <CreateWorkspaceModal
        open={creatingWorkspace}
        onClose={() => setCreatingWorkspace(false)}
        onCreate={(input) => createWorkspace(baseUrl, input)}
        onCreated={handleWorkspaceCreated}
      />

      {detail.card && (
        <TaskDetails
          card={detail.card}
          detail={detail}
          away={away.awayOf(detail.card.id)}
          suspended={overlay.kind !== "none"}
          worktreesEnabled={worktreesEnabled}
          setOverlay={setOverlay}
          refresh={refresh}
        />
      )}
    </div>
  )
}
