import type { DesignStatus } from "../../lib/design"
import { StatusChip } from "../document/DocumentChips"

// A design's status, as the plans show theirs.
export function DesignStatusBadge({ status }: { status: DesignStatus }) {
  return <StatusChip status={status} />
}
