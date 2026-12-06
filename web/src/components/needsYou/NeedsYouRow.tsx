import { useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { Copy, ExternalLink } from "lucide-react"
import { entryCard, kindIcons, toneClass } from "../../lib/needsYouIcons"
import type { AttentionAction, AttentionItem } from "../../lib/attention"
import { entryActions } from "../../lib/attentionDecision"
import { externalHref, legatoHref } from "../../lib/navigation"
import { MacroPickerButton } from "../macros/MacroPicker"
import { itemHow, needsYouKind, needsYouKinds, shortAge } from "../../lib/needsYou"
import { Chip } from "../ui/Chip"
import { useAskFirst } from "./useAskFirst"

// The kind of an item: its word and its own icon, on its tone.
export function KindTag({ item }: { item: Pick<AttentionItem, "signal_kind" | "tier"> }) {
  const kind = needsYouKind(item)
  const Icon = kindIcons[kind]
  const { word, tone } = needsYouKinds[kind]
  return (
    <Chip icon={Icon} className={toneClass[tone]}>{word}</Chip>
  )
}

// EntryHead leads an entry: its kind, whose it is, with that work's own page,
// and what is said of when, side by side with no dots between.
export function EntryHead({ item, here, when }: { item: Pick<AttentionItem, "signal_kind" | "tier" | "task_id" | "task_key" | "work_href">; here?: boolean; when: ReactNode }) {
  const key = item.task_key ?? item.task_id
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-lw-text-2">
      <KindTag item={item} />
      {key && (item.work_href
        ? <Link to={item.work_href} className="break-all font-lw-mono text-lw-text no-underline hover:underline">{key}</Link>
        : <span className="break-all font-lw-mono text-lw-text">{key}</span>)}
      {here && <span className="text-lw-accent-text">This agent</span>}
      {when}
    </div>
  )
}

const buttonShape = "inline-flex min-h-7 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium disabled:opacity-50 aria-disabled:opacity-50"
export const button = `${buttonShape} border-lw-line-strong/40 bg-lw-raised text-lw-text hover:bg-lw-selected`
const primaryButton = `${buttonShape} border-lw-accent bg-lw-accent text-[var(--theme-canvas,#fff)] hover:brightness-110`
export const quiet = "inline-flex min-h-7 items-center gap-1.5 rounded-md px-1.5 text-xs text-lw-text-2 hover:text-lw-text disabled:opacity-50 aria-disabled:opacity-50"

function hrefOf(action: AttentionAction, item: AttentionItem): { path: string } | { external: string } | null {
  if (action.href) {
    if (action.href.startsWith("/")) return { path: action.href }
    const external = externalHref({ kind: "external", target: action.href })
    return external ? { external } : null
  }
  const external = externalHref(item.navigation)
  if (external) return { external }
  const path = legatoHref(item.navigation)
  return path ? { path } : null
}

export interface NeedsYouRowProps {
  item: AttentionItem
  // Runs an execute action, with the operator's text for one that needs it.
  onAction: (item: AttentionItem, actionId: string, text?: string) => void
  // Absent where there is no dismissing: a run's decision, Mission Control.
  onDismiss?: (item: AttentionItem) => void
  // The item is the agent's in view: outlined and labelled "this agent".
  here?: boolean
  pending?: boolean
}

// Age is how long ago something was, in the entry's head.
export function Age({ at }: { at: string }) {
  return <span className="tabular-nums">{shortAge(at)}</span>
}

// Executes are an entry's actions that run as pressed; one that says what it
// confirms asks first.
function Executes({ item, actions, pending, onAction }: Pick<NeedsYouRowProps, "item" | "pending" | "onAction"> & { actions: AttentionAction[] }) {
  const { asked, dialog } = useAskFirst(item)
  const run = async (action: AttentionAction) => {
    if (pending || !(await asked(action))) return
    onAction(item, action.id)
  }
  return <>
    {actions.map((action) => (
      <button key={action.id} type="button" data-keep={`do:${item.id}/${action.id}`} aria-disabled={pending || undefined}
        className={action.intent === "primary" ? primaryButton : button} onClick={() => void run(action)}>
        {action.label}
      </button>
    ))}
    {dialog}
  </>
}

function Dismiss({ item, pending, onDismiss }: Pick<NeedsYouRowProps, "item" | "pending" | "onDismiss">) {
  if (!onDismiss || item.no_dismiss) return null
  return <button type="button" data-keep={`dismiss:${item.id}`} className={quiet} aria-disabled={pending || undefined} onClick={() => { if (!pending) onDismiss(item) }}>Dismiss</button>
}

