import { cn } from "../lib/utils"
import { stageLabel, stageSteps } from "../lib/agentStage"

// The sizes of a track's bars: "sm" in rows and chips, "xs" on board cards
// and the phone, "lg" where it needs more weight.
export type StageTrackSize = "xs" | "sm" | "lg"

const bars: Record<StageTrackSize, string> = {
  xs: "h-[9px] w-[3px]",
  sm: "h-[10px] w-[4px]",
  lg: "h-[14px] w-[6px]",
}

const gaps: Record<StageTrackSize, string> = { xs: "gap-[2px]", sm: "gap-[2px]", lg: "gap-[3px]" }

// StageTrack is a stage's mark: five bars, lit up to the stage, all five in
// the done colour when finished. It is never the only sign of the stage:
// its word goes beside it (then label is "" and the track is hidden from
// assistive technology), or it is named by the word (the default) or label.
export function StageTrack({ stage, size = "sm", className, label }: { stage: string | undefined; size?: StageTrackSize; className?: string; label?: string }) {
  const steps = stageSteps(stage)
  if (steps === 0) return null
  const finished = stage === "finished"
  const name = label ?? stageLabel(stage)
  const named = name !== ""
  return (
    <span
      role={named ? "img" : undefined}
      aria-label={named ? name : undefined}
      aria-hidden={named ? undefined : true}
      title={named ? name : undefined}
      data-stage-track={stage}
      className={cn("inline-flex shrink-0 items-center", gaps[size], className)}
    >
      {[1, 2, 3, 4, 5].map((step) => (
        <span
          key={step}
          data-lit={step <= steps || undefined}
          className={cn("rounded-[1px]", bars[size], step > steps ? "bg-lw-track-off" : finished ? "bg-lw-done" : "bg-lw-text")}
        />
      ))}
    </span>
  )
}
