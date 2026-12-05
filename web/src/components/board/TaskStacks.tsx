import { useState } from "react"
import { Check, Copy, Download, GitBranch } from "lucide-react"
import { useServer } from "../../hooks/useServer"
import { apiFetch } from "../../lib/api"
import { Button } from "../ui/Button"
import { Chip, type ChipTone } from "../ui/Chip"
import { branchDepths, taskStackDocumentPath, type TaskStack, type TaskStackBranch } from "../../lib/task-stacks"

// Each branch's state as a chip: its tone and its word.
const stateChip: Record<TaskStackBranch["state"], { tone: ChipTone; label: string }> = {
  pushed: { tone: "live", label: "Pushed" },
  unpushed: { tone: "needs", label: "Not pushed" },
  missing: { tone: "error", label: "Missing" },
  invalid: { tone: "error", label: "Invalid" },
}

/** The stacks of branches a task's agents built with Staccato, each with
 * the document st graph import takes once every branch is pushed. */
export function TaskStacks({ taskId, stacks }: { taskId: string; stacks: TaskStack[] }) {
  if (stacks.length === 0) return <p className="py-4 text-center text-sm text-lw-text-2">No stacks</p>
  return (
    <div className="space-y-3">
      {stacks.map((stack) => (
        <StackCard key={stack.clone_id} taskId={taskId} stack={stack} />
      ))}
    </div>
  )
}

function StackCard({ taskId, stack }: { taskId: string; stack: TaskStack }) {
  return (
    <article className="rounded-lg border border-lw-line bg-lw-ground p-3">
      <header className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span className="text-sm font-medium text-lw-text">{stack.repo}</span>
        <span className="text-xs text-lw-text-2">on {stack.root || "?"}</span>
        <span className="text-xs text-lw-text-2">read {new Date(stack.read_at).toLocaleString()}</span>
        {!stack.live && <Chip>Clone removed</Chip>}
      </header>
      {stack.problem ? (
        <p className="mt-2 text-xs text-lw-error">{stack.problem}</p>
      ) : (
        <ul aria-label={`Stack in ${stack.repo}`} className="mt-2 space-y-1">
          {branchDepths(stack).map(({ branch, depth }) => (
            <li
              key={branch.name}
              aria-level={depth}
              className="flex min-h-7 items-center gap-2 text-xs"
              style={{ paddingLeft: `${(depth - 1) * 16}px` }}
            >
              <GitBranch size={13} className="shrink-0 text-lw-text-2" aria-hidden />
              <span className="truncate font-lw-mono text-lw-text">{branch.name}</span>
              <Chip tone={stateChip[branch.state]?.tone ?? "neutral"}>{stateChip[branch.state]?.label ?? branch.state}</Chip>
              {branch.problem && <span className="text-lw-text-2">{branch.problem}</span>}
            </li>
          ))}
        </ul>
      )}
      {stack.importable && stack.document_name ? (
        <TakeHome taskId={taskId} stack={stack} name={stack.document_name} />
      ) : (
        stack.reason && !stack.problem && <p className="mt-2 text-xs text-lw-needs">Not ready to take home: {stack.reason}</p>
      )}
    </article>
  )
}

function TakeHome({ taskId, stack, name }: { taskId: string; stack: TaskStack; name: string }) {
  const { baseUrl } = useServer()
  const [copied, setCopied] = useState(false)
  const command = `st graph import ~/Downloads/${name}`
  const download = async () => {
    const response = await apiFetch(baseUrl, taskStackDocumentPath(taskId, stack.clone_id))
    const url = URL.createObjectURL(await response.blob())
    const anchor = document.createElement("a")
    anchor.href = url
    anchor.download = name
    anchor.click()
    URL.revokeObjectURL(url)
  }
  const copy = async () => {
    await navigator.clipboard?.writeText(command)
    setCopied(true)
    setTimeout(() => setCopied(false), 1500)
  }
  return (
    <div className="mt-3 space-y-2">
      <Button variant="outline" size="sm" onClick={() => void download()}>
        <Download size={14} aria-hidden />
        Download stack
      </Button>
      <p className="text-xs text-lw-text-2">Then, in your checkout of {stack.repo}:</p>
      <div className="flex items-center gap-2 rounded-md bg-lw-surface px-2 py-1">
        <code className="min-w-0 flex-1 truncate font-lw-mono text-xs text-lw-text">{command}</code>
        <button onClick={copy} aria-label="Copy the import command" className="flex min-h-8 min-w-8 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">
          {copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
        </button>
      </div>
    </div>
  )
}
