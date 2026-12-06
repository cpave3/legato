import { Link, useNavigate } from "react-router-dom"
import { AlertTriangle, Bell, Check, CheckCircle2, ChevronRight, CircleHelp, ExternalLink, Info, ListChecks, type LucideIcon } from "lucide-react"
import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useAttention } from "../hooks/useAttention"
import { useServer } from "../hooks/useServer"
import { useSettings } from "../hooks/useSettings"
import { SetupChecklistButton } from "../components/SetupChip"
import { executeAttentionAction, dismissAttentionItem, type AttentionAction, type AttentionItem } from "../lib/attention"
import { MacroPickerButton } from "../components/macros/MacroPicker"
import { attentionSection, served, shortAge, type AttentionSection } from "../lib/needsYou"
import { readWorkAgain } from "../lib/query"
import { DecisionActs, DecisionBody, type Seen } from "../components/attention/DecisionRow"
import { LastKnown } from "../components/mission/parts"
import { KindTag } from "../components/needsYou/NeedsYouRow"
import { useAskFirst } from "../components/needsYou/useAskFirst"
import { decisionOf, entryActions } from "../lib/attentionDecision"
import { externalHref, legatoHref } from "../lib/navigation"
import { sentenceCase } from "../lib/sentenceCase"
import { cn } from "../lib/utils"
import { PageColumn } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Chip } from "../components/ui/Chip"
import { EmptyState } from "../components/ui/EmptyState"
import { fieldFocus } from "../components/ui/fieldFocus"
import { LoadingState } from "../components/ui/LoadingState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { Button } from "../components/ui/Button"
import { MarkdownBody } from "../components/MarkdownBody"
import { AskReeve } from "../components/AskReeve"
import { reeveBrief } from "../lib/reeve"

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

// An execute action's button: primary where the source says it is the main
// one, else secondary.
const variantOf = (action: AttentionAction) => action.intent === "primary" ? "primary" : "secondary"

// The macro picker draws its own button, in secondary's look.
const pickerLook = "inline-flex min-h-11 items-center justify-center gap-2 rounded-md bg-lw-raised px-4 text-sm font-medium text-lw-text transition-colors hover:bg-lw-selected disabled:cursor-not-allowed disabled:opacity-50"

// A detail longer than this is folded until the person asks for more.
function isLongDetail(detail: string): boolean {
  return detail.length > 280 || detail.split("\n").filter((line) => line.trim() !== "").length > 3
}

function AttentionDetail({ detail }: { detail: string }) {
  const [open, setOpen] = useState(false)
  const long = isLongDetail(detail)
  return (
    <div className="mt-1 text-xs text-lw-text-2">
      <div className={long && !open ? "max-h-16 overflow-hidden" : undefined}>
        <MarkdownBody body={detail} skipHtml disableImages />
      </div>
      {long && (
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="mt-1 min-h-11 text-xs text-lw-link hover:underline">
          {open ? "Less" : "More"}
        </button>
      )}
    </div>
  )
}

// The parts of the list, in the order served; one with nothing is not drawn.
const sections: { id: AttentionSection; title: string; description: string; icon: LucideIcon }[] = [
  { id: "asked", title: "Asked now", description: "What an agent waits for your word on", icon: CircleHelp },
  { id: "decisions", title: "Decisions", description: "Your work's, as Mission ranks them", icon: ListChecks },
  { id: "alerts", title: "Alerts", description: "What to know of at once", icon: AlertTriangle },
  { id: "rest", title: "Also waiting", description: "Triggers, and what other services ask", icon: Bell },
  { id: "fyi", title: "For information", description: "Only in this list", icon: Info },
]

type OnAction = (item: AttentionItem, actionId: string, confirmed: boolean, text?: string) => void

type AttentionCardProps = {
  item: AttentionItem
  seen: Seen
  pending: boolean
  onAction: OnAction
  onDismiss: (item: AttentionItem) => void
}

// CopyButton puts a copy action's text on the clipboard; it calls nothing.
function CopyButton({ action }: { action: AttentionAction }) {
  const [copied, setCopied] = useState(false)
  return (
    <Button variant="outline" title={action.text} onClick={() => {
      void navigator.clipboard?.writeText(action.text ?? "").then(() => setCopied(true), () => setCopied(false))
    }}>
      {action.label}{copied && <Check size={14} aria-hidden="true" />}
    </Button>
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
        className={cn("min-h-11 min-w-0 flex-1 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none placeholder:text-lw-text-2 sm:w-56", fieldFocus)}
      />
      <Button type="submit" variant={variantOf(action)} disabled={pending || !text.trim()}>{action.label}</Button>
    </form>
  )
}

