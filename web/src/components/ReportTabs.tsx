import { NavLink } from "react-router-dom"
import { cn } from "../lib/utils"

// ReportTabs are the two reports: what agents' time went on, and their
// tokens. They sit in the Reports PageHeader's tabs slot, on its rule.
export function ReportTabs() {
  const tab = ({ isActive }: { isActive: boolean }) => cn("-mb-px inline-flex min-h-11 items-center border-b-2 px-3 text-sm",
    isActive ? "border-lw-accent text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text")
  return <nav aria-label="Reports" className="flex gap-1">
    <NavLink to="/reports" end className={tab}>Time</NavLink>
    <NavLink to="/reports/usage" className={tab}>Usage</NavLink>
  </nav>
}
