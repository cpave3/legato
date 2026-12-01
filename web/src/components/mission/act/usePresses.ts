import { useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { queryKeys } from "../../../lib/query"
import { actOn, takeBackAct } from "../../../lib/workActs"
import { WorkItemsError, type WorkDecision, type WorkItem, type WorkWaiting } from "../../../lib/workItems"
import type { Acts } from "./useActs"

// How a decision's last press went; moved until its item, as of asOf, is read
// again.
type Said = ReturnType<Acts["said"]> & { asOf?: string }

// What changed as a decision was pressed, until the operator has read it.
export interface Moved { taskId: string; key: string; text: string }

const keyOf = (item: WorkItem, decision: WorkDecision) => `${item.task_id} ${decision.id}`
const words = (cause: unknown) => cause instanceof Error ? cause.message : String(cause)
const noLonger = (cause: unknown) => cause instanceof WorkItemsError && cause.status === 409 && cause.item !== undefined

// useSaid keeps how presses went, and what changed under them.
function useSaid() {
  const [all, setAll] = useState<Record<string, Said>>({})
  const [moved, setMoved] = useState<Moved[]>([])
  const say = (item: WorkItem, decision: WorkDecision, said: Said) => setAll((was) => ({ ...was, [keyOf(item, decision)]: said }))
  const read = (taskId: string) => setMoved((was) => was.filter((each) => each.taskId !== taskId))
  const refused = (item: WorkItem, decision: WorkDecision, cause: unknown) => {
    if (!noLonger(cause)) return say(item, decision, { error: words(cause) })
    say(item, decision, { moved: words(cause), asOf: item.as_of })
    setMoved((was) => [...was, { taskId: item.task_id, key: item.key, text: words(cause) }])
  }
  const said: Acts["said"] = (item, decision) => {
    const { moved: why, asOf, ...rest } = all[keyOf(item, decision)] ?? {}
    return { ...rest, moved: asOf === item.as_of ? why : undefined }
  }
  return { say, refused, read, said, moved }
}

// usePresses presses decisions, each once at a time, and says how it went. A
// press changes no row: what it read does, as the engine works it out.
export function usePresses(off: boolean) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const { say, refused, read, said, moved } = useSaid()
  const busy = useRef(new Set<string>())
  const offNow = useRef(off)
  useEffect(() => { offNow.current = off }, [off])
  const readAgain = () => { void client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) }) }

  const press: Acts["press"] = async (item, decision, how) => {
    const key = keyOf(item, decision)
    if (offNow.current || busy.current.has(key)) return { held: false }
    busy.current.add(key)
    say(item, decision, { busy: true })
    read(item.task_id)
    try {
      const acted = await actOn(baseUrl, item, decision, how)
      say(item, decision, {})
      return { held: true, waiting: acted?.decision.waiting }
    } catch (cause) {
      refused(item, decision, cause)
      return { held: false }
    } finally {
      busy.current.delete(key)
      readAgain()
    }
  }

  // takeBack is of a press whose choice was not made. One that cannot be taken
  // back waits its ten minutes out.
  const takeBack = async (item: WorkItem, waiting?: WorkWaiting) => {
    if (waiting) await takeBackAct(baseUrl, item.task_id, waiting.id).catch((cause: unknown) => { console.warn("Could not take the press back:", cause) })
  }

  const take: Acts["take"] = async (item, decision, choice, call) => {
    const { held, waiting } = await press(item, decision, { choice })
    if (!held) return false
    try {
      if (offNow.current) throw new Error("This is off until Legato works out states again.")
      await call()
      return true
    } catch (cause) {
      say(item, decision, { error: words(cause) })
      await takeBack(item, waiting)
      return false
    } finally {
      readAgain()
    }
  }

  const refuse: Acts["refuse"] = (item, decision) => say(item, decision, { refused: true })
  return { press, take, refuse, read, said, moved }
}
