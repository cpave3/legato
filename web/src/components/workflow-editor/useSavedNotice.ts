import { useEffect, useMemo, useState } from "react"
import { useLocation } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import type { useWorkflows } from "../../hooks/useWorkflow"
import { setWorkflowTrigger } from "../../lib/workflow"
import { reasonText } from "../../lib/nativeAgentView"

export type TurningOn = "ask" | "busy" | "done" | null

export type SavedNotice = ReturnType<typeof useSavedNotice>

// useSavedNotice is Saved · paused · Turn on (LEG-509): after a save, a
// trigger this Legato has paused is named, with a way to switch it on. It
// also answers the workflow's trigger states here.
export function useSavedNotice(workflows: ReturnType<typeof useWorkflows>, name: string, editing: boolean, setError: (message: string) => void) {
  const { baseUrl } = useServer()
  const location = useLocation()
  // Create goes on to this editor on the same page, which then only sees a
  // new location: its saved state says so.
  const savedByNavigation = Boolean((location.state as { saved?: boolean } | null)?.saved)
  const [saved, setSaved] = useState(savedByNavigation)
  useEffect(() => { if (savedByNavigation) setSaved(true) }, [savedByNavigation, location.key])
  const [turningOn, setTurningOn] = useState<TurningOn>(null)
  const triggerStates = useMemo(() => workflows.data?.trigger_states?.[name] ?? [], [workflows.data, name])
  const pausedHere = useMemo(() => Object.fromEntries(triggerStates.map(state => [state.trigger, !state.enabled])), [triggerStates])
  const pausedTriggers = triggerStates.filter(state => !state.enabled).map(state => state.trigger)
  const turnOn = async () => {
    setTurningOn("busy")
    try {
      for (const trigger of pausedTriggers) await setWorkflowTrigger(baseUrl, name, trigger, true)
      await workflows.refresh?.()
      setTurningOn("done")
    } catch (reason) {
      setTurningOn(null)
      setError(reasonText(reason))
    }
  }
  return {
    triggerStates,
    pausedHere,
    pausedTriggers,
    // Shown on a file saved with a trigger paused, until dismissed, and
    // once the triggers are turned on.
    shown: saved && editing && (pausedTriggers.length > 0 || turningOn === "done"),
    turningOn,
    turnOn,
    ask: () => setTurningOn("ask"),
    notNow: () => setTurningOn(null),
    show: () => { setSaved(true); setTurningOn(null) },
    dismiss: () => { setSaved(false); setTurningOn(null) },
  }
}
