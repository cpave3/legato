import { Link } from "react-router-dom"
import type { GateSubject } from "../lib/workflow"

// GateSubjectLine is the design or plan a gate decides (LEG-780), as it
// stands now: a choice on the gate is a verdict on it, and a verdict on it
// resolves the gate.
export function GateSubjectLine({ subject, className }: { subject: GateSubject; className?: string }) {
  const kind = subject.kind === "design" ? "Design" : "Plan"
  return <p className={className}>
    <Link className="text-lw-accent underline" to={subject.url}>{kind} “{subject.title || subject.id}”</Link>
    {` · revision ${subject.revision} · ${subject.status.replace(/_/g, " ")}`}
  </p>
}
