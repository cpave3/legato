import type { ReactNode } from "react"
import { ChevronDown, LoaderCircle } from "lucide-react"
import { cn } from "../../lib/utils"
import type { ShippingLoop } from "../../lib/shipping"
import { loopHistory, passBoxes, passLabel, readySteps, stackLayers, type PassBox, type ShippingStatus, type ShippingTone, type StepState } from "../../lib/shippingStatus"

// The parts of a Shipping row (LEG-788): its state chip, the passes, the
// steps left before ready, the history of the passes, and a stack's layers.

const chipTones: Record<ShippingTone, string> = {
  needs: "bg-lw-needs-soft text-lw-needs",
  ready: "bg-lw-live-soft text-lw-live",
  agent: "bg-lw-accent-soft text-lw-accent-text",
  fail: "bg-lw-error-soft text-lw-error",
  wait: "bg-lw-idle-soft text-lw-text",
  merged: "bg-lw-done-soft text-lw-done",
}

export function ToneChip({ tone, glyph, busy, small, children }: { tone: ShippingTone; glyph?: string; busy?: boolean; small?: boolean; children: ReactNode }) {
  return <span className={cn("inline-flex max-w-full shrink-0 items-center gap-1.5 rounded-md font-medium", small ? "px-1.5 py-px text-[11px] leading-[15px]" : "px-2 py-0.5 text-xs", chipTones[tone])}>
    {busy ? <LoaderCircle size={12} aria-hidden="true" className="shrink-0 animate-spin motion-reduce:animate-none" /> : glyph && <span aria-hidden="true">{glyph}</span>}
    <span className="truncate">{children}</span>
  </span>
}

export function StatusChip({ status }: { status: ShippingStatus }) {
  return <ToneChip tone={status.tone} glyph={status.glyph} busy={status.busy}>{status.label}</ToneChip>
}

// WhyLine is why a row is not ready, and who acts next.
export function WhyLine({ status, why = true }: { status: ShippingStatus; why?: boolean }) {
  return <>
    {why && <p className="m-0 mt-2 break-words text-sm font-medium text-lw-text">{status.why}</p>}
    {status.next && <p className="m-0 mt-0.5 break-words text-[13px] leading-[18px] text-lw-text-2">{status.who && <span className="font-medium text-lw-text">{status.who} </span>}{status.next}</p>}
  </>
}

const boxLooks: Record<PassBox["kind"], string> = {
  ok: "bg-lw-live-soft text-lw-live",
  find: "bg-lw-needs-soft text-lw-needs",
  now: "bg-lw-accent-soft text-lw-accent-text ring-1 ring-inset ring-lw-accent",
  off: "ring-1 ring-inset ring-lw-track-off",
  unable: "bg-lw-track-off text-lw-text-2",
}

function boxWords(box: PassBox, n: number): string {
  switch (box.kind) {
    case "ok": return `Pass ${n}: approved`
    case "find": return `Pass ${n}: ${box.count} findings`
    case "now": return `Pass ${n}: under way`
    case "unable": return `Pass ${n}: could not finish`
    case "off": return `Pass ${n}: not run`
  }
}

// PassTrack is a box per pass, then those the loop may still run.
export function PassTrack({ loop }: { loop: ShippingLoop }) {
  const boxes = passBoxes(loop)
  const label = passLabel(loop)
  return <div className="min-w-0">
    <p className="m-0 text-xs text-lw-text-2">{label}</p>
    {boxes.length > 0 && <ol aria-label="Passes" className="m-0 mt-1.5 flex list-none gap-1 p-0">
      {boxes.map((box, i) => <li key={i} title={boxWords(box, i + 1)} aria-label={boxWords(box, i + 1)}
        className={cn("flex h-[22px] min-w-[22px] flex-1 items-center justify-center rounded font-lw-mono text-[11px] font-medium", boxLooks[box.kind])}>
        {box.kind === "ok" ? "✓" : "count" in box && box.count > 0 ? box.count : ""}
      </li>)}
    </ol>}
  </div>
}

const stepLooks: Record<StepState, { text: string; mark: string }> = {
  done: { text: "text-lw-text-2", mark: "bg-lw-live" },
  now: { text: "font-medium text-lw-text", mark: "ring-2 ring-inset ring-lw-text" },
  bad: { text: "font-medium text-lw-error", mark: "bg-lw-error" },
  you: { text: "font-medium text-lw-needs", mark: "bg-lw-needs" },
  "": { text: "text-lw-text-2", mark: "ring-[1.5px] ring-inset ring-lw-track-off" },
}

const stepWords: Record<StepState, string> = { done: "done", now: "under way", bad: "failing", you: "yours", "": "to come" }

