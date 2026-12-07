// What a run page shows of eval trials (LEG-923): a shadow's banner naming
// the run it shadows, a primary's shadows, and each step a trial captured,
// what it would have sent beside what the primary's same step sent.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { CapturedStepEffect, RunTrialLink, WorkflowRunView, WorkflowStepRun } from "../../lib/workflow"
import { trialReason } from "../../lib/evalTrials"
import { cn } from "../../lib/utils"
import { Chip } from "../ui/Chip"
import { DockCard } from "../workflow-canvas/DockCard"
import { cardTitle } from "../workflow-canvas/canvasStyles"
import { ValueList } from "../workflow-canvas/ValueList"
import { parseJSON, runLink } from "./runParts"

const noteLook = "rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-body-dense"

// CapturedBadge marks a step a trial captured: it sent nothing (DESIGN.md
// § Captured badge).
export function CapturedBadge({ className }: { className?: string }) {
  return <Chip tone="notice" className={className}>Captured</Chip>
}

function RunLink({ id }: { id: string }) {
  return <Link to={runLink(id)} className="font-lw-mono text-xs text-lw-link hover:underline">{id}</Link>
}

// ReasonWords say why a trial was skipped or not scored, in words, with its
// code.
function ReasonWords({ reason }: { reason: string }) {
  const { words, details, code } = trialReason(reason)
  if (!words) return <span className="font-lw-mono text-xs">{reason}</span>
  return <span>{words}{details && <>: {details}</>} <span className="font-lw-mono text-xs text-lw-faint">{code}</span></span>
}

