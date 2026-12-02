import { useLayoutEffect, useState, type RefObject } from "react"
import { isEditableTarget } from "../../hooks/useMacroHotkeys"
import type { AgentInfo } from "../../lib/agentWire"
import type { PromptBarHandle } from "../PromptBar"
import { nextSlot } from "../../lib/agentTasks"

// The Agents page's keys. Each is a layout effect, so a key works from the
// moment the agents are shown, not one turn later.

// The flag each modifier sets on a key event, by the modifier's own key.
const MODIFIERS = { Control: "ctrlKey", Alt: "altKey", Meta: "metaKey" } as const

function isModifierName(name: string): name is keyof typeof MODIFIERS {
  return name in MODIFIERS
}

function switchModifier(): string {
  const stored = localStorage.getItem("legato:switch-modifier")
  if (stored) return stored
  return /Mac|iPhone|iPad/.test(navigator.platform) ? "Alt" : "Control"
}

function isModifierActive(e: globalThis.KeyboardEvent): boolean {
  const modifier = switchModifier()
  return isModifierName(modifier) && e[MODIFIERS[modifier]]
}

function isModifierKey(e: globalThis.KeyboardEvent): boolean {
  const modifier = switchModifier()
  return isModifierName(modifier) && e.key === modifier
}

// Dictation to the selected agent: 'v' starts it and sends it, Escape cancels
// it, unless the person is typing.
export function useVoiceKeys(active: boolean, bar: RefObject<PromptBarHandle | null>) {
  useLayoutEffect(() => {
    if (!active) return
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      const target = e.target as HTMLElement
      if (target.tagName === "TEXTAREA" || target.tagName === "INPUT" || target.isContentEditable) return
      const recording = bar.current?.voiceIsRecording()
      if (e.key === "v" || e.key === "V") {
        e.preventDefault()
        if (recording) bar.current?.voiceSend()
        else bar.current?.voiceStart()
      } else if (e.key === "Escape" && recording) {
        e.preventDefault()
        bar.current?.voiceCancel()
      }
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [active, bar])
}

// The modifier and ` puts the next agent of the task in view in view. Says
// whether the key was `, which then switches nothing else.
function switchSlot(e: globalThis.KeyboardEvent, agents: AgentInfo[], selectedId: string | null, onSwitch: (taskId: string) => void): boolean {
  if (e.code !== "Backquote" && e.key !== "`") return false
  const next = nextSlot(agents, selectedId)
  if (next) {
    e.preventDefault()
    onSwitch(next)
  }
  return true
}

// Switching agents: the modifier and the agent's number in the list, or the
// modifier and ` for the next agent of the same task. Answers whether the
// modifier is held, which shows the numbers.
export function useAgentSwitchKeys({ agents, slotAgents = agents, listOrder, selectedId, onSwitch }: {
  // The agents the list shows, which the numbers switch between.
  agents: AgentInfo[]
  // Every agent the slot tabs may name, for the next-slot key: the list's
  // stage filter does not hide a task's other slots from it.
  slotAgents?: AgentInfo[]
  listOrder: (agents: AgentInfo[]) => AgentInfo[]
  selectedId: string | null
  onSwitch: (taskId: string) => void
}): boolean {
  const [modifierHeld, setModifierHeld] = useState(false)
  useLayoutEffect(() => {
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      if (!isModifierActive(e)) return
      setModifierHeld(true)
      if (switchSlot(e, slotAgents, selectedId, onSwitch)) return
      const digit = parseInt(e.key, 10)
      if (!(digit >= 1 && digit <= 9)) return
      e.preventDefault()
      const agent = listOrder(agents)[digit - 1]
      if (agent && agent.task_id !== selectedId) onSwitch(agent.task_id)
    }
    const onKeyUp = (e: globalThis.KeyboardEvent) => {
      if (isModifierKey(e)) setModifierHeld(false)
    }
    const onBlur = () => setModifierHeld(false)

    window.addEventListener("keydown", onKeyDown)
    window.addEventListener("keyup", onKeyUp)
    window.addEventListener("blur", onBlur)
    return () => {
      window.removeEventListener("keydown", onKeyDown)
      window.removeEventListener("keyup", onKeyUp)
      window.removeEventListener("blur", onBlur)
    }
  }, [agents, slotAgents, listOrder, selectedId, onSwitch])
  return modifierHeld
}

// e changes between the list and the ensemble, unless the key is being typed
// somewhere or a dialog is open.
export function useEnsembleKey(active: boolean, ensemble: boolean, showEnsemble: (show: boolean) => void) {
  useLayoutEffect(() => {
    if (!active) return
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.defaultPrevented || event.repeat || event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return
      if (event.key.toLowerCase() !== "e" || isEditableTarget(event.target)) return
      if (document.querySelector('[role="dialog"]')) return
      event.preventDefault()
      showEnsemble(!ensemble)
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [ensemble, active, showEnsemble])
}