// ReadyPath is what is left between now and ready.
export function ReadyPath({ loop }: { loop: ShippingLoop }) {
  return <ol aria-label="Left before ready" className="m-0 mt-2.5 flex list-none flex-wrap items-center gap-y-1 p-0 text-xs">
    {readySteps(loop).map((step, i) => <li key={step.label} className={cn("inline-flex items-center gap-1.5", stepLooks[step.state].text)}>
      {i > 0 && <span aria-hidden="true" className="mx-1.5 h-px w-3 bg-lw-track-off" />}
      <span aria-hidden="true" className={cn("size-2.5 shrink-0 rounded-full", stepLooks[step.state].mark)} />
      {step.label}<span className="sr-only">: {stepWords[step.state]}</span>
    </li>)}
  </ol>
}

const historyMarks = { ok: "bg-lw-live", find: "bg-lw-needs", back: "bg-lw-text-2", now: "bg-lw-accent" }

const clockOf = (at?: string) => {
  if (!at) return ""
  const date = new Date(at)
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
}

// HistoryToggle opens the loop's history: its passes and what moved between
// them, so a new approval or a step back to draft is explained.
export function HistoryToggle({ loop, open, controls, onToggle }: { loop: ShippingLoop; open: boolean; controls: string; onToggle: () => void }) {
  if (loopHistory(loop).length === 0) return null
  return <button type="button" aria-expanded={open} aria-controls={controls} onClick={onToggle}
    className="mt-1.5 inline-flex min-h-7 items-center gap-1 text-xs text-lw-link hover:underline max-md:min-h-11">
    History <ChevronDown size={14} aria-hidden="true" className={cn("transition-transform motion-reduce:transition-none", open && "rotate-180")} />
  </button>
}

// HistoryList is the history, across the row.
export function HistoryList({ loop, id }: { loop: ShippingLoop; id: string }) {
  return <ol id={id} aria-label="History" className="col-span-full m-0 mt-2.5 list-none border-t border-lw-line p-0 pt-2.5">
    {loopHistory(loop).map((entry, i) => <li key={i} className="relative grid grid-cols-[3.25rem_minmax(0,1fr)] gap-x-3 py-1 pl-4 text-[13px] leading-[18px] md:grid-cols-[3.25rem_4.75rem_minmax(0,1fr)]">
      <span aria-hidden="true" className={cn("absolute left-0.5 top-2.5 size-[7px] rounded-full", historyMarks[entry.kind])} />
      <span className="font-lw-mono text-xs text-lw-text-2">{clockOf(entry.at)}</span>
      <span className="font-lw-mono text-xs text-lw-link max-md:col-start-2">{entry.head}</span>
      <span className="min-w-0 break-words text-lw-text max-md:col-start-2">{entry.text}{entry.because && <span className="block text-xs text-lw-text-2">{entry.because}</span>}</span>
    </li>)}
  </ol>
}

// Stack is a stack's layers in merge order, what each waits on, and whether
// the stack can merge.
export function Stack({ loop }: { loop: ShippingLoop }) {
  const stack = stackLayers(loop)
  if (!stack) return null
  return <div className="col-span-full mt-2.5">
    <ol aria-label="Stack, in merge order" className="m-0 list-none overflow-hidden rounded-lg border border-lw-line bg-lw-ground p-0">
      {stack.layers.map((layer, i) => <li key={layer.number}
        className={cn("grid grid-cols-[1.125rem_3rem_minmax(0,1fr)] items-center gap-x-2.5 gap-y-1 border-t border-lw-line px-3 py-2 text-[13px] first:border-t-0 md:grid-cols-[1.375rem_3.5rem_minmax(0,1fr)_auto]",
          layer.tone === "fail" && "bg-lw-error-soft/60")}>
        <span className="text-center font-lw-mono text-[11px] text-lw-text-2">{i + 1}</span>
        <a href={layer.url} target="_blank" rel="noreferrer" className="font-lw-mono text-lw-link underline">#{layer.number}</a>
        <span className="min-w-0 truncate text-lw-text" title={layer.title}>{layer.title || `Pull request #${layer.number}`}</span>
        <span className="col-start-3 justify-self-start md:col-start-auto"><ToneChip small tone={layer.tone}>{layer.label}</ToneChip></span>
        {layer.note && <span className="col-start-3 -mt-0.5 text-xs text-lw-text-2 md:col-[3/5]">{layer.note}</span>}
      </li>)}
    </ol>
    <p className="m-0 mt-2 text-xs text-lw-text-2">{stack.verdict}</p>
  </div>
}
