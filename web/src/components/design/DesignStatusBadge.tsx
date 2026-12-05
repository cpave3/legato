import type { DesignStatus } from "../../lib/design"
import { StatusChip } from "../plan/DocumentChips"

// A design's status, as the plans show theirs.
export function DesignStatusBadge({ status }: { status: DesignStatus }) {
  return <StatusChip status={status} />
}
