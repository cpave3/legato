import { useCallback, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react"
import { defaultRangeExtractor, useVirtualizer, type Range } from "@tanstack/react-virtual"

// A conversation of more rows than this, or with older messages to load,
// mounts only the rows near the viewport. A shorter one is drawn whole, so
// the browser's find-in-page sees all of it.
const WHOLE_UP_TO = 100
// Rows mounted beyond each edge of the viewport.
const OVERSCAN = 10
// Rows drawn until the viewport's height is known.
const UNMEASURED_ROWS = 30
// How near its end the conversation is kept there as it grows.
const FOLLOW_PX = 40

export interface ConversationRow {
  key: string
  // About how high it is, until it has been drawn.
  estimate: number
  // Mounted wherever the viewport is.
  always?: boolean
}

export interface MountedRow {
  index: number
  // The height of the rows left out just before it.
  gap: number
}

// useConversationRows says which rows of a conversation to mount, and keeps
// what the operator reads in place while rows above it are measured or
// loaded, and the end in view while it is.
export function useConversationRows(scrollRef: RefObject<HTMLDivElement | null>, rows: ConversationRow[], hasOlder: boolean) {
  // Once a conversation is virtual it stays so: its rows' heights are kept.
  const [virtual, setVirtual] = useState(false)
  if (!virtual && (hasOlder || rows.length > WHOLE_UP_TO)) setVirtual(true)

  const always = useMemo(() => rows.flatMap((row, index) => row.always ? [index] : []), [rows])
  const getItemKey = useCallback((index: number) => rows[index].key, [rows])
  const rangeExtractor = useCallback((range: Range) => {
    const near = defaultRangeExtractor(range)
    return always.length === 0 ? near : [...new Set([...near, ...always])].sort((a, b) => a - b)
  }, [always])
  // eslint-disable-next-line react-hooks/incompatible-library -- the virtualizer is read during render only, never passed to a memoized child
  const virtualizer = useVirtualizer<HTMLDivElement, HTMLDivElement>({
    count: rows.length,
    enabled: virtual,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => rows[index].estimate,
    getItemKey,
    rangeExtractor,
    overscan: OVERSCAN,
    anchorTo: "end",
    followOnAppend: true,
    scrollEndThreshold: FOLLOW_PX,
  })

  // True while the end is in view, until the reader scrolls up from it. Rows
  // drawn there for the first time change the conversation's height, so how
  // far the end is at one moment does not say that.
  const following = useRef(true)
  const lastTop = useRef(0)
  const noteScroll = useCallback((el: HTMLElement) => {
    if (el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_PX) following.current = true
    else if (el.scrollTop < lastTop.current) following.current = false
    lastTop.current = el.scrollTop
  }, [])
  const height = virtual ? virtualizer.getTotalSize() : 0
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (virtual && el && following.current) el.scrollTop = el.scrollHeight
  }, [virtual, height, rows, scrollRef])

  // Opening a row at the end of the conversation grows it below where the
  // operator clicked; following the end then would move it from under them.
  const holdPlace = useCallback(() => {
    following.current = false
    virtualizer.options.scrollEndThreshold = -1
  }, [virtualizer])

  if (!virtual) return { virtual, mounted: rows.map((_, index): MountedRow => ({ index, gap: 0 })), endGap: 0, measure: undefined, noteScroll, holdPlace }
  const near = virtualizer.getVirtualItems()
  if (near.length === 0) {
    const from = Math.max(0, rows.length - UNMEASURED_ROWS)
    const indexes = [...always.filter((index) => index < from), ...rows.slice(from).map((_, index) => from + index)]
    let next = 0
    const mounted = indexes.map((index): MountedRow => {
      const gap = rows.slice(next, index).reduce((height, row) => height + row.estimate, 0)
      next = index + 1
      return { index, gap }
    })
    return { virtual, mounted, endGap: 0, measure: virtualizer.measureElement, noteScroll, holdPlace }
  }
  let end = 0
  const mounted = near.map((row): MountedRow => {
    const gap = row.start - end
    end = row.end
    return { index: row.index, gap }
  })
  return { virtual, mounted, endGap: virtualizer.getTotalSize() - end, measure: virtualizer.measureElement, noteScroll, holdPlace }
}
