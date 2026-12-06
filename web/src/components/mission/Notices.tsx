import { sourceNotice } from "../../lib/mission"
import type { WorkSource } from "../../lib/workItems"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
import type { Retry } from "../../hooks/useAnswered"

const notice = "m-0 flex flex-wrap items-center gap-x-3.5 gap-y-1.5 rounded-lg border px-3.5 py-2.5 text-body-dense text-lw-text"

// Behind says since when each source that is past its budget is.
export function Behind({ sources, names, now }: { sources: WorkSource[]; names: Record<string, string>; now: number }) {
  return sources.map((source) => {
    const { title, detail } = sourceNotice(source, now, names)
    return <p key={`${source.name}:${source.of ?? ""}`} role="status" className={cn(notice, "border-lw-needs/50 bg-lw-needs-soft")}><b className="font-semibold">{title}</b><span>{detail}</span></p>
  })
}

// Stopped says nothing shown is current, and asks again.
export function Stopped({ title, detail, onRetry, busy }: { title: string; detail: string } & Retry) {
  return (
    <div role="alert" className={cn(notice, "border-lw-error/50 bg-lw-error-soft")}>
      <b className="font-semibold">{title}</b><span className="min-w-0 break-words">{detail}</span>
      <Button variant="outline" size="sm" className="ml-auto max-md:min-h-11" data-keep="retry" aria-disabled={busy} aria-busy={busy} onClick={() => { if (!busy) onRetry() }}>Try again</Button>
    </div>
  )
}
