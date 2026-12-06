import { useEffect, useId, useMemo, useRef, useState } from "react"
import { Check, ChevronDown } from "lucide-react"
import { useBoard } from "../hooks/useBoard"
import { useServer } from "../hooks/useServer"
import { fetchArchivedTasks } from "../lib/board"
import { completedWord, offeredTasks, taskGroups, taskText, type SelectableTask } from "../lib/taskChoices"
import { cn } from "../lib/utils"
import { fieldFocus } from "./ui/fieldFocus"

// loadArchived loads the archived tasks, telling them (or why they could
// not be loaded) only while the ask is current.
function loadArchived(baseUrl: string, isCurrent: () => boolean, onTasks: (tasks: SelectableTask[]) => void, onError: (message: string) => void) {
  fetchArchivedTasks(baseUrl)
    .then(tasks => { if (isCurrent()) onTasks(tasks.map(task => ({ ...task, archived: true }))) })
    .catch(error => { if (isCurrent()) onError(error instanceof Error ? error.message : String(error)) })
}

// useArchivedTasks loads the archived tasks while they are asked for, and
// why they could not be loaded.
function useArchivedTasks(baseUrl: string, showCompleted: boolean) {
  const [archived, setArchived] = useState<SelectableTask[]>([])
  const [archiveError, setArchiveError] = useState("")
  useEffect(() => {
    setArchived([])
    setArchiveError("")
    if (!showCompleted) return
    let current = true
    loadArchived(baseUrl, () => current, setArchived, setArchiveError)
    return () => { current = false }
  }, [baseUrl, showCompleted])
  return { archived, archiveError }
}

type ListAction = { kind: "close" } | { kind: "move"; delta: number } | { kind: "choose" } | null

// listAction is what a key does in the list: Escape closes it, the arrows
// move the active option, and Enter or Space chooses it, if there is one.
function listAction(key: string, hasActive: boolean): ListAction {
  if (key === "Escape") return { kind: "close" }
  if (key === "ArrowDown" || key === "ArrowUp") return { kind: "move", delta: key === "ArrowDown" ? 1 : -1 }
  return (key === "Enter" || key === " ") && hasActive ? { kind: "choose" } : null
}

// stepIndex is the active option moved by delta, kept within the list.
const stepIndex = (current: number, delta: number, count: number) => Math.max(0, Math.min(current + delta, count - 1))

type OptionProps = { task: SelectableTask; optionId: string; chosen: boolean; active: boolean; onActive: () => void; onChoose: () => void }

function TaskOption({ task, optionId, chosen, active, onActive, onChoose }: OptionProps) {
  const word = completedWord(task)
  return <div id={optionId} role="option" aria-selected={chosen} onMouseEnter={onActive} onClick={onChoose} className={cn("flex min-h-11 w-full cursor-pointer items-center gap-2 rounded-md px-2 py-2 text-left", active ? "bg-lw-raised" : "hover:bg-lw-raised")}>
    <span className="min-w-0 flex-1"><span className="block truncate text-sm text-lw-text">{task.id} · {task.title}</span>{word && <span className="text-xs text-lw-text-2">{word}</span>}</span>{chosen && <Check aria-hidden="true" className="shrink-0 text-lw-accent-text" size={16}/>}
  </div>
}

type PopupProps = {
  label: string
  listboxID: string
  listboxRef: React.RefObject<HTMLDivElement | null>
  groups: ReturnType<typeof taskGroups>
  orderedTasks: SelectableTask[]
  value: string
  activeIndex: number
  onActive: (index: number) => void
  onChoose: (task: SelectableTask) => void
  showCompleted: boolean
  // Absent where only open tasks may be chosen.
  onShowCompleted?: (show: boolean) => void
  archiveError: string
  onKeyDown: (event: React.KeyboardEvent<HTMLDivElement>) => void
  onClose: () => void
}