// ShadowNotice is what heads a trial's run: "Shadow of wr-… — nothing
// sent", or a pure trial's; and on a primary, the shadows beside it. Nothing
// for any other run.
export function ShadowNotice({ view }: { view: WorkflowRunView }) {
  const of = view.shadow_of
  const mode = view.run.trial_mode
  const shadows = view.shadows ?? []
  if (!of && !mode && shadows.length === 0) return null
  return <>
    {(of || mode) && <div role="note" aria-label="Shadow run" className={noteLook}>
      <p className="m-0 font-medium">
        {of ? <>Shadow of {of.primary_run_id ? <RunLink id={of.primary_run_id} /> : "its primary"} — nothing sent</>
          : mode === "pure" ? <>Pure trial — nothing sent</> : <>Shadow — nothing sent</>}
      </p>
      <p className="m-0 mt-0.5 text-lw-text-2">
        {of ? <>Eval <span className="font-lw-mono text-xs">{of.eval}</span>{of.variant && <>, variant <span className="font-lw-mono text-xs">{of.variant}</span></>}. </> : null}
        Its chat, ticket and other outside steps were captured, not sent.
        {(view.run.trial_refusals ?? 0) > 0 && <> {view.run.trial_refusals} of its agents' requests were refused without asking.</>}
      </p>
    </div>}
    {shadows.length > 0 && <div role="note" aria-label="Shadows of this run" className={noteLook}>
      <p className="m-0 font-medium">Shadows of this run</p>
      <ul className="m-0 mt-1 list-none space-y-1 p-0 text-lw-text-2">{shadows.map(link => <ShadowLine key={link.trial_id} link={link} />)}</ul>
    </div>}
  </>
}

function ShadowLine({ link }: { link: RunTrialLink }) {
  return <li>
    <span className="font-lw-mono text-xs">{link.eval}</span>{link.variant && <> · {link.variant}</>}: {link.run_id ? <RunLink id={link.run_id} /> : link.status}
    {link.reason && <> — <ReasonWords reason={link.reason} /></>}
  </li>
}

type Values = Record<string, unknown>

function asValues(value: unknown): Values {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Values : {}
}

const text = (values: Values, key: string) => typeof values[key] === "string" ? values[key] as string : ""

// ChatPreview is a chat message as the channel would show it, its buttons
// drawn but disabled: a preview, never a way to send.
function ChatPreview({ values }: { values: Values }) {
  const buttons = Array.isArray(values.buttons) ? values.buttons.map(asValues) : []
  const where = [text(values, "channel"), text(values, "thread_id") && "in a thread"].filter(Boolean).join(" ")
  return <div className="rounded-lg border border-lw-line bg-lw-ground p-3">
    <p className="m-0 text-xs text-lw-text-2"><span className="font-medium text-lw-text">{text(values, "bot") || "bot"}</span>{where && <> · {where}</>}</p>
    <p className="m-0 mt-1 whitespace-pre-wrap break-words">{text(values, "text")}</p>
    {buttons.length > 0 && <div className="mt-2 flex flex-wrap gap-2">
      {buttons.map((button, i) => <button key={i} type="button" disabled title="A preview: nothing is sent"
        className="min-h-8 cursor-not-allowed rounded-md border border-lw-line-strong bg-lw-surface px-3 text-xs text-lw-text-2 opacity-70">{text(button, "label") || text(button, "value")}</button>)}
    </div>}
  </div>
}

// EffectPreview is what an effect sends: a chat message as one, anything
// else as its values.
function EffectPreview({ effect, values, secrets }: { effect: string; values: Values; secrets: string[] }) {
  if (effect === "chat.message.send") return <ChatPreview values={values} />
  const entries = Object.entries(values).filter(([, value]) => value !== "" && value !== null && value !== undefined)
  if (entries.length === 0) return <p className="m-0 text-lw-faint">Nothing to show</p>
  return <ValueList values={entries} secrets={secrets} clamp />
}

function Side({ label, children }: { label: string; children: ReactNode }) {
  return <div role="group" aria-label={label} className="min-w-0">
    <h4 className="m-0 mb-1 text-xs font-medium text-lw-text-2">{label}</h4>
    {children}
  </div>
}

function CapturedItem({ step, captured, secrets }: { step: WorkflowStepRun; captured: CapturedStepEffect; secrets: string[] }) {
  const title = step.title || step.step_id
  const primary = captured.primary
  const sentLabel = primary ? `Sent by ${primary.run_id}` : "Sent by the primary"
  return <article aria-label={title} className="border-t border-lw-line px-4 py-3 first:border-t-0">
    <header className="flex flex-wrap items-center gap-2">
      <h3 className="m-0 text-sm font-semibold">{title}</h3>
      <CapturedBadge />
      <span className="font-lw-mono text-xs text-lw-faint">{captured.effect}{captured.provider && <> · {captured.provider}</>}</span>
    </header>
    <div className="mt-2 grid gap-3 md:grid-cols-2">
      <Side label="Would have sent"><EffectPreview effect={captured.effect} values={asValues(captured.payload)} secrets={secrets} /></Side>
      <Side label={sentLabel}>
        {primary && primary.status === "succeeded"
          ? <EffectPreview effect={captured.effect} values={asValues(parseJSON(primary.resolved_inputs_json))} secrets={secrets} />
          : <p className="m-0 text-lw-text-2">{primary ? `The primary's step is ${primary.status.replaceAll("_", " ")}: it sent nothing yet.` : "No primary run to compare with."}</p>}
      </Side>
    </div>
  </article>
}

// CapturedEffects lists the run's captured steps (a trial's), each beside
// the primary's real one: a card over the graph, or a section of the list.
export function CapturedEffects({ view, secrets, card }: { view: WorkflowRunView; secrets: string[]; card?: { folded: boolean; onFold: () => void } }) {
  const steps = (view.steps ?? []).filter(step => step.captured)
  if (steps.length === 0) return null
  const items = <div className={cn(card ? "max-h-[60vh] overflow-y-auto" : "overflow-hidden rounded-xl border border-lw-line bg-lw-surface")}>
    {steps.map(step => <CapturedItem key={step.path ?? step.step_id} step={step} captured={step.captured!} secrets={secrets} />)}
  </div>
  if (card) return <DockCard label="Captured effects" folded={card.folded} onFold={card.onFold}
    heading={<h2 className={cardTitle}>Captured effects<span className="font-normal tabular-nums text-lw-text-2">{steps.length}</span></h2>}>{items}</DockCard>
  return <section aria-label="Captured effects" className="mt-7">
    <h2 className="mb-2 text-base font-semibold">Captured effects</h2>
    {items}
  </section>
}

// TrialRefusals say what a trial's step's agents were refused without
// asking (LEG-921).
export function TrialRefusals({ lines }: { lines?: string[] | null }) {
  if (!lines || lines.length === 0) return null
  return <div><h3 className="mb-1 text-xs text-lw-text-2">Refused without asking</h3>
    <ul className="m-0 list-none space-y-0.5 p-0 text-lw-needs">{lines.map((line, i) => <li key={i} className="break-words">{line}</li>)}</ul>
  </div>
}
