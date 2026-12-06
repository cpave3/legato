import type { MouseEvent } from "react"
import { Link } from "react-router-dom"
import { checkLabel, decisionHref } from "../../../lib/mission"
import { choiceWay, decisionWay, pullNumber } from "../../../lib/workActs"
import type { WorkChoice, WorkDecision, WorkItem } from "../../../lib/workItems"
import { cn } from "../../../lib/utils"
import { Button } from "../../ui/Button"
import { useActs } from "./useActs"

// A decision's button, on Mission Control's rows and on an item's own page.

interface Look { variant: "primary" | "outline"; className: string }

// place is where it is: a row of Needs you, the head of an item's page with a
// decision's choices beside each other, a line under it, or an entry of the
// Attention stream.
type Place = "row" | "head" | "also" | "stream"

const looks: Record<Place, string> = { row: "w-full min-h-11 text-body-dense @xl:min-h-9 @xl:px-3", head: "min-h-11 @max-xl:w-full", also: "min-h-11", stream: "min-h-11 px-3 text-body-dense md:min-h-8 md:text-xs" }

const holds = "aria-disabled:cursor-not-allowed aria-disabled:opacity-60"

const plain = (event: MouseEvent) => event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey

// keep names it among the rows of a place, where several are of one item.
export function DecisionAction({ item, decision, place, keep }: { item: WorkItem; decision: WorkDecision; place: Place; keep?: string }) {
  const acts = useActs()
  const { busy, moved } = acts.said(item, decision)
  const row = place === "row" || place === "stream"
  const props: ButtonProps = {
    item, decision, off: acts.off || busy === true || moved !== undefined,
    look: { variant: place === "also" || decision.last_known ? "outline" : "primary", className: cn(looks[place], holds) },
    keep: `act:${keep ?? (row ? item.task_id : decision.id)}`,
    named: (label) => row ? `${label}: ${item.key}` : label,
  }
  if (decision.last_known) return <Check {...props} />
  return <ByWay {...props} place={place} />
}

interface ButtonProps { item: WorkItem; decision: WorkDecision; look: Look; keep: string; off: boolean; named: (label: string) => string }

function ByWay({ place, ...props }: ButtonProps & { place: Place }) {
  const { item, decision, off } = props
  const way = decisionWay(item, decision)
  if (way === "github") return decision.waiting ? <Watching {...props} /> : <GitHubLink {...props} />
  if (way === "go") return <Go {...props} />
  if (place === "head" && decision.choices?.length) return <DecisionChoices item={item} decision={decision} off={off} place="head" />
  return <InPlace {...props} />
}

// Check reads a decision that is last known.
function Check({ item, decision, look, keep, off, named }: ButtonProps) {
  const acts = useActs()
  const { busy } = acts.said(item, decision)
  const label = checkLabel({ ...item, decision })
  return <Button {...look} data-keep={keep} aria-label={named(label)} aria-busy={busy} aria-disabled={off} disabled={acts.off} onClick={() => { if (!off) void acts.press(item, decision, { check: true }) }}>{busy ? "Reading" : label}</Button>
}

// GitHubLink is a link to the pull request, which the browser opens, or the
// desktop app, as any other: a click checks it beside.
function GitHubLink({ item, decision, look, keep, off, named }: ButtonProps) {
  const acts = useActs()
  const href = decisionHref(item, decision)
  if (acts.off || !href || !("external" in href)) return <Button {...look} data-keep={keep} aria-label={named(decision.verb)} disabled>{decision.verb}</Button>
  const open = (event: MouseEvent) => {
    // Still a link, which keeps the keyboard's focus.
    if (off) return event.preventDefault()
    void acts.press(item, decision)
  }
  return (
    <Button asChild {...look}>
      <a data-keep={keep} aria-label={`${named(decision.verb)}, in a new tab`} aria-disabled={off || undefined} href={href.external} target="_blank" rel="noopener noreferrer" className="no-underline" onClick={open}>{decision.verb}</a>
    </Button>
  )
}

const link = "inline-flex min-h-11 items-center self-center text-body-dense text-lw-link underline-offset-2 hover:underline @xl:min-h-7 md:min-h-7"

