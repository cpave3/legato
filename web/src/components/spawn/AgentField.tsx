import { RotateCw } from "lucide-react"
import { useRef, type KeyboardEvent } from "react"
import { accountPlaceholder } from "../../lib/spawnAgent"
import { cn } from "../../lib/utils"
import { AgentToolMark, DefaultAgentMark } from "../agent-tool-mark/AgentToolMark"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { fieldLabel, focusRing } from "./styles"
import type { AgentChoice } from "./useAgentChoice"

// The tool cells sit three to a row; the arrow keys move along and down it.
const columns = 3
const arrowSteps: Record<string, number> = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: columns, ArrowUp: -columns }

// A cell's mark: the usage profile's icon for Default, else the tool's own.
function OptionMark({ value }: { value: string }) {
  const size = "size-5 sm:size-4"
  return value === "" ? <DefaultAgentMark className={size} /> : <AgentToolMark kind={value} className={size} />
}

// The agent tool: the usage profile's default, each tool with its mark, and
// a shell, as a grid of three columns in one well. On a phone the mark sits
// above the name. One tab stop; the arrow keys move the choice. While the
// tools load, quiet cells keep the grid's shape; a failed read says so.
export function AgentField({ agent }: { agent: AgentChoice }) {
  const group = useRef<HTMLDivElement>(null)
  const { options, loading } = agent
  const chosen = Math.max(0, options.findIndex((option) => option.value === agent.agentKind))
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = arrowSteps[event.key]
    if (!step) return
    event.preventDefault()
    const next = (chosen + step + options.length) % options.length
    agent.pickAgent(options[next].value)
    group.current?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus()
  }
  const cell = "flex h-14 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] min-w-0 flex-col items-center justify-center gap-1 rounded-sm px-1 text-sm transition-colors sm:h-8 sm:flex-row sm:justify-start sm:gap-2 sm:px-2.5 sm:text-[13px]"
  const radios = options.map((option, index) => {
    const checked = index === chosen
    return (
      <button
        key={option.value}
        type="button"
        role="radio"
        aria-checked={checked}
        tabIndex={checked ? 0 : -1}
        title={option.value === "" ? "Default: the tool the repository's usage profile names" : option.label}
        onClick={() => agent.pickAgent(option.value)}
        className={cn(cell, checked
          ? "bg-lw-selected font-medium text-lw-text shadow-[var(--shadow-lw-control)]"
          : "text-lw-text-2 hover:bg-lw-raised/60 hover:text-lw-text")}
      >
        <OptionMark value={option.value} />
        <span className="max-w-full truncate">{option.label}</span>
        {/* The space keeps "Default usage profile" one name for a reader. */}
        {option.note && <>{" "}<span className="ml-auto hidden shrink-0 text-xs font-normal text-lw-faint sm:inline">{option.note}</span></>}
      </button>
    )
  })
  // Default first and Shell last, with four quiet cells between them.
  const cells = loading
    ? [radios[0], ...[0, 1, 2, 3].map((n) => (
      // lw-loading waits a moment before it shows, so a quick read never flashes them.
      <span key={`placeholder-${n}`} data-placeholder aria-hidden="true" className={cn(cell, "lw-loading pointer-events-none")}>
        <span className="size-5 shrink-0 rounded-sm bg-lw-idle-soft sm:size-4" />
        <span className="h-2.5 w-14 rounded-sm bg-lw-idle-soft sm:w-16" />
      </span>
    )), radios[radios.length - 1]]
    : radios
  return (
    <div className="flex flex-col gap-1.5">
      <span className={fieldLabel}>Agent</span>
      <div
        ref={group}
        role="radiogroup"
        aria-label="Agent"
        aria-busy={loading}
        onKeyDown={move}
        className="grid grid-cols-3 gap-0.5 rounded-md border border-lw-line-strong bg-lw-ground p-0.5"
      >
        {cells}
      </div>
      {agent.loadError && (
        <div className="flex flex-col items-start gap-2">
          <InlineNotice variant="error" className="w-full text-[13px] sm:text-xs">
            Could not load the agent tools: {agent.loadError}. Default and Shell still start.
          </InlineNotice>
          <Button variant="outline" size="sm" onClick={agent.retry}>
            <RotateCw aria-hidden="true" className="size-3.5" />
            Retry
          </Button>
        </div>
      )}
    </div>
  )
}

// Claude Code's account. A resumed session keeps the account it was saved
// with, so the list waits until a new session is asked for.
export function AccountField({ agent }: { agent: AgentChoice }) {
  const { resuming } = agent
  return (
    <label className="flex flex-col gap-1.5">
      <span className={fieldLabel}>Account</span>
      <select aria-label="Account" value={agent.account} onChange={(event) => agent.setAccount(event.target.value)} disabled={resuming}
        className={`h-11 w-full min-w-0 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-base text-lw-text sm:h-9 sm:text-sm ${focusRing}`}>
        <option value="">{accountPlaceholder(resuming)}</option>
        <option value="default">Default account</option>
        {agent.adapters?.accounts?.map((item) => <option key={item.name} value={item.name}>{item.label || item.name}</option>)}
      </select>
    </label>
  )
}
