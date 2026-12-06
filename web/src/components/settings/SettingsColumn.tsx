// What the Settings page's main column says beside the open section: the
// registry's and the lists' load state, a fragment it cannot open, a
// phone's Back, and a section that has a page of its own.
import { Link } from "react-router-dom"
import { ChevronLeft } from "lucide-react"
import type { SettingsSection } from "../../lib/settingsCatalog"
import { GroupLinks } from "./SettingsNav"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"

type LoadProps = { loading: boolean; error: Error | null; stale: boolean; onRetry: () => void }

// LoadState says one of the page's queries is loading or failed. stale
// says what is still shown from the last load.
function LoadState({ loading, error, stale, onRetry, words }: LoadProps & { words: { loading: string; failed: string; stale: string; retry: string } }) {
  return <>
    {loading && <p role="status" className="text-sm text-lw-text-2">{words.loading}</p>}
    {error && <InlineNotice variant="error">
      <p>{words.failed}: {error.message}{stale ? ` ${words.stale}` : ""}</p>
      <Button variant="outline" size="sm" className="mt-2" onClick={onRetry}>{words.retry}</Button>
    </InlineNotice>}
  </>
}

export function SettingsLoadState(props: LoadProps) {
  return <LoadState {...props} words={{ loading: "Loading server settings…", failed: "Could not load settings", stale: "Showing last loaded values.", retry: "Retry settings" }} />
}

export function ListsLoadState(props: LoadProps) {
  return <LoadState {...props} words={{ loading: "Loading configuration lists…", failed: "Could not load configuration lists", stale: "Showing last loaded entries.", retry: "Retry lists" }} />
}

export function UnavailableTarget({ target }: { target: string }) {
  return <p role="status" className="text-sm text-lw-text-2">This settings destination is unavailable on this server: {target}. Choose a section or search for another setting.</p>
}

// PhoneSectionHead leads a section opened as a page on a phone: Back to
// the list of sections, then its groups.
export function PhoneSectionHead({ section, groups, open }: { section: SettingsSection; groups: string[]; open?: string }) {
  return <div className="flex flex-col gap-3">
    <Button asChild variant="outline" size="sm" className="w-fit"><Link to="/settings"><ChevronLeft size={14} aria-hidden />Back to Settings</Link></Button>
    <GroupLinks section={section} groups={groups} open={open} look="chips" />
  </div>
}

// SectionElsewhere stands for a section with a page of its own (Macros).
export function SectionElsewhere({ section, href }: { section: SettingsSection; href: string }) {
  return <section id={`section-${section.id}`} aria-label={section.title} className="flex flex-col gap-3">
    <h2 className="text-base font-semibold text-lw-text">{section.title}</h2>
    <p className="text-sm text-lw-text-2">{section.title} has a page of its own.</p>
    <Button asChild variant="outline" size="sm" className="w-fit"><Link to={href}>Open {section.title}</Link></Button>
  </section>
}
