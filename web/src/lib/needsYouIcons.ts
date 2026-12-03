import {
  AlertTriangle, Bell, CheckCircle, CircleHelp, CirclePause, DoorOpen, FileText, GitMerge, GitPullRequest,
  Hourglass, House, LayoutDashboard, Server, TimerOff, ListChecks, MessageSquare, ShieldCheck, SquareTerminal, XOctagon, type LucideIcon,
} from "lucide-react"
import type { NeedsYouKind, NeedsYouTone } from "./needsYou"

// Each kind of Attention item has its own icon, so colour is never the only
// cue, and each tone its colours.
export const kindIcons: Record<NeedsYouKind, LucideIcon> = {
  approval: ShieldCheck,
  action: SquareTerminal,
  question: CircleHelp,
  done: CheckCircle,
  other: MessageSquare,
  waiting: Hourglass,
  error: XOctagon,
  failed: AlertTriangle,
  gate: DoorOpen,
  plan: ListChecks,
  design: LayoutDashboard,
  review: GitPullRequest,
  merge: GitMerge,
  legato: Bell,
  brief: FileText,
  stopped: CirclePause,
  stalled: TimerOff,
  home: House,
  away: Server,
  alert: AlertTriangle,
}

export const toneClass: Record<NeedsYouTone, string> = {
  needs: "bg-lw-needs-soft text-lw-needs",
  question: "bg-lw-accent-soft text-lw-accent-text",
  error: "bg-lw-error-soft text-lw-error",
  done: "bg-lw-done-soft text-lw-done",
  plain: "bg-lw-idle-soft text-lw-text-2",
}

// An entry's card; marked is the one in view.
export const entryCard = (marked: boolean) => `flex flex-col gap-2 rounded-[10px] border p-3 ${marked ? "border-lw-accent-ring bg-lw-accent-soft/40" : "border-lw-line bg-lw-surface"}`
