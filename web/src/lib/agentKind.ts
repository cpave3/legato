// The agent tools Legato launches, by adapter name: the name each is shown
// under, the binary it runs as, and the color that sets it apart in a list.
interface AgentKind {
  label: string
  binary?: string
  tone: string
}

const neutralTone = "border-lw-line bg-lw-raised text-lw-text-2"

const agentKinds: Record<string, AgentKind> = {
  "claude-code": { label: "Claude Code", binary: "claude", tone: "border-lw-needs/40 bg-lw-needs-soft text-lw-needs" },
  chimera: { label: "Chimera", binary: "chimera", tone: "border-lw-accent/40 bg-lw-accent-soft text-lw-accent-text" },
  codex: { label: "Codex", binary: "codex", tone: "border-lw-done/40 bg-lw-done-soft text-lw-done" },
  // The pane runs Legato's ACP bridge, not agy: the binary is legato.
  antigravity: { label: "Antigravity", binary: "legato", tone: "border-lw-live/40 bg-lw-live-soft text-lw-live" },
  shell: { label: "Shell", tone: neutralTone },
}

// A session with no adapter is a plain shell; an adapter this build does not
// know keeps its own name so it is never shown as something it is not.
function resolve(kind: string | undefined): AgentKind {
  if (!kind) return agentKinds.shell
  return agentKinds[kind] ?? { label: kind, tone: neutralTone }
}

export function agentKindLabel(kind: string | undefined): string {
  return resolve(kind).label
}

// accountLabel names the Claude account an agent launched with: its label,
// else its name, and "Default account" for the default login ("default").
// No account shows nothing (LEG-715).
export function accountLabel(account: string | undefined, label?: string): string {
  if (!account) return ""
  if (account === "default") return "Default account"
  return label || account
}

// agentToolLabel names the tool an agent runs and the engram it runs as:
// "Claude Code · hestia". No engram shows nothing more.
export function agentToolLabel(kind: string | undefined, engram: string | undefined): string {
  const label = agentKindLabel(kind)
  return engram ? `${label} · ${engram}` : label
}

export function agentKindTone(kind: string | undefined): string {
  return resolve(kind).tone
}

// The agent tools Legato can drive through a native endpoint beside their
// terminal: Chimera serves one itself, the others through Legato's bridges.
const nativeKinds = new Set(["chimera", "claude-code", "codex", "antigravity"])

export function canBeNative(kind: string | undefined): boolean {
  return kind !== undefined && nativeKinds.has(kind)
}

// The name the native panel's wording uses for the tool it shows. The panel
// was Chimera's first, so a session that names no tool is one.
export function nativeToolName(kind: string | undefined): string {
  return kind ? agentKindLabel(kind) : "Chimera"
}

// Whether the pane's foreground process is the agent tool itself. When it is
// not (a shell after the tool exited, an editor), the process is worth naming.
export function isAgentToolInForeground(kind: string | undefined, command: string | undefined): boolean {
  const binary = resolve(kind).binary
  if (!binary || !command) return false
  const executable = command.trim().split(/\s+/)[0] ?? ""
  return executable.split("/").pop() === binary
}