// Executes are the card's actions that run as pressed; one that says what it
// confirms asks first.
function Executes({ item, actions, pending, onAction }: { item: AttentionItem; actions: AttentionAction[]; pending: boolean; onAction: OnAction }) {
  const { asked, dialog } = useAskFirst(item)
  const run = async (action: AttentionAction) => {
    if (await asked(action)) onAction(item, action.id, action.requires_confirmation ?? false)
  }
  return <>
    {actions.map((action) => (
      <Button key={action.id} variant={variantOf(action)} disabled={pending} onClick={() => void run(action)}>{action.label}</Button>
    ))}
    {dialog}
  </>
}

// NavigateLink is a navigate action: a page of Legato, or outside it in a
// new tab.
function NavigateLink({ action, fallback }: { action: AttentionAction; fallback: string | null }) {
  const own = actionHref(action)
  if (own && "external" in own) {
    return <Button asChild variant="outline"><a href={own.external} target="_blank" rel="noopener noreferrer">{action.label} <ExternalLink size={14} aria-hidden="true" /></a></Button>
  }
  const to = own ? own.path : fallback
  if (!to) return null
  return <Button asChild variant="outline"><Link to={to}>{action.label} <ChevronRight size={16} aria-hidden="true" /></Link></Button>
}

// CardHead is what the item is, whose and how old, and its title.
function CardHead({ item }: { item: AttentionItem }) {
  const urgent = item.urgency === "high" || item.urgency === "critical"
  const decision = decisionOf(item)
  return (
    <div className="flex flex-wrap items-center gap-2">
      {item.tier && <KindTag item={item} />}
      {item.work_href && <span className="font-lw-mono text-xs text-lw-text-2">{item.task_key}</span>}
      <h3 className="m-0 min-w-0 break-words text-sm font-medium text-lw-text">{item.work_href ? <Link data-keep={`title:${item.work?.task_id}`} to={item.work_href} className="no-underline hover:underline">{item.title}</Link> : item.title}</h3>
      {item.producer !== "work" && <Chip>{item.producer}</Chip>}
      {urgent && <Chip tone="error" icon={AlertTriangle}>{sentenceCase(item.urgency)}</Chip>}
      {decision?.decision.last_known ? <LastKnown /> : <span className="text-xs tabular-nums text-lw-text-2">{shortAge(item.decision?.since ?? item.updated_at)}</span>}
    </div>
  )
}

// CardActions are an item's own actions, Ask the Reeve, Dismiss, and the
// ways to its page.
function CardActions({ item, pending, onAction, onDismiss }: Omit<AttentionCardProps, "seen">) {
  const external = externalHref(item.navigation)
  const actions = decisionOf(item) ? [] : entryActions(item)
  const of = (kind: AttentionAction["kind"]) => actions.filter((action) => action.kind === kind)
  const executes = of("execute")
  return (
    <div className="flex flex-wrap items-center gap-2 sm:max-w-[55%] sm:shrink-0 sm:justify-end">
      {of("copy").map((action) => <CopyButton key={action.id} action={action} />)}
      {executes.filter((action) => action.requires_text).map((action) => (
        <ReplyBox key={action.id} action={action} pending={pending} onSend={(text) => onAction(item, action.id, action.requires_confirmation ?? false, text)} />
      ))}
      {executes.filter((action) => action.picks === "macro").map((action) => (
        <MacroPickerButton key={action.id} label={action.label} disabled={pending} targets={["task", "pr"]} className={pickerLook}
          onPick={(macro) => onAction(item, action.id, action.requires_confirmation ?? false, macro.name)} />
      ))}
      <Executes item={item} actions={executes.filter((action) => !action.requires_text && !action.picks)} pending={pending} onAction={onAction} />
      {item.producer !== "reeve-peer" && (
        <AskReeve brief={reeveBrief({
          what: `the Attention item “${item.title}”`,
          ids: { "Attention item": item.id, task: item.task_id, source: `${item.producer} ${item.source_key}` },
          error: item.reason,
        })} />
      )}
      {!item.no_dismiss && <Button variant="ghost" disabled={pending} onClick={() => onDismiss(item)}>Dismiss</Button>}
      {of("navigate").map((action) => <NavigateLink key={action.id} action={action} fallback={legatoHref(item.navigation)} />)}
      {external && item.task_id && (
        <Button asChild variant="outline"><Link to={`/board?highlight_task=${encodeURIComponent(item.task_id)}`}>Open task <ChevronRight size={16} aria-hidden="true" /></Link></Button>
      )}
      {external && (
        <Button asChild variant="outline"><a href={external} target="_blank" rel="noopener noreferrer">Open in {producerLabel(item.producer)} <ExternalLink size={14} aria-hidden="true" /></a></Button>
      )}
    </div>
  )
}

