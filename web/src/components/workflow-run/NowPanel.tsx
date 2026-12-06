// The Now panel's frame, and a step's error as the panel shows it.
import { useContext, type ReactNode } from "react"
import { toneGlyph, toneText } from "../../lib/workflowTones"
import type { Tone } from "../../lib/workflowView"
import { cn } from "../../lib/utils"
import { DockCard } from "../workflow-canvas/DockCard"
import { cardLook, redact } from "../workflow-canvas/canvasStyles"
import { NowFold } from "./nowState"

export function NowPanel({ tone, heading, children, actions }: { tone: Tone; heading: ReactNode; children?: ReactNode; actions?: ReactNode }) {
  const fold = useContext(NowFold)
  const glyph = <span aria-hidden="true" className={toneText[tone]}>{toneGlyph[tone]}</span>
  if (fold) return <DockCard label="Now" tone={tone} folded={fold.folded} onFold={fold.toggle}
    heading={<h2 className="flex items-start gap-2 py-1 text-sm font-semibold leading-snug">{glyph}{heading}</h2>}>
    {(children || actions) && <div className="px-4 pb-4 pl-10">
      {children && <div className="text-body-dense text-lw-text-2">{children}</div>}
      {actions && <div className="mt-3 flex flex-wrap items-center gap-2">{actions}</div>}
    </div>}
  </DockCard>
  return <section aria-label="Now" className={cn("mt-5 rounded-xl border p-4", cardLook[tone])}>
    <h2 className="flex items-center gap-2 text-base font-semibold">{glyph}{heading}</h2>
    {children && <div className="mt-1 text-body-dense text-lw-text-2">{children}</div>}
    {actions && <div className="mt-3 flex flex-wrap items-center gap-2">{actions}</div>}
  </section>
}

// ErrorBlock is a step's or a run's error, as it was written, secrets hidden.
export function ErrorBlock({ error, secrets }: { error: string; secrets: string[] }) {
  return <p className="mt-1 whitespace-pre-wrap break-words rounded-lg bg-[var(--theme-surface,rgba(0,0,0,0.25))] px-2.5 py-2 font-lw-mono text-xs text-lw-danger">{redact(error, secrets)}</p>
}
