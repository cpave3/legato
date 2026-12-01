import { Link, useNavigate } from "react-router-dom"
import { AlertTriangle, Bell, Check, CheckCircle, ChevronRight, CircleHelp, ExternalLink, Info, ListChecks, type LucideIcon } from "lucide-react"
import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useAttention } from "../hooks/useAttention"
import { useServer } from "../hooks/useServer"
import { useSettings } from "../hooks/useSettings"
import { SetupChecklistButton } from "../components/SetupChip"
import { executeAttentionAction, dismissAttentionItem, type AttentionAction, type AttentionItem } from "../lib/attention"
import { MacroPickerButton } from "../components/macros/MacroPicker"
import { attentionSection, needsYouKind, needsYouKinds, served, shortAge, type AttentionSection } from "../lib/needsYou"
import { readWorkAgain } from "../lib/query"
import { DecisionActs, DecisionBody, type Seen } from "../components/attention/DecisionRow"
import { Chip } from "../components/mission/parts"
import { decisionOf, entryActions } from "../lib/attentionDecision"
import { externalHref, legatoHref } from "../lib/navigation"
import { LoadingState } from "../components/ui/LoadingState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { Button } from "../components/ui/Button"
import { MarkdownBody } from "../components/MarkdownBody"
import { AskReeve } from "../components/AskReeve"
import { reeveBrief } from "../lib/reeve"

function navigationPath(item: AttentionItem): string | null {
  return legatoHref(item.navigation)
}

// An integration's name as the label of a link to its own page.
function producerLabel(producer: string): string {
  return producer.charAt(0).toUpperCase() + producer.slice(1)
}

// Where a navigate action with an address of its own goes: outside Legato
// (in a new tab), or a path of this web UI.
function actionHref(action: AttentionAction): { external: string } | { path: string } | null {
  if (!action.href) return null
  if (action.href.startsWith("/")) return { path: action.href }
  const external = externalHref({ kind: "external", target: action.href })
  return external ? { external } : null
}

// A detail longer than this is folded until the person asks for more.
function isLongDetail(detail: string): boolean {
  return detail.length > 280 || detail.split("\n").filter((line) => line.trim() !== "").length > 3
}

function AttentionDetail({ detail }: { detail: string }) {
  const [open, setOpen] = useState(false)
  const long = isLongDetail(detail)
  return (
    <div className="mt-1 text-xs text-zinc-500">
      <div className={long && !open ? "max-h-16 overflow-hidden" : undefined}>
        <MarkdownBody body={detail} skipHtml disableImages />
      </div>
      {long && (
        <button type="button" onClick={() => setOpen(!open)} className="mt-1 min-h-11 text-xs text-zinc-400 hover:text-zinc-200">
          {open ? "Less" : "More"}
        </button>
      )}
    </div>
  )
}

// The parts of the list, in the order served; one with nothing is not drawn.
const sections: { id: AttentionSection; title: string; description: string; icon: LucideIcon }[] = [
  { id: "asked", title: "Asked now", description: "What an agent waits for your word on", icon: CircleHelp },
  { id: "decisions", title: "Decisions", description: "Your work's, as Mission Control ranks them", icon: ListChecks },
  { id: "alerts", title: "Alerts", description: "What to know of at once", icon: AlertTriangle },
  { id: "rest", title: "Also waiting", description: "Triggers, and what other services ask", icon: Bell },
  { id: "fyi", title: "For information", description: "Only in this list", icon: Info },
]

type AttentionCardProps = {
  item: AttentionItem
  seen: Seen
  pending: boolean
  onAction: (item: AttentionItem, actionId: string, confirmed: boolean, text?: string) => void
  onDismiss: (item: AttentionItem) => void
}

// CopyButton puts a copy action's text on the clipboard; it calls nothing.
function CopyButton({ action }: { action: AttentionAction }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      onClick={() => {
        void navigator.clipboard?.writeText(action.text ?? "").then(() => setCopied(true), () => setCopied(false))
      }}
      title={action.text}
      className="flex min-h-11 items-center rounded-lg border border-zinc-700 px-3 text-sm text-zinc-200 hover:bg-zinc-800"
    >
      {action.label}{copied && <Check size={14} className="ml-1.5" aria-hidden="true" />}
    </button>
  )
}

// ReplyBox is an action that needs the operator's words: a line of text
// and the action's button, which sends it.
function ReplyBox({ action, pending, onSend }: { action: AttentionAction; pending: boolean; onSend: (text: string) => void }) {
  const [text, setText] = useState("")
  const send = () => {
    if (!text.trim()) return
    onSend(text.trim())
    setText("")
  }
  return (
    <form
      className="flex w-full items-center gap-2 sm:w-auto"
      onSubmit={(event) => {
        event.preventDefault()
        send()
      }}
    >
      <input
        aria-label={action.label}
        value={text}
        onChange={(event) => setText(event.target.value)}
        disabled={pending}
        placeholder="Your answer"
        className="min-h-11 min-w-0 flex-1 rounded-lg border border-zinc-700 bg-zinc-950 px-3 text-sm text-zinc-100 sm:w-56"
      />
      <button
        type="submit"
        disabled={pending || !text.trim()}
        className="min-h-11 rounded-lg bg-indigo-500 px-3 text-sm font-medium text-[var(--theme-canvas,#fff)] hover:bg-indigo-400 disabled:opacity-50"
      >
        {action.label}
      </button>
    </form>
  )
}

