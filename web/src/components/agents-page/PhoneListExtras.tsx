import { InterruptedAgents } from "../InterruptedAgents"
import { PreparingAgents } from "../PreparingAgents"
import { SessionHistoryLink } from "../SessionHistoryLink"
import { SlotTabs } from "../SlotTabs"

// What a phone shows under its agent picker that a desktop's sidebar holds.
export function PhoneListExtras({ selectedId }: { selectedId: string | null }) {
  return (
    <>
      {selectedId && <SlotTabs taskId={selectedId} phone />}
      <InterruptedAgents className="border-b border-lw-line px-2 pb-2" />
      <PreparingAgents className="border-b border-lw-line px-2 pb-2" />
      <SessionHistoryLink className="border-b border-lw-line" />
    </>
  )
}
