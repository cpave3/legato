import { Suspense, useCallback, useState, useEffect, useMemo, useRef } from "react"
import { Outlet, useLocation, useNavigationType } from "react-router-dom"
import { AlertTriangle } from "lucide-react"
import { useWebSocket } from "../../hooks/useWebSocket"
import { useServer } from "../../hooks/useServer"
import { PlanApprovalModal } from "../PlanApprovalModal"
import { OfflineDialog } from "../OfflineDialog"
import { ApprovalFocus } from "../approvals/ApprovalTray"
import { FocusNoticeProvider, FocusStandby } from "../FocusNotice"
import { useApprovalLink } from "../../hooks/useApprovalLink"
import { NeedsYouSheet } from "../attention/NeedsYouSheet"
import { useRailState } from "../../lib/railState"
import { useMediaQuery } from "../../hooks/useMediaQuery"
import { NeedsYouAutoOpen } from "../../hooks/useSheetAutoOpen"
import { AutoRunNotice } from "../AutoRunNotice"
import { ApprovalNotifier } from "../ApprovalNotifier"
import { useMissionPresence } from "../../hooks/useMissionPresence"
import { notificationsSupported } from "../../lib/approvalNotifications"
import { AgentSelectionProvider } from "../../hooks/useAgentSelection"
import { useNavigationSummary } from "../../hooks/useNavigationSummary"
import { navSections } from "../../lib/navSections"
import { NavRail } from "../NavRail"
import { MobileTabBar, MoreSheet } from "../MobileNav"
import { TintBand } from "../TintBand"
import { useSettings } from "../../hooks/useSettings"
import { UpdateNotice } from "../UpdateNotice"
import { DoctorBanner } from "../DoctorBanner"
import { SetupChip } from "../SetupChip"
import { VoiceLauncher } from "../../voice/VoiceLauncher"
import { ReeveNameContext } from "../../lib/reeveName"
import { NeedsYouRail } from "../attention/NeedsYouRail"
import { PageErrorBoundary } from "./PageErrorBoundary"
import { useFocusMode } from "../../lib/focusMode"
import { LoadingState } from "../ui/LoadingState"
import { MainWidthContext } from "../../hooks/useMainWidth"
import { useElementWidth } from "../../hooks/useElementWidth"
import { Button } from "../ui/Button"
import { CommandPalette } from "../command-palette/CommandPalette"
import { useCommandPaletteShortcut } from "../command-palette/useCommandPaletteShortcut"
import { CommandPaletteContext } from "../../hooks/useCommandPalette"

// useLeft is told of each navigation, to the page in view too. An address a page
// puts right itself (its filter, an approval it took) is none; a link to where
// the page is already is one.
function useLeft(left: () => void) {
  const { key, pathname, search } = useLocation()
  const replaced = useNavigationType() === "REPLACE"
  const was = useRef({ key, pathname, search })
  useEffect(() => {
    const { key: last, pathname: path, search: query } = was.current
    was.current = { key, pathname, search }
    if (last === key || (replaced && path === pathname && query !== search)) return
    left()
  })
}