function AttentionCard({ item, seen, ...rest }: AttentionCardProps) {
  return (
    <li className="rounded-lg border border-lw-line bg-lw-surface p-4">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1">
          <CardHead item={item} />
          {decisionOf(item)
            ? <div className="mt-1.5 flex flex-col gap-2"><DecisionBody item={item} seen={seen} /></div>
            : <p className="m-0 mt-1 break-words text-sm text-lw-text-2">{item.reason}</p>}
          {item.detail && <AttentionDetail detail={item.detail} />}
        </div>
        <CardActions item={item} {...rest} />
      </div>
    </li>
  )
}

// Section is one part of the list, with how many it holds.
function Section({ id, title, description, icon: Icon, children, count }: (typeof sections)[number] & { count: number; children: React.ReactNode }) {
  return (
    <section aria-labelledby={`attention-${id}`}>
      <div className="mb-3">
        <h2 id={`attention-${id}`} className="m-0 flex items-center gap-2 text-base font-semibold text-lw-text">
          <Icon size={16} className="text-lw-text-2" aria-hidden="true" />
          {title}
          <Chip className="tabular-nums">{count}</Chip>
        </h2>
        <p className="m-0 mt-1 text-xs text-lw-text-2">{description}</p>
      </div>
      <ul className="m-0 list-none space-y-3 p-0">{children}</ul>
    </section>
  )
}

// Nothing is the list with no item: nothing waits, or nothing can be known
// to wait while setup is not finished.
function Nothing({ setupIncomplete, baseUrl }: { setupIncomplete: boolean; baseUrl: string }) {
  if (!setupIncomplete) return <EmptyState icon={CheckCircle2} title="Nothing waits for you" />
  return (
    <div role="status">
      <EmptyState icon={AlertTriangle} title="Setup is not finished"
        fact="Nothing is waiting, but part of Legato cannot work on this machine yet, so this list may be quiet only because of that."
        action={<SetupChecklistButton baseUrl={baseUrl} label="Open the setup checklist" />} />
    </div>
  )
}

export function AttentionPage() {
  const { data: items, loading, error, dataUpdatedAt, refreshing, refresh } = useAttention()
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

  const allItems = served(items ?? [])

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-sm text-lw-text">
      <PageHeader width="list" title="Attention" count={items !== null ? allItems.length : undefined} updatedAt={dataUpdatedAt || undefined} onRefresh={() => void refresh()} refreshing={refreshing} />
      {loading && <PageColumn><LoadingState label="Loading attention…" /></PageColumn>}
      {(actionError || error) && <PageColumn className="flex flex-col gap-2 pt-4">
        {actionError && <InlineNotice variant="error">{actionError}</InlineNotice>}
        {error && <InlineNotice variant="error">
          <p className="m-0">Could not load Attention: {error}</p>
          {items !== null && <p className="m-0">Showing the last successful request. Items may have changed.</p>}
          <Button variant="outline" size="sm" className="mt-2" onClick={() => void refresh()}>Retry</Button>
        </InlineNotice>}
      </PageColumn>}
      {items !== null && <div className="flex min-h-0 flex-1 flex-col"><DecisionActs items={allItems} className="flex min-h-0 flex-1 flex-col overflow-y-auto">{(seen) => <PageColumn className="py-4 md:py-6">
        {!error && allItems.length === 0 && <Nothing setupIncomplete={setupIncomplete} baseUrl={baseUrl} />}
        <div className="space-y-8">
          {sections.map((section) => {
            const listed = allItems.filter((item) => attentionSection(item) === section.id)
            if (listed.length === 0) return null
            return (
              <Section key={section.id} {...section} count={listed.length}>
                {listed.map((item) => <AttentionCard key={item.id} item={item} seen={seen} pending={pending === item.id} onAction={handleAction} onDismiss={handleDismiss} />)}
              </Section>
            )
          })}
        </div>
      </PageColumn>}</DecisionActs></div>}
    </div>
  )
}