// NeedsYouRow draws one item of Attention: what kind it is, who
// posted it and when, what is needed, what it blocks, how to do it, and its
// actions. The rail, the phone's sheet and a run's Needs you list share it.
export function NeedsYouRow({ item, onAction, onDismiss, here, pending }: NeedsYouRowProps) {
  const [replying, setReplying] = useState(false)
  const [text, setText] = useState("")
  const [copied, setCopied] = useState(false)
  const { copy, link } = itemHow(item)
  const actions = entryActions(item)
  const executes = actions.filter((action) => action.kind === "execute" && !action.requires_text && !action.picks)
  // An action that runs with a macro the operator picks (Resume agent).
  const picks = actions.filter((action) => action.kind === "execute" && action.picks === "macro")
  const reply = actions.find((action) => action.kind === "execute" && action.requires_text)
  // A primary that opens something (Open brief, Review PR) comes first.
  const navigates = actions.filter((action) => action.kind === "navigate" && action !== link)
    .sort((a, b) => Number(b.intent === "primary") - Number(a.intent === "primary"))
  const send = () => {
    if (!reply || !text.trim()) return
    onAction(item, reply.id, text.trim())
    setText("")
    setReplying(false)
  }
  return (
    <article aria-label={item.title} data-here={here ? "true" : undefined}
      className={entryCard(here === true)}>
      <EntryHead item={item} here={here} when={<Age at={item.decision?.since ?? item.updated_at} />} />
      <p className="m-0 text-body-dense font-semibold leading-snug text-lw-text">{item.title}</p>
      {item.reason && <p className="m-0 text-xs leading-snug text-lw-text-2">{item.reason}</p>}
      {copy?.text && (
        <div className="flex min-w-0 items-center gap-1.5 rounded-md border border-lw-line bg-lw-rail py-1 pl-2 pr-1 font-lw-mono text-xs text-lw-text">
          <span className="min-w-0 flex-1 truncate" title={copy.text}>{copy.text}</span>
          <button type="button" className={quiet} onClick={() => {
            void navigator.clipboard?.writeText(copy.text ?? "").then(() => setCopied(true), () => setCopied(false))
          }}>
            <Copy size={13} aria-hidden="true" />{copied ? "Copied" : copy.label}
          </button>
        </div>
      )}
      {link?.href && (
        <a href={link.href} target="_blank" rel="noopener noreferrer" className="flex min-w-0 items-center gap-1.5 rounded-md border border-lw-line bg-lw-rail px-2 py-1 font-lw-mono text-xs text-lw-link hover:underline">
          <span className="min-w-0 flex-1 truncate">{link.href}</span><ExternalLink size={13} aria-hidden="true" /><span className="sr-only">{link.label}</span>
        </a>
      )}
      <div className="flex flex-wrap items-center gap-1.5">
        <Executes item={item} actions={executes} pending={pending} onAction={onAction} />
        {picks.map((action) => (
          <MacroPickerButton key={action.id} label={action.label} disabled={pending} className={button}
            targets={["task", "pr"]} onPick={(macro) => onAction(item, action.id, macro.name)} />
        ))}
        {reply && !replying && <button type="button" className={quiet} disabled={pending} onClick={() => setReplying(true)}>{reply.label}…</button>}
        {navigates.map((action) => {
          const target = hrefOf(action, item)
          if (!target) return null
          return "external" in target
            ? <a key={action.id} data-keep={`do:${item.id}/${action.id}`} href={target.external} target="_blank" rel="noopener noreferrer" className={action.intent === "primary" ? primaryButton : button}>{action.label} <ExternalLink size={12} aria-hidden="true" /></a>
            : <Link key={action.id} data-keep={`do:${item.id}/${action.id}`} to={target.path} className={action.intent === "primary" ? primaryButton : button}>{action.label}</Link>
        })}
        <span className="flex-1" />
        <Dismiss item={item} pending={pending} onDismiss={onDismiss} />
      </div>
      {reply && replying && (
        <form className="flex items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); send() }}>
          <input aria-label={reply.label} autoFocus value={text} onChange={(event) => setText(event.target.value)} placeholder="Your answer"
            className="min-h-8 min-w-0 flex-1 rounded-md border border-lw-line-strong/40 bg-lw-rail px-2 text-xs text-lw-text" />
          <button type="submit" className={button} disabled={pending || !text.trim()}>Send</button>
        </form>
      )}
    </article>
  )
}