function AttentionCard({ item, seen, pending, onAction, onDismiss }: AttentionCardProps) {
  const navPath = navigationPath(item)
  const external = externalHref(item.navigation)
  const decision = decisionOf(item)
  const actions = decision ? [] : entryActions(item)
  const urgent = item.urgency === "high" || item.urgency === "critical"

  return (
    <li className="rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            {item.tier && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-xs text-zinc-300">{needsYouKinds[needsYouKind(item)].word}</span>}
            {item.work_href && <span className="font-lw-mono text-xs text-zinc-400">{item.task_key}</span>}
            <h3 className="min-w-0 break-words font-medium text-zinc-100">{item.work_href ? <Link data-keep={`title:${item.work?.task_id}`} to={item.work_href} className="no-underline hover:underline">{item.title}</Link> : item.title}</h3>
            {item.producer !== "work" && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-xs text-zinc-400">{item.producer}</span>}
            {urgent && <span className="rounded bg-red-500/20 px-1.5 py-0.5 text-xs text-red-400">{item.urgency}</span>}
            {decision?.decision.last_known ? <Chip>Last known</Chip> : <span className="text-xs text-zinc-500">{shortAge(item.decision?.since ?? item.updated_at)}</span>}
          </div>
          {decision
            ? <div className="mt-1.5 flex flex-col gap-2"><DecisionBody item={item} seen={seen} /></div>
            : <p className="mt-1 break-words text-sm text-zinc-300">{item.reason}</p>}
          {item.detail && <AttentionDetail detail={item.detail} />}
        </div>
        <div className="flex flex-wrap items-center gap-2 sm:max-w-[55%] sm:shrink-0 sm:justify-end">
          {actions.filter((action) => action.kind === "copy").map((action) => (
            <CopyButton key={action.id} action={action} />
          ))}
          {actions.filter((action) => action.kind === "execute" && action.requires_text).map((action) => (
            <ReplyBox key={action.id} action={action} pending={pending} onSend={(text) => onAction(item, action.id, action.requires_confirmation ?? false, text)} />
          ))}
          {actions.filter((action) => action.kind === "execute" && action.picks === "macro").map((action) => (
            <MacroPickerButton key={action.id} label={action.label} disabled={pending} targets={["task", "pr"]}
              className="min-h-11 rounded-lg bg-indigo-500 px-3 text-sm font-medium text-[var(--theme-canvas,#fff)] hover:bg-indigo-400 disabled:opacity-50"
              onPick={(macro) => onAction(item, action.id, action.requires_confirmation ?? false, macro.name)} />
          ))}
          {actions.filter((action) => action.kind === "execute" && !action.requires_text && !action.picks).map((action) => (
            <button
              key={action.id}
              type="button"
              disabled={pending}
              onClick={() => {
                if (action.confirmation && !window.confirm(action.confirmation)) return
                onAction(item, action.id, action.requires_confirmation ?? false)
              }}
              className="min-h-11 rounded-lg bg-indigo-500 px-3 text-sm font-medium text-[var(--theme-canvas,#fff)] hover:bg-indigo-400 disabled:opacity-50"
            >
              {action.label}
            </button>
          ))}
          {item.producer !== "reeve-peer" && (
            <AskReeve brief={reeveBrief({
              what: `the Attention item “${item.title}”`,
              ids: { "Attention item": item.id, task: item.task_id, source: `${item.producer} ${item.source_key}` },
              error: item.reason,
            })} />
          )}
          {!item.no_dismiss && <button
            type="button"
            disabled={pending}
            onClick={() => onDismiss(item)}
            className="min-h-11 rounded-lg px-3 text-sm text-zinc-500 hover:bg-zinc-800 hover:text-zinc-300 disabled:opacity-50"
          >
            Dismiss
          </button>}
          {actions.filter((action) => action.kind === "navigate").map((action) => {
            const own = actionHref(action)
            if (own && "external" in own) {
              return (
                <a key={action.id} href={own.external} target="_blank" rel="noopener noreferrer" className="flex min-h-11 items-center rounded-lg border border-zinc-700 px-3 text-sm text-zinc-200 hover:bg-zinc-800">
                  {action.label} <ExternalLink size={14} className="ml-1.5" />
                </a>
              )
            }
            const to = own ? own.path : navPath
            if (!to) return null
            return (
              <Link key={action.id} to={to} className="flex min-h-11 items-center rounded-lg border border-zinc-700 px-3 text-sm text-zinc-200 hover:bg-zinc-800">
                {action.label} <ChevronRight size={16} className="ml-1" />
              </Link>
            )
          })}
          {external && item.task_id && (
            <Link to={`/board?highlight_task=${encodeURIComponent(item.task_id)}`} className="flex min-h-11 items-center rounded-lg border border-zinc-700 px-3 text-sm text-zinc-200 hover:bg-zinc-800">
              Open task <ChevronRight size={16} className="ml-1" />
            </Link>
          )}
          {external && (
            <a href={external} target="_blank" rel="noopener noreferrer" className="flex min-h-11 items-center rounded-lg border border-zinc-700 px-3 text-sm text-zinc-200 hover:bg-zinc-800">
              Open in {producerLabel(item.producer)} <ExternalLink size={14} className="ml-1.5" />
            </a>
          )}
        </div>
      </div>
    </li>
  )
}

