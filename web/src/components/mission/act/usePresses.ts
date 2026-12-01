import { useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { usePressStore, type Press } from "../../../lib/presses"
import { readWorkAgain } from "../../../lib/query"
import { actOn, takeBackAct } from "../../../lib/workActs"
import { WorkItemsError, type WorkDecision, type WorkItem, type WorkWaiting } from "../../../lib/workItems"
import type { Acts } from "./useActs"

// What changed as a decision was pressed, until the operator has read it.
export interface Moved { taskId: string; key: string; text: string }

const words = (cause: unknown) => cause instanceof Error ? cause.message : String(cause)
const noLonger = (cause: unknown) => cause instanceof WorkItemsError && cause.status === 409 && cause.item !== undefined

// useSaid is how presses went, wherever they were made, and what changed under
// those made here.
function useSaid() {
  const { baseUrl } = useServer()
  const store = usePressStore(useQueryClient())
  const [moved, setMoved] = useState<Moved[]>([])
  const keyOf = (item: WorkItem, decision: WorkDecision) => `${baseUrl} ${item.task_id} ${decision.id}`
  const say = (item: WorkItem, decision: WorkDecision, said: Press) => store.say(keyOf(item, decision), said)
  const read = (taskId: string) => setMoved((was) => was.filter((each) => each.taskId !== taskId))
  const refused = (item: WorkItem, decision: WorkDecision, cause: unknown) => {
    if (!noLonger(cause)) return say(item, decision, { error: words(cause) })
    say(item, decision, { moved: words(cause), asOf: item.as_of })
    setMoved((was) => [...was, { taskId: item.task_id, key: item.key, text: words(cause) }])
  }
  // moved is said until its item is read again.
  const said: Acts["said"] = (item, decision) => {
    const { moved: why, asOf, ...rest } = store.get(keyOf(item, decision))
    return { ...rest, moved: asOf === item.as_of ? why : undefined }
  }
  const begin = (item: WorkItem, decision: WorkDecision) => store.begin(keyOf(item, decision))
  const end = (item: WorkItem, decision: WorkDecision) => store.end(keyOf(item, decision))
  return { say, refused, read, said, moved, begin, end }
}

// usePresses presses decisions, each once at a time, and says how it went. A
// press changes no row: what it read does, as the engine works it out.
export function usePresses(off: boolean) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const { say, refused, read, said, moved, begin, end } = useSaid()
  const offNow = useRef(off)
  useEffect(() => { offNow.current = off }, [off])
  const readAgain = () => { void readWorkAgain(client, baseUrl) }

  // once runs for a decision alone, busy until all of it is done and said.
  const once = async <T,>(item: WorkItem, decision: WorkDecision, refusal: T, run: () => Promise<T>): Promise<T> => {
    if (offNow.current || !begin(item, decision)) return refusal
    read(item.task_id)
    try {
      return await run()
    } finally {
      end(item, decision)
      readAgain()
    }
  }

  const send = async (item: WorkItem, decision: WorkDecision, how: Parameters<Acts["press"]>[2]) => {
    try {
      const acted = await actOn(baseUrl, item, decision, how)
      return { held: true, waiting: acted?.decision.waiting }
    } catch (cause) {
      refused(item, decision, cause)
      return { held: false }
    }
  }

  const press: Acts["press"] = (item, decision, how) => once(item, decision, { held: false }, async () => {
    const sent = await send(item, decision, how)
    if (sent.held) say(item, decision, {})
    return sent
  })

  // takeBack is of a press whose choice was not made. One that cannot be taken
  // back waits its ten minutes out.
  const takeBack = async (item: WorkItem, waiting?: WorkWaiting) => {
    if (waiting) await takeBackAct(baseUrl, item.task_id, waiting.id).catch((cause: unknown) => { console.warn("Could not take the press back:", cause) })
  }

  const take: Acts["take"] = (item, decision, choice, call) => once(item, decision, false, async () => {
    const { held, waiting } = await send(item, decision, { choice })
    if (!held) return false
    try {
      if (offNow.current) throw new Error("This is off until Legato works out states again.")
      await call()
      say(item, decision, {})
      return true
    } catch (cause) {
      await takeBack(item, waiting)
      say(item, decision, { error: words(cause) })
      return false
    }
  })

  return { press, take, read, said, moved }
}
