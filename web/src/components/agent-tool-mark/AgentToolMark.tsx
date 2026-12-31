import { Bot, Gauge, SquareTerminal } from "lucide-react"
import type { ComponentType, ReactNode, SVGProps } from "react"
import { agentKindLabel, agentKindMark, type AgentMark } from "../../lib/agentKind"
import { cn } from "../../lib/utils"
import { AntigravityMark, ChimeraMark, ClaudeMark, CodexMark, PiMark } from "./marks"

type Draw = ComponentType<SVGProps<SVGSVGElement>>

// How each mark is drawn and the ink it takes. The vendor marks keep their
// own colours; Codex's one-colour mark takes the text, Chimera's the accent,
// and the neutral icons the secondary text.
const marks: Record<AgentMark, { draw: Draw; ink: string; icon?: boolean }> = {
  claude: { draw: ClaudeMark, ink: "" },
  codex: { draw: CodexMark, ink: "text-lw-text" },
  antigravity: { draw: AntigravityMark, ink: "" },
  chimera: { draw: ChimeraMark, ink: "text-lw-accent-text" },
  pi: { draw: PiMark, ink: "text-lw-text" },
  terminal: { draw: SquareTerminal, ink: "text-lw-text-2", icon: true },
  bot: { draw: Bot, ink: "text-lw-text-2", icon: true },
}

interface MarkBoxProps {
  mark: AgentMark | "default"
  draw: Draw
  ink: string
  icon?: boolean
  // Sets the box's size; 16px unless it says otherwise.
  className?: string
}

// A fixed square, so every mark sits on one line whatever its shape. A
// lucide icon is drawn a little inside it, as its own grid leaves room.
function MarkBox({ mark, draw: Draw, ink, icon, className }: MarkBoxProps) {
  return (
    <span aria-hidden="true" data-agent-mark={mark} className={cn("inline-flex size-4 shrink-0 items-center justify-center", ink, className)}>
      <Draw className={icon ? "size-[87.5%]" : "size-full"} {...(icon ? { strokeWidth: 2 } : {})} />
    </span>
  )
}

// AgentToolMark draws an agent tool's mark, by its adapter name, from the
// registry in lib/agentKind.ts: never by a name of its own. It is decoration
// beside the tool's name, so it is hidden from assistive technology.
export function AgentToolMark({ kind, className }: { kind: string | undefined; className?: string }) {
  const mark = agentKindMark(kind)
  return <MarkBox mark={mark} {...marks[mark]} className={className} />
}

// The choice that names no tool: the usage profile decides.
export function DefaultAgentMark({ className }: { className?: string }) {
  return <MarkBox mark="default" draw={Gauge} ink="text-lw-text-2" icon className={className} />
}

// AgentSelectFrame leads a select of agent tools with the chosen tool's mark,
// since a select's own list cannot hold images, and pads the select to make
// room for it. Nothing chosen, no mark.
export function AgentSelectFrame({ kind, className, children }: { kind: string; className?: string; children: ReactNode }) {
  return (
    <span className={cn("relative block", kind && "[&>select]:pl-9", className)}>
      {kind && <AgentToolMark kind={kind} className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2" />}
      {children}
    </span>
  )
}

// AgentToolLogo is an agent tool's mark where it stands for the tool, with
// no name beside it: the agent sidebar's rows (LEG-1049). Unlike
// AgentToolMark it names itself, to assistive technology and in a tooltip.
// Its square is fixed, so the IDs after it line up whatever the mark's shape,
// and a tool with no logo of its own takes the same square with its neutral
// icon.
export function AgentToolLogo({ kind }: { kind: string | undefined }) {
  const label = agentKindLabel(kind)
  return (
    <span role="img" aria-label={label} title={label} data-agent-tool-logo={agentKindMark(kind)} className="inline-flex size-3.5 shrink-0 items-center justify-center">
      <AgentToolMark kind={kind} className="size-full" />
    </span>
  )
}
