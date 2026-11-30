import { asOf, pullText, pullToneClass, type PullStatus } from "../lib/pullStatus"
import { useNow } from "../hooks/useNow"
import { cn } from "../lib/utils"

// AsOf says when what is shown of a pull request was read from GitHub.
export function AsOf({ readAt, className }: { readAt?: string; className?: string }) {
  const now = useNow(30_000)
  const text = asOf(readAt, now)
  if (!text) return null
  return <span title={`GitHub read ${new Date(readAt!).toLocaleString()}`} className={cn("text-lw-faint", className)}>{text}</span>
}

// PullState is where a pull request stands, in words: the verdict and
// everything its merge waits for, what is worth knowing besides, and when
// GitHub was read.
export function PullState({ status }: { status: PullStatus }) {
  return <span className="inline-flex flex-wrap items-baseline gap-x-1.5">
    <span className={pullToneClass(status.tone)}>{pullText(status)}</span>
    {status.notes?.map(note => <span key={note} className="text-lw-text-2">· {note}</span>)}
    <AsOf readAt={status.read_at} />
  </span>
}
