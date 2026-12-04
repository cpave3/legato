import { Button } from "../ui/Button"
import { KIND_TITLES } from "./triggerTitles"
import type { SavedNotice } from "./useSavedNotice"
import type { Conflict, WorkflowSave } from "./useWorkflowSave"

const box = "rounded-lg border bg-lw-surface p-3 text-sm shadow-[var(--shadow-lw-panel)]"

export function ReadOnlyNote({ reason }: { reason?: string }) {
  return <p role="note" className={`${box} border-lw-line text-lw-text-2`}>This workflow can't be edited here: {reason}</p>
}

export function CheckFailed({ error }: { error: string }) {
  return <p role="alert" className={`${box} border-lw-line text-lw-error`}>Could not check the file: {error}</p>
}

// DraftOffer offers back the unsaved changes kept in this browser.
// On the start page it is a plain box; in the editor, a notice's.
export function DraftOffer({ what, notice, onRestore, onDiscard }: { what: string; notice: boolean; onRestore: () => void; onDiscard: () => void }) {
  const frame = notice ? box : "rounded-lg border bg-lw-surface p-3 text-sm"
  return <section role="alertdialog" aria-label="Unsaved changes" className={`${frame} flex flex-wrap items-center gap-2 border-lw-needs`}>
    <p className="flex-1">You left {what} with unsaved changes. They were kept in this browser.</p>
    <Button size="sm" variant="outline" onClick={onRestore}>Restore them</Button>
    <Button size="sm" variant="ghost" onClick={onDiscard}>Throw them away</Button>
  </section>
}

export function UpgradeBanner({ disabled, onUpgrade }: { disabled: boolean; onUpgrade: () => void }) {
  return <section role="region" aria-label="Schema version 1" className={`${box} flex flex-wrap items-center gap-2 border-lw-line`}>
    <p className="min-w-0 flex-1"><span className="font-medium">Schema version 1</span> <span className="text-lw-text-2">· Legato writes version 2 now, which adds loops, if: and agent waits. Upgrading keeps your comments; check the result, then save.</span></p>
    <Button size="sm" variant="outline" disabled={disabled} onClick={onUpgrade}>Upgrade to v2</Button>
  </section>
}

// Turn on asks once before switching the paused triggers on.
function TurnOn({ notice }: { notice: SavedNotice }) {
  if (notice.turningOn !== "ask" && notice.turningOn !== "busy") return <Button size="sm" variant="outline" onClick={notice.ask}>Turn on</Button>
  return <span role="alertdialog" aria-label="Turn on" className="flex flex-wrap items-center gap-2 text-xs">
    <span>It will start runs by itself.</span>
    <Button size="sm" disabled={notice.turningOn === "busy"} onClick={() => void notice.turnOn()}>Turn on</Button>
    <Button size="sm" variant="ghost" onClick={notice.notNow}>Not now</Button>
  </span>
}

export function SavedPaused({ notice }: { notice: SavedNotice }) {
  return <section role="status" aria-label="Saved" className={`${box} flex flex-wrap items-center gap-2 border-lw-line`}>
    {notice.turningOn === "done"
      ? <p className="flex-1">Saved · on: it starts runs by itself.</p>
      : <>
        <p className="min-w-0 flex-1"><span className="font-medium">Saved · paused</span> <span className="text-lw-text-2">· {notice.pausedTriggers.map(t => KIND_TITLES[t] ?? t).join(", ")} won't start runs by itself until you turn it on.</span></p>
        <TurnOn notice={notice} />
      </>}
    <Button size="sm" variant="ghost" aria-label="Dismiss" onClick={notice.dismiss}>×</Button>
  </section>
}

export function ConflictNotice({ conflict, saving }: { conflict: Conflict; saving: WorkflowSave }) {
  return <section role="alertdialog" aria-label="The file changed" className={`${box} flex flex-col gap-2 border-lw-needs`}>
    <p>The file changed on disk since you opened it. Reload it to see the change, or keep your edits and save them over it.</p>
    <pre className="max-h-48 overflow-auto rounded border border-lw-line bg-lw-ground p-2 font-lw-mono text-xs">{conflict.yaml}</pre>
    <div className="flex gap-2">
      <Button size="sm" variant="outline" onClick={() => saving.reloadConflict(conflict)}>Reload</Button>
      <Button size="sm" variant="ghost" onClick={() => saving.keepEdits(conflict)}>Keep my edits</Button>
    </div>
  </section>
}

export function ConfirmTriggers({ triggers, saving }: { triggers: string[]; saving: WorkflowSave }) {
  return <section role="alertdialog" aria-label="Switch on triggers" className={`${box} flex flex-col gap-2 border-lw-needs`}>
    <p>This save switches on {triggers.join(", ")}: the trigger will start runs by itself.</p>
    <div className="flex gap-2">
      <Button size="sm" onClick={() => void saving.save(true)} disabled={saving.busy}>Save and switch on</Button>
      <Button size="sm" variant="ghost" onClick={saving.cancelTriggers}>Cancel</Button>
    </div>
  </section>
}

export function ConfirmDelete({ path, saving }: { path?: string; saving: WorkflowSave }) {
  return <section role="alertdialog" aria-label="Delete the workflow" className={`${box} flex flex-col gap-2 border-lw-danger-line`}>
    <p>Delete <code className="font-lw-mono text-xs">{path}</code>? Its runs are kept; this Legato forgets its trigger switches.</p>
    <div className="flex gap-2">
      <Button size="sm" variant="destructive" onClick={() => void saving.remove()} disabled={saving.busy}>Delete</Button>
      <Button size="sm" variant="ghost" onClick={saving.cancelDelete}>Cancel</Button>
    </div>
  </section>
}
