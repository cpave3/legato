import { cn } from "../../lib/utils"

// The keys a board dialog answers to, each with what it does: [key, what].
export function KeyHints({ hints, className }: { hints: [string, string][]; className?: string }) {
  return (
    <p className={cn("m-0 flex flex-wrap gap-x-3 gap-y-1 text-xs text-lw-text-2", className)}>
      {hints.map(([key, what]) => (
        <span key={key}><kbd className="rounded-sm bg-lw-raised px-1 font-lw-mono text-lw-text">{key}</kbd> {what}</span>
      ))}
    </p>
  )
}
