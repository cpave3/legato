import { createElement, useState } from "react"
import { Bell, BellOff, Eye, EyeOff, FolderInput, Info, Network, Pencil, RefreshCw, RotateCw, ScanSearch, Shield, Skull, Sparkles, Unplug, UserRound } from "lucide-react"
import { canBeNative } from "../lib/agentKind"
import type { SandboxSwitch } from "../lib/agentReload"
import type { AgentMenuEntry } from "../lib/agentMenu"

interface TerminalMenuOptions {
  agentKind?: string
  onUpgradeChimera?: () => Promise<void>
  onRename?: () => void
  // Opens the dialog that puts the agent in a group.
  onMoveToGroup?: () => void
  // Opens the dialog that shows what Legato knows about the agent.
  onShowInfo?: () => void
  onRefresh: () => void
  onDetectPrompt: () => void
  onTogglePromptDetection: () => void
  promptDetectionEnabled: boolean
  ntfyConfigured?: boolean
  notifyEnabled?: boolean
  onToggleNotify?: () => void
  // Stops the agent and starts it again, resuming its conversation. Absent
  // for an agent a swarm or a workflow runs.
  onReload?: () => void
  // Reloads it on the other side of the sandbox. Absent where there is no
  // sandbox to switch.
  switchSandbox?: SandboxSwitch
  // Reloads it with or without the host network for its containers. Absent
  // where there is no Docker in its sandbox.
  switchHostNetwork?: SandboxSwitch
  // Resumes its conversation on another Claude account. Absent where there
  // is no other account, or for an agent that is not Claude Code.
  switchAccount?: SandboxSwitch
  onDisconnect: () => void
  onKill: () => void
}

const icon = (component: typeof Bell) => createElement(component, { size: 12 })

// What can be done with an agent Legato drives through its terminal, as the
// entries of its More actions menu, and why the last upgrade to the native
// panel failed.
export function useTerminalMenu(options: TerminalMenuOptions): { entries: AgentMenuEntry[]; upgradeError: string } {
  const [upgradePending, setUpgradePending] = useState(false)
  const [upgradeError, setUpgradeError] = useState("")
  const { agentKind, onUpgradeChimera } = options

  const entries: AgentMenuEntry[] = []
  if (options.onRename) entries.push({ label: "Rename", icon: icon(Pencil), onSelect: options.onRename })
  if (options.onMoveToGroup) entries.push({ label: "Move to group…", icon: icon(FolderInput), onSelect: options.onMoveToGroup })
  if (options.onShowInfo) entries.push({ label: "Agent info", icon: icon(Info), onSelect: options.onShowInfo })
  if (canBeNative(agentKind) && onUpgradeChimera) {
    entries.push({
      label: upgradePending ? "Upgrading…" : agentKind === "chimera" ? "Upgrade to native Chimera" : "Upgrade to native panel",
      icon: icon(Sparkles),
      disabled: upgradePending,
      onSelect: () => {
        setUpgradeError("")
        setUpgradePending(true)
        return onUpgradeChimera()
          .catch((error: unknown) => setUpgradeError(error instanceof Error ? error.message : String(error)))
          .finally(() => setUpgradePending(false))
      },
    })
  }
  entries.push(
    { label: "Refresh terminal", icon: icon(RefreshCw), onSelect: options.onRefresh },
    { label: "Re-detect prompt", icon: icon(ScanSearch), onSelect: options.onDetectPrompt },
    {
      label: options.promptDetectionEnabled ? "Disable prompt detection" : "Enable prompt detection",
      icon: icon(options.promptDetectionEnabled ? EyeOff : Eye),
      onSelect: options.onTogglePromptDetection,
    },
  )
  if (options.ntfyConfigured && options.onToggleNotify) {
    entries.push({ label: options.notifyEnabled ? "Disable notify" : "Enable notify", icon: icon(options.notifyEnabled ? Bell : BellOff), onSelect: options.onToggleNotify })
  }
  if (options.onReload) {
    entries.push({ label: "Reload agent", icon: icon(RotateCw), onSelect: options.onReload })
  }
  if (options.switchSandbox) {
    entries.push({ label: options.switchSandbox.label, icon: icon(Shield), onSelect: options.switchSandbox.onSelect })
  }
  if (options.switchHostNetwork) {
    entries.push({ label: options.switchHostNetwork.label, icon: icon(Network), onSelect: options.switchHostNetwork.onSelect })
  }
  if (options.switchAccount) {
    entries.push({ label: options.switchAccount.label, icon: icon(UserRound), onSelect: options.switchAccount.onSelect })
  }
  entries.push(
    { label: "Disconnect", icon: icon(Unplug), onSelect: options.onDisconnect },
    { label: "Kill agent", icon: icon(Skull), onSelect: options.onKill, danger: true },
  )
  return { entries, upgradeError }
}
