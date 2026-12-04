import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from "react"
import { useMediaQuery } from "../../hooks/useMediaQuery"
import { useModalLayer } from "../ui/useModalLayer"

export type TourView = "brief" | "diff" | "handoff"

// useTourView is which view of the tour is open. A tour with a review brief
// opens on it: what needs you first, the remaining changes after. Handoff
// stays mounted once visited, so its drafts outlive a look at the diff.
export function useTourView(hasBrief: boolean) {
  const [view, setView] = useState<TourView>("diff")
  const [handoffVisited, setHandoffVisited] = useState(false)
  const [briefOpened, setBriefOpened] = useState(false)
  useEffect(() => {
    if (hasBrief && !briefOpened) {
      setBriefOpened(true)
      setView("brief")
    }
  }, [hasBrief, briefOpened])
  function show(next: TourView) {
    if (next === "handoff") setHandoffVisited(true)
    setView(next)
  }
  return { view, show, handoffVisited }
}

// usePhonePanels opens the steps and the feedback over the diff on a phone,
// as modal layers; on a wider screen they are columns beside it.
export function usePhonePanels(diffShown: boolean) {
  const phone = useMediaQuery("(max-width: 1023px)")
  const [stepsOpen, setStepsOpen] = useState(false)
  const [qaOpen, setQAOpen] = useState(false)
  const stepsRef = useRef<HTMLElement>(null)
  const qaRef = useRef<HTMLElement>(null)
  const stepsModal = phone && stepsOpen && diffShown
  const qaModal = phone && qaOpen && diffShown
  useModalLayer({ open: stepsModal, onClose: () => setStepsOpen(false), containerRef: stepsRef })
  useModalLayer({ open: qaModal, onClose: () => setQAOpen(false), containerRef: qaRef })
  return {
    steps: { open: stepsOpen, modal: stepsModal, setOpen: setStepsOpen },
    qa: { open: qaOpen, modal: qaModal, setOpen: setQAOpen },
    stepsRef,
    qaRef,
  }
}

export type PhonePanel = { open: boolean; modal: boolean; setOpen: (open: boolean) => void }

const clampQAWidth = (rem: number) => Math.min(40, Math.max(22, rem))

// useQAWidth is the feedback column's width in rem, which its left edge
// resizes by pointer or by Left/Right.
export function useQAWidth() {
  const [widthRem, setWidthRem] = useState(28)

  function onPointerDown(event: ReactPointerEvent<HTMLDivElement>) {
    event.preventDefault()
    const startX = event.clientX
    const startWidth = widthRem
    const rootSize = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
    const move = (moveEvent: PointerEvent) => setWidthRem(clampQAWidth(startWidth + (startX - moveEvent.clientX) / rootSize))
    const stop = () => {
      window.removeEventListener("pointermove", move)
      window.removeEventListener("pointerup", stop)
    }
    window.addEventListener("pointermove", move)
    window.addEventListener("pointerup", stop)
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return
    event.preventDefault()
    setWidthRem((width) => clampQAWidth(width + (event.key === "ArrowRight" ? 2 : -2)))
  }

  return { widthRem, onPointerDown, onKeyDown }
}

export type QAResize = ReturnType<typeof useQAWidth>
