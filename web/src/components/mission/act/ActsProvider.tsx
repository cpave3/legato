import { useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../../hooks/useServer"
import { decisionHref } from "../../../lib/mission"
import { choiceWay, decisionWay, sendChoice } from "../../../lib/workActs"
import type { WorkChoice, WorkDecision, WorkItem } from "../../../lib/workItems"
import { Button } from "../../ui/Button"
import { AnswerDialog } from "./AnswerDialog"
import { ChoiceDialog } from "./ChoiceDialog"
import { ClearDialog } from "./ClearDialog"
import { DecideDialog } from "./DecideDialog"
import { ParkDialog } from "./ParkDialog"
import { ActsContext, type Acts } from "./useActs"
import { usePresses, type Moved } from "./usePresses"

// What is open: of an item, or of one decision of it.
type OfDecision = { item: WorkItem; decision: WorkDecision } & ({ what: "decide" | "answer" } | { what: "choice"; choice: WorkChoice } | { what: "clear"; condition: { id: number; label: string } })
type Open = { item: WorkItem; what: "park" } | OfDecision

// useChoose takes a choice, by what it is taken by; one that opens a page is
// a link of its own.
function useChoose(off: boolean, { press, take }: Pick<Acts, "press" | "take">, setOpen: (open: Open | null) => void): Acts["choose"] {
  const { baseUrl } = useServer()
  return (item, decision, choice) => {
    if (off) return
    const how = choiceWay(item, decision, choice)
    const label = (id: number) => item.conditions?.find((each) => each.id === id)?.label ?? "it"
    switch (how.way) {
      case "clear": return void press(item, decision, { check: true }).then(({ held }) => { if (held) setOpen({ item, decision, what: "clear", condition: { id: how.id, label: label(how.id) } }) })
      case "ask": return setOpen({ item, decision, what: "choice", choice })
      case "now": void take(item, decision, choice.id, () => sendChoice(baseUrl, decision, choice.id)).then((taken) => { if (taken) setOpen(null) })
    }
  }
}

// useDecide opens where a decision is taken, once what it rests on was read.
function useDecide(press: Acts["press"], setOpen: (open: Open) => void): Acts["decide"] {
  const navigate = useNavigate()
  return (item, decision) => {
    void press(item, decision, { check: true }).then(({ held }) => {
      if (!held) return
      const way = decisionWay(item, decision)
      if (way === "decide" || way === "answer") return setOpen({ item, decision, what: way })
      const href = decisionHref(item, decision)
      if (href && "path" in href) void navigate(href.path)
    })
  }
}

// ActsProvider gives the buttons below it what they act through, and draws
// what they open, over the page: the stream is in a sheet of its own on a
// phone. items are those of the page, as they were last read.
export function ActsProvider({ items, off, children }: { items: WorkItem[]; off: boolean; children: ReactNode }) {
  const presses = usePresses(off)
  const [open, setOpen] = useState<Open | null>(null)
  const { press, take, said } = presses
  const choose = useChoose(off, presses, setOpen)
  const decide = useDecide(press, setOpen)
  const park: Acts["park"] = (item) => { if (!off) setOpen({ item, what: "park" }) }
  return (
    <ActsContext value={{ off, press, take, choose, decide, park, said }}>
      {presses.moved.map((moved) => <MovedOn key={moved.taskId} moved={moved} onClose={() => presses.read(moved.taskId)} />)}
      {children}
      {open && createPortal(<Opened open={open} items={items} off={off} onClose={() => setOpen(null)} />, document.body)}
    </ActsContext>
  )
}

// MovedOn says what changed as a decision was pressed.
function MovedOn({ moved: { key, text }, onClose }: { moved: Moved; onClose: () => void }) {
  return (
    <p role="status" className="m-0 flex flex-wrap items-center gap-x-3.5 gap-y-1.5 rounded-lg border border-lw-line-strong bg-lw-surface px-3.5 py-2.5 text-body-dense text-lw-text">
      <b className="font-lw-mono text-xs font-medium">{key}</b><span className="min-w-0 break-words">{text}</span>
      <Button variant="outline" size="sm" className="ml-auto max-md:min-h-11" aria-label={`Close: ${key} ${text}`} onClick={onClose}>Close</Button>
    </p>
  )
}

type OpenedProps<T> = { open: T; items: WorkItem[]; off: boolean; onClose: () => void }

// Opened is the dialog that is open, on its item as it was last read.
function Opened({ open, items, off, onClose }: OpenedProps<Open>) {
  const item = items.find((each) => each.task_id === open.item.task_id) ?? open.item
  if (open.what === "park") return <ParkDialog item={item} off={off} onClose={onClose} />
  return <OpenedDecision open={open} items={items} off={off} onClose={onClose} />
}

// OpenedDecision is a dialog of a decision, which may have ended meanwhile.
function OpenedDecision({ open, items, off, onClose }: OpenedProps<OfDecision>) {
  const item = items.find((each) => each.task_id === open.item.task_id)
  const found = [item?.decision, ...(item?.also ?? [])].find((each) => each?.id === open.decision.id)
  const shared = { item: item ?? open.item, decision: found ?? open.decision, gone: !found, off, onClose }
  if (open.what === "clear") return <ClearDialog {...shared} condition={open.condition} />
  if (open.what === "choice") return <ChoiceDialog {...shared} choice={open.choice} />
  return open.what === "answer" ? <AnswerDialog {...shared} /> : <DecideDialog {...shared} />
}