export function Layout() {
  const { connected: open, lost, updateRequired, retryUpdate } = useWebSocket()
  // A drop that is still reconnecting is not shown as offline: the page is
  // likely back within a second (OfflineDialog shows Reconnecting meanwhile).
  const connected = open || !lost
  const { servers, activeServerName, baseUrl, setActiveServer } = useServer()
  const { data: summary } = useNavigationSummary()
  // ?approval=<id> opens the rail, or the phone's tray, on that approval.
  useApprovalLink()
  // Focus mode waits for the next question with nothing pending, so it stays
  // mounted while it is on.
  const focusMode = useFocusMode()
  // The tint of the server in use, so it is clear which Legato this is.
  const settings = useSettings().data
  const tint = settings?.tint
  const sections = useMemo(() => navSections(summary), [summary])
  const [moreOpen, setMoreOpen] = useState(false)
  // On a phone the Attention rail is a sheet that Mission Control's bell
  // opens.
  const [needsYouOpen, setNeedsYouOpen] = useState(false)
  const [paletteOpen, setPaletteOpen] = useState(false)
  const openPalette = useCallback(() => {
    setMoreOpen(false)
    setNeedsYouOpen(false)
    setPaletteOpen(true)
  }, [])
  const closePalette = useCallback(() => setPaletteOpen(false), [])
  useCommandPaletteShortcut(paletteOpen, openPalette)
  const paletteControl = useMemo(
    () => ({ open: paletteOpen, openPalette, closePalette }),
    [paletteOpen, openPalette, closePalette],
  )
  const location = useLocation()
  useMissionPresence(location.pathname)
  // Pages lay out by the room they have beside the rail.
  const mainRef = useRef<HTMLElement>(null)
  const mainWidth = useElementWidth(mainRef)

  useLeft(() => { setMoreOpen(false); setNeedsYouOpen(false); setPaletteOpen(false) })
  // ?approval= or a notification opens the sheet on a phone, as the rail
  // opens on it from md up.
  const phone = useMediaQuery("(max-width: 767px)")
  const { wanted, opens } = useRailState()
  useEffect(() => {
    if (wanted && phone) { setMoreOpen(false); setNeedsYouOpen(true) }
  }, [wanted, phone])
  // Each request to show the rail's content (a card's Answer or Open) opens
  // the sheet on a phone, even for the approval it showed before.
  const handledOpens = useRef(opens)
  useEffect(() => {
    if (opens === handledOpens.current) return
    handledOpens.current = opens
    if (phone) { setMoreOpen(false); setNeedsYouOpen(true) }
  }, [opens, phone])

  return (
    <ReeveNameContext.Provider value={settings?.reeve_name ?? ""}>
    <AgentSelectionProvider>
    <CommandPaletteContext.Provider value={paletteControl}>
    <FocusNoticeProvider>
      <div className="flex h-dvh w-full overflow-hidden">
      <TintBand tint={tint} />
      <NavRail sections={sections} connected={connected} servers={servers} activeServerName={activeServerName} baseUrl={baseUrl} onSwitchServer={setActiveServer} tint={tint} />

      {/* Main content */}
      <main ref={mainRef} className="flex min-w-0 flex-1 flex-col overflow-hidden pb-[calc(3.5rem+env(safe-area-inset-bottom))] md:pb-0">
        {settings?.setup_incomplete && <DoctorBanner baseUrl={baseUrl} />}
        {settings?.setup?.show && (
          <div className="flex justify-end px-3 pt-2">
            <SetupChip baseUrl={baseUrl} summary={settings.setup} />
          </div>
        )}
        {focusMode && <FocusStandby />}
        <MainWidthContext.Provider value={mainWidth}>
          {/* Most pages are chunks of their own (lazyPages.ts): the
              navigation stays while one loads, and while one that failed
              to draw shows its error (LEG-797). */}
          <PageErrorBoundary resetKey={location.pathname}>
            <Suspense fallback={<LoadingState label="Loading the page" />}>
              <Outlet />
            </Suspense>
          </PageErrorBoundary>
        </MainWidthContext.Provider>
      </main>
      <NeedsYouRail />
      <MobileTabBar sections={sections} connected={connected} moreOpen={moreOpen} onMore={() => { setNeedsYouOpen(false); setMoreOpen((open) => !open) }} />
      {/* On a phone the sheet also opens by itself when something waits,
          and a close keeps it away for web.rail.snooze. */}
      {phone && <NeedsYouAutoOpen open={needsYouOpen} blocked={moreOpen} onOpen={() => setNeedsYouOpen(true)} />}
      {needsYouOpen && <NeedsYouSheet onClose={() => setNeedsYouOpen(false)} />}
      {moreOpen && (
        <MoreSheet sections={sections} connected={connected} servers={servers} activeServerName={activeServerName} baseUrl={baseUrl}
          onSwitchServer={setActiveServer} onClose={() => setMoreOpen(false)} />
      )}

      {updateRequired && (
        <div role="alert" className="fixed inset-x-4 top-4 z-[70] mx-auto flex max-w-xl items-center gap-3 rounded-lg border border-lw-needs/50 bg-lw-surface p-4 text-sm text-lw-text shadow-(--shadow-lw-overlay)">
          <AlertTriangle aria-hidden="true" className="size-4 shrink-0 text-lw-needs" />
          <span className="flex-1">A newer Legato web build is available, but it could not be activated automatically.</span>
          <Button size="sm" onClick={retryUpdate} className="shrink-0">Reload update</Button>
        </div>
      )}
      {!updateRequired && <UpdateNotice status={settings?.updates} baseUrl={baseUrl} />}
      {((summary?.approvals ?? 0) > 0 || focusMode) && <ApprovalFocus />}
      {/* A toast in all but name, so a phone shows none (ToastProvider). */}
      {!phone && <AutoRunNotice />}
      {notificationsSupported() && <ApprovalNotifier />}
      <OfflineDialog />
      <PlanApprovalModal />
      {paletteOpen && <CommandPalette onClose={closePalette} />}
      <VoiceLauncher baseUrl={baseUrl} />
      </div>
    </FocusNoticeProvider>
    </CommandPaletteContext.Provider>
    </AgentSelectionProvider>
    </ReeveNameContext.Provider>
  )
}