// TaskPopup is the open list: done and archived tasks on request, the
// tasks by workspace, and why archived tasks could not be loaded.
function TaskPopup({ label, listboxID, listboxRef, groups, orderedTasks, value, activeIndex, onActive, onChoose, showCompleted, onShowCompleted, archiveError, onKeyDown, onClose }: PopupProps) {
  const activeTask = orderedTasks[activeIndex]
  return <div className="absolute z-20 mt-1 w-full overflow-hidden rounded-lg border border-lw-line-strong bg-lw-surface shadow-[var(--shadow-lw-overlay)]" onKeyDown={event => { if (event.key === "Escape") onClose() }}>
    {onShowCompleted && <label className="flex min-h-11 items-center gap-3 border-b border-lw-line px-3 text-xs text-lw-text-2"><input type="checkbox" checked={showCompleted} onChange={event => onShowCompleted(event.target.checked)} className="size-4 accent-lw-accent"/>Show done and archived cards</label>}
    <div ref={listboxRef} id={listboxID} role="listbox" aria-label={label} aria-activedescendant={activeTask ? `${listboxID}-${activeTask.id}` : undefined} tabIndex={0} onKeyDown={onKeyDown} className={cn("max-h-72 overflow-y-auto p-1 outline-none", fieldFocus)}>
      {groups.map(([workspace, workspaceTasks]) => <div key={workspace} role="group" aria-label={workspace}>
        <div className="sticky top-0 bg-lw-surface px-2 py-1.5 text-xs font-medium text-lw-text-2">{workspace}</div>
        {workspaceTasks.map(task => {
          const index = orderedTasks.findIndex(item => item.id === task.id)
          return <TaskOption key={`${task.archived ? "archived" : "active"}-${task.id}`} task={task} optionId={`${listboxID}-${task.id}`} chosen={task.id === value} active={index === activeIndex} onActive={() => onActive(index)} onChoose={() => onChoose(task)} />
        })}
      </div>)}
      {groups.length === 0 && <p className="px-3 py-6 text-center text-sm text-lw-text-2">No matching cards</p>}
    </div>
    {archiveError && <p role="alert" className="border-t border-lw-line px-3 py-2 text-xs text-lw-error">Could not load archived cards: {archiveError}</p>}
  </div>
}

// openOnly leaves out done and archived tasks.
export function WorkflowTaskInput({ label, required, value, onChange, openOnly }: { label: string; required?: boolean; value: string; onChange: (value: string) => void; openOnly?: boolean }) {
  const board = useBoard()
  const { baseUrl } = useServer()
  const listboxID = useId()
  const triggerRef = useRef<HTMLButtonElement>(null)
  const listboxRef = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [showCompleted, setShowCompleted] = useState(false)
  const [activeIndex, setActiveIndex] = useState(0)
  const { archived, archiveError } = useArchivedTasks(baseUrl, showCompleted)
  const active = useMemo(() => board.columns.flatMap(column => column.cards), [board.columns])

  const tasks = useMemo(() => offeredTasks(active, archived, showCompleted), [showCompleted, active, archived])
  const groups = useMemo(() => taskGroups(tasks), [tasks])
  const orderedTasks = useMemo(() => groups.flatMap(([, workspaceTasks]) => workspaceTasks), [groups])
  const selected = [...active, ...archived].find(task => task.id === value)
  const activeTask = orderedTasks[activeIndex]

  useEffect(() => {
    if (!open) return
    setActiveIndex(Math.max(0, orderedTasks.findIndex(task => task.id === value)))
    requestAnimationFrame(() => listboxRef.current?.focus())
  }, [open, orderedTasks, value])

  function close() {
    setOpen(false)
    requestAnimationFrame(() => triggerRef.current?.focus())
  }

  function choose(task: SelectableTask) {
    onChange(task.id)
    close()
  }

  function handleListboxKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    const action = listAction(event.key, Boolean(activeTask))
    if (!action) return
    event.preventDefault()
    if (action.kind === "close") close()
    else if (action.kind === "move") setActiveIndex(current => stepIndex(current, action.delta, orderedTasks.length))
    else choose(activeTask!)
  }

  const shown = selected ? taskText(selected) : "Select a card"
  return <div className="relative mt-1">
    <button ref={triggerRef} type="button" role="combobox" aria-label={`${label}: ${shown}`} aria-haspopup="listbox" aria-expanded={open} aria-controls={listboxID} aria-required={required} onClick={() => setOpen(current => !current)} onKeyDown={event => { if (event.key === "ArrowDown") { event.preventDefault(); setOpen(true) } }} className={cn("flex min-h-11 w-full items-center justify-between gap-3 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-left text-sm", fieldFocus)}>
      <span className={selected ? "min-w-0 truncate text-lw-text" : "text-lw-text-2"}>{shown}</span><ChevronDown aria-hidden="true" className="shrink-0 text-lw-text-2" size={16}/>
    </button>
    {open && <TaskPopup label={label} listboxID={listboxID} listboxRef={listboxRef} groups={groups} orderedTasks={orderedTasks} value={value} activeIndex={activeIndex} onActive={setActiveIndex} onChoose={choose}
      showCompleted={showCompleted} onShowCompleted={openOnly ? undefined : setShowCompleted} archiveError={archiveError} onKeyDown={handleListboxKeyDown} onClose={close} />}
  </div>
}