// Watching is a press that waits for GitHub, with the way back there.
function Watching({ item, decision, look, keep, named }: ButtonProps) {
  const acts = useActs()
  const href = decisionHref(item, decision)
  return (
    <div className="flex flex-col @max-xl:w-full">
      <Button {...look} data-keep={keep} aria-label={named("Waiting for GitHub")} aria-disabled disabled={acts.off}>Waiting for GitHub</Button>
      {!acts.off && href && "external" in href && <a data-keep={keep.replace("act:", "again:")} href={href.external} target="_blank" rel="noopener noreferrer" className={link} onClick={() => { void acts.press(item, decision) }}>Open #{pullNumber(decision)} again</a>}
    </div>
  )
}

// InPlace opens the choices, or the answer, once what it rests on was read.
function InPlace({ item, decision, look, keep, off, named }: ButtonProps) {
  const acts = useActs()
  return <Button {...look} data-keep={keep} aria-label={named(decision.verb)} aria-disabled={off} disabled={acts.off} onClick={() => { if (!off) acts.decide(item, decision) }}>{decision.verb}</Button>
}

// Go opens the page a decision is taken on, once what it rests on was read.
function Go({ item, decision, look, keep, off, named }: ButtonProps) {
  const acts = useActs()
  const href = decisionHref(item, decision)
  const name = named(decision.verb)
  if (acts.off || !href) return <Button {...look} data-keep={keep} aria-label={name} disabled>{decision.verb}</Button>
  if ("external" in href) return <Button asChild {...look}><a data-keep={keep} aria-label={`${name}, in a new tab`} href={href.external} target="_blank" rel="noopener noreferrer" className="no-underline">{decision.verb}</a></Button>
  const go = (event: MouseEvent) => {
    if (!off && !plain(event)) return
    event.preventDefault()
    if (!off) acts.decide(item, decision)
  }
  return <Button asChild {...look}><Link data-keep={keep} aria-label={name} aria-disabled={off || undefined} to={href.path} className="no-underline" onClick={go}>{decision.verb}</Link></Button>
}

// DecisionChoices are a decision's choices as the engine gives them, one
// primary: beside each other on an item's page, one under another in a dialog.
export function DecisionChoices({ item, decision, off, place = "dialog" }: { item: WorkItem; decision: WorkDecision; off: boolean; place?: "head" | "dialog" }) {
  const className = cn(place === "head" ? looks.head : "min-h-11 w-full", holds)
  return decision.choices?.map((choice, i) => <Choice key={choice.id} item={item} decision={decision} choice={choice} off={off} look={{ variant: i === 0 ? "primary" : "outline", className }} />)
}

function Choice({ item, decision, choice, off, look }: { item: WorkItem; decision: WorkDecision; choice: WorkChoice; off: boolean; look: Look }) {
  const acts = useActs()
  const busy = acts.said(item, decision).busy === true
  const how = choiceWay(item, decision, choice)
  const keep = { "data-keep": `choice:${choice.id}` }
  const held = off || busy
  if (held) return <Button {...look} {...keep} aria-disabled disabled={!busy} aria-busy={busy}>{choice.label}</Button>
  if (how.way === "open") return <Button asChild {...look} {...keep}><Link to={how.path} className="no-underline">{choice.label}</Link></Button>
  if (how.way === "external") return <Button asChild {...look} {...keep}><a href={how.href} target="_blank" rel="noopener noreferrer" className="no-underline" aria-label={`${choice.label}, in a new tab`}>{choice.label}</a></Button>
  return <Button {...look} {...keep} onClick={() => acts.choose(item, decision, choice)}>{choice.label}</Button>
}

const said = "m-0 min-w-0 break-words text-body-dense"

// ActSaid is how a decision's last press went, and what it waits for.
export function ActSaid({ item, decision }: { item: WorkItem; decision: WorkDecision }) {
  const { busy, error, moved } = useActs().said(item, decision)
  const reading = busy && decisionWay(item, decision) === "github"
  return <>
    {decision.waiting && <p role="status" className={cn(said, "text-lw-text")}>{decision.waiting.text}</p>}
    {reading && <p role="status" className={cn(said, "text-lw-text-2")}>Reading #{pullNumber(decision)} on GitHub…</p>}
    {moved && <p className={cn(said, "text-lw-text")}>{moved}</p>}
    {error && <p role="alert" className={cn(said, "text-lw-error")}>{error}</p>}
  </>
}