export function AttentionPage() {
  const { data: items, loading, error, refresh } = useAttention()
  const { baseUrl } = useServer()
  const setupIncomplete = useSettings().data?.setup_incomplete === true
  const [actionError, setActionError] = useState<string | null>(null)
  const [pending, setPending] = useState<string | null>(null)
  const navigate = useNavigate()
  const client = useQueryClient()

  async function handleAction(item: AttentionItem, actionId: string, confirmed: boolean, text?: string) {
    setPending(item.id)
    setActionError(null)
    try {
      await executeAttentionAction(baseUrl, item.id, actionId, item.source_revision, text === undefined ? { confirmed } : { confirmed, text })
      await readWorkAgain(client, baseUrl)
    } catch (cause) {
      // What it would start is going already (a review loop on the pull
      // request): open that instead.
      const href = (cause as { href?: unknown } | null)?.href
      if (typeof href === "string" && href.startsWith("/")) {
        navigate(href)
        return
      }
      setActionError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setPending(null)
    }
  }

  async function handleDismiss(item: AttentionItem) {
    setPending(item.id)
    setActionError(null)
    try {
      await dismissAttentionItem(baseUrl, item.id, item.source_revision)
      await readWorkAgain(client, baseUrl)
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setPending(null)
    }
  }

  if (loading) return <LoadingState label="Loading attention…" />

  const allItems = served(items ?? [])

  return (
    <div className="flex flex-1 flex-col overflow-hidden">
      <header className="border-b border-zinc-800 px-4 py-4 sm:px-6">
        <h1 className="flex flex-wrap items-center gap-2 text-xl font-semibold">
          <Bell size={20} className="text-amber-400" />
          All Attention items
          {items !== null && <span className="text-sm font-normal text-zinc-500">{allItems.length} item{allItems.length === 1 ? "" : "s"}</span>}
        </h1>
        {actionError && <p className="mt-2 text-sm text-red-400" role="alert">{actionError}</p>}
        {error && <InlineNotice variant="error" className="mt-3">
          <p>Could not load attention: {error}</p>
          {items !== null && <p>Showing the last successful request. Items may have changed.</p>}
          <Button variant="outline" onClick={() => void refresh()}>Retry</Button>
        </InlineNotice>}
      </header>
      {items !== null && <main className="flex min-h-0 flex-1 flex-col"><DecisionActs items={allItems} className="min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-6">{(seen) => <>
        {!error && allItems.length === 0 && !setupIncomplete && (
          <div className="mb-6 flex flex-col items-center gap-3 rounded-xl border border-emerald-900/60 bg-emerald-950/20 px-4 py-8 text-center">
            <CheckCircle size={42} className="text-emerald-500" />
            <p className="text-lg text-zinc-200">Nothing waits for you</p>
          </div>
        )}
        {!error && allItems.length === 0 && setupIncomplete && (
          <div role="status" className="mb-6 flex flex-col items-center gap-2 rounded-xl border border-lw-needs/40 bg-lw-needs-soft px-4 py-8 text-center">
            <p className="text-lg text-lw-text">Setup is not finished</p>
            <p className="max-w-md text-sm text-lw-text-2">Nothing is waiting, but part of Legato cannot work on this machine yet, so this list may be quiet only because of that.</p>
            <SetupChecklistButton baseUrl={baseUrl} label="Open the setup checklist" />
          </div>
        )}
        <div className="mt-2 space-y-8">
            {sections.map(({ id, title, description, icon: Icon }) => {
              const listed = allItems.filter((item) => attentionSection(item) === id)
              if (listed.length === 0) return null
              return (
                <section key={id} aria-labelledby={`attention-${id}`}>
                  <div className="mb-3">
                    <h2 id={`attention-${id}`} className="flex items-center gap-2 font-semibold text-zinc-200">
                      <Icon size={18} className="text-zinc-400" aria-hidden="true" />
                      {title}
                      <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-xs font-normal text-zinc-400">{listed.length}</span>
                    </h2>
                    <p className="mt-1 text-xs text-zinc-500">{description}</p>
                  </div>
                  <ul className="space-y-3">
                    {listed.map((item) => <AttentionCard key={item.id} item={item} seen={seen} pending={pending === item.id} onAction={handleAction} onDismiss={handleDismiss} />)}
                  </ul>
                </section>
              )
            })}
        </div>
      </>}</DecisionActs></main>}
    </div>
  )
}
