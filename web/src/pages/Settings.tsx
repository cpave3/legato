import { useMemo, useRef, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { Globe, Palette, Smartphone } from "lucide-react"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { useServer } from "../hooks/useServer"
import { useServerVersion } from "../hooks/useServerTint"
import { useDevices } from "../hooks/useDevices"
import { useSettings, type Settings } from "../hooks/useSettings"
import { QRScanner } from "../components/QRScanner"
import { PairDeviceDialog } from "../components/devices/PairDeviceDialog"
import { ResourcesSettings } from "../components/ResourcesSettings"
import { RepositoriesSettings } from "../components/RepositoriesSettings"
import { RepositoryGuidanceSettings } from "../components/RepositoryGuidanceSettings"
import { EngramBindingsSettings } from "../components/EngramBindingsSettings"
import { CredentialsSettings } from "../components/CredentialsSettings"
import { DevicesSettings } from "../components/DevicesSettings"
import { IntegrationsSettings } from "../components/IntegrationsSettings"
import { MainInstancesSettings, WorkersSettings } from "../components/InstancePairingSettings"
import { ApprovalNotificationSettings } from "../components/ApprovalNotificationSettings"
import { UpdatesSettings } from "../components/UpdatesSettings"
import { KnowledgeHealth } from "../components/settings/KnowledgeHealth"
import { LocalVoiceSettings } from "../components/settings/LocalVoiceSettings"
import { DirectorySettings } from "../components/settings/DirectorySettings"
import { useSettingsCatalog, useSettingsLists } from "../components/settings/useSettingsCatalog"
import { RailSettings } from "../components/settings/RailSettings"
import { ReeveAutoSettings } from "../components/settings/ReeveAutoSettings"
import { SkillsSettings } from "../components/settings/SkillsSettings"
import { PluginsSettings } from "../components/settings/PluginsSettings"
import { ManagedHooksSettings } from "../components/settings/ManagedHooksSettings"
import { CodeEvalSettings } from "../components/settings/CodeEvalSettings"
import { ReviewPresetsSettings } from "../components/settings/ReviewPresetsSettings"
import { MCPSettings } from "../components/settings/MCPSettings"
import { ServerThemeSettings } from "../components/settings/ServerThemeSettings"
import { MQTTSettings } from "../components/settings/MQTTSettings"
import { SlackSettings } from "../components/settings/SlackSettings"
import { DiscordSettings } from "../components/settings/DiscordSettings"
import { RestartCard } from "../components/settings/RestartSettings"
import { SettingsCard } from "../components/settings/SettingsUI"
import { Button } from "../components/ui/Button"
import { RegistrySettings } from "../components/settings/RegistrySettings"
import { ListCard } from "../components/settings/ListSettings"
import { SettingsSearch } from "../components/settings/SettingsCatalog"
import { MoveSettings } from "../components/settings/MoveSettings"
import { ExportSettings } from "../components/settings/ExportSettings"
import { ReevePairings, ReeveSessions } from "../components/settings/ReeveSettings"
import { ReeveEngramSettings } from "../components/settings/ReeveEngramSettings"
import { SettingsSectionView } from "../components/settings/SettingsSection"
import { ShowKeysContext, storeShowKeys, storedShowKeys } from "../components/settings/showKeys"
import { AppAppearanceCard, BoardColumnsCard, DevelopmentCard, KeyboardCard, ManagedClonesCard, PairBrowserCard, PairPhoneCard, ServersCard, TLSCard, TintCard } from "../components/settings/SettingsCards"
import { GroupLinks, SettingsNav } from "../components/settings/SettingsNav"
import { SettingsHeader } from "./settings-page/SettingsHeader"
import { ListsLoadState, PhoneSectionHead, SettingsLoadState, SectionElsewhere, UnavailableTarget } from "../components/settings/SettingsColumn"
import { openGroups, sectionStates, serverName } from "../components/settings/settingsPageParts"
import { useSettingsSearch } from "../components/settings/useSettingsSearch"
import { useSettingsTarget } from "../components/settings/useSettingsTarget"
import { usePairByQR } from "../components/settings/usePairByQR"
import { usePickerData, useUsageMeters } from "../components/settings/useSettingsChoices"
import { waitingChanges } from "../lib/pendingRestart"
import { PickerContext } from "../lib/settingPickers"
import type { ConfigList, ConfigSetting } from "../lib/configSettings"

// What the page's cards are drawn with.
interface CardWiring {
  baseUrl: string
  registry: ConfigSetting[]
  lists: ConfigList[]
  settings?: Settings
  // Reads /api/settings again.
  refetchSettings: () => void
  // Reads the registry again.
  refetchCatalog: () => void
  pairBrowser: { onScan: () => void; scanned: string }
  onPairPhone: () => void
}

// pageCards is every card the page can draw, by its catalog ID. The cards
// built outside components/settings/ are wired here, since that folder
// sits below them.
function pageCards({ baseUrl, registry, lists, settings, refetchSettings, refetchCatalog, pairBrowser, onPairPhone }: CardWiring): Record<string, ReactNode> {
  const refetchBoth = () => { refetchSettings(); refetchCatalog() }
  const registered = (key: string) => registry.find((s) => s.key === key)
  const argus = registered("integrations.argus.url")
  const cards: Record<string, ReactNode> = {
    "app-appearance": <AppAppearanceCard />,
    "tint": <div id="tint"><TintCard tint={settings?.tint} setting={registered("web.tint")} onChanged={refetchBoth} /></div>,
    "server-theme": <SettingsCard id="server-theme" icon={Palette} title="Theme for devices that follow this Legato" description="Devices that choose Follow server use this theme."><ServerThemeSettings /></SettingsCard>,
    "needs-you-rail": <RailSettings baseUrl={baseUrl} settings={registry} />,
    "browser-notifications": <div id="browser-notifications"><ApprovalNotificationSettings /></div>,
    "keyboard": <KeyboardCard />,
    "ntfy": <SettingsCard id="ntfy" label="On your phone, by ntfy" icon={Smartphone} title="On your phone, by ntfy" description="Push notifications through an ntfy server, to its app on your phone. Without a topic, none are sent.">
      <RegistrySettings settings={registry} baseUrl={baseUrl} prefixes={["notifications.ntfy"]} />
    </SettingsCard>,
    "knowledge-health": <KnowledgeHealth baseUrl={baseUrl} />,
    "local-voice": <LocalVoiceSettings baseUrl={baseUrl} />,
    "repositories": <div id="list-repositories"><div id="list-workflows.repositories"><RepositoriesSettings baseUrl={baseUrl} onChanged={refetchSettings} /></div></div>,
    "directory-presets": <DirectorySettings baseUrl={baseUrl} />,
    "repository-guidance": <div id="list-agents.guidance"><RepositoryGuidanceSettings baseUrl={baseUrl} /></div>,
    "job-clones": <ManagedClonesCard />,
    "skills": <SkillsSettings baseUrl={baseUrl} />,
    "managed-hooks": <ManagedHooksSettings baseUrl={baseUrl} />,
    "review-presets": <ReviewPresetsSettings baseUrl={baseUrl} />,
    "plugins": <PluginsSettings baseUrl={baseUrl} />,
    "codeeval": <CodeEvalSettings baseUrl={baseUrl} />,
    "resources": <div id="list-resources"><ResourcesSettings baseUrl={baseUrl} /></div>,
    "engram-bindings": <EngramBindingsSettings baseUrl={baseUrl} />,
    "reeve-auto": <ReeveAutoSettings baseUrl={baseUrl} />,
    "reeve-engram": <ReeveEngramSettings baseUrl={baseUrl} />,
    "reeve-pairings": <ReevePairings baseUrl={baseUrl} />,
    "reeve-sessions": <div id="reeve-sessions"><ReeveSessions baseUrl={baseUrl} /></div>,
    "list-board.columns": <BoardColumnsCard />,
    "burnlite": <IntegrationsSettings baseUrl={baseUrl} only="burnlite" />,
    "argus": <IntegrationsSettings baseUrl={baseUrl} only="argus" argusSetHere={argus ? !argus.pinned : false} />,
    "mcp-connections": <MCPSettings baseUrl={baseUrl} />,
    "chat-bot-slack": <SlackSettings settings={registry} baseUrl={baseUrl} />,
    "chat-bot-discord": <DiscordSettings settings={registry} baseUrl={baseUrl} />,
    "mqtt": <MQTTSettings settings={registry} baseUrl={baseUrl} loading={false} error={null} onRetry={refetchCatalog} />,
    "devices": <DevicesSettings baseUrl={baseUrl} />,
    "credentials": <CredentialsSettings baseUrl={baseUrl} editors={<div className="flex flex-col gap-3 border-t border-lw-line pt-3">
      {lists.filter((l) => l.key === "credentials" || l.key === "credential_sources").map((l) => <ListCard key={`${baseUrl}:${l.key}`} list={l} baseUrl={baseUrl} />)}
      <RegistrySettings settings={registry} baseUrl={baseUrl} prefixes={["credential_channels", "ssh_agent_socket"]} />
    </div>} />,
    "integration-tokens": <IntegrationsSettings baseUrl={baseUrl} only="tokens" />,
    "servers": <ServersCard />,
    "pair-browser": <PairBrowserCard onScan={pairBrowser.onScan} scanned={pairBrowser.scanned} />,
    "pair-phone": <PairPhoneCard onPair={onPairPhone} />,
    "tls": <TLSCard baseUrl={baseUrl} available={settings?.ca_cert_available} />,
    "workers": <WorkersSettings baseUrl={baseUrl} />,
    "main-instances": <MainInstancesSettings baseUrl={baseUrl} />,
    "restart": <RestartCard changes={waitingChanges(registry, lists)} baseUrl={baseUrl} />,
    "web-elsewhere": <SettingsCard id="web-elsewhere" icon={Globe} title="The web server" description="Its port, TLS and public address are in config.yaml only, and shown in Connections."><Button asChild variant="outline" size="sm"><Link to="#connections/network">Open Connections › Network</Link></Button></SettingsCard>,
    "updates": <div id="updates"><div id="setting-updates.mode"><UpdatesSettings status={settings ? settings.updates ?? null : undefined} baseUrl={baseUrl} modeSetting={registered("updates.mode")} onChanged={refetchBoth} /></div></div>,
    "move": <MoveSettings baseUrl={baseUrl} />,
    "export": <div id="export"><ExportSettings baseUrl={baseUrl} /></div>,
  }
  if (settings?.hot_reload_enabled) cards.development = <DevelopmentCard baseUrl={baseUrl} />
  return cards
}

export function SettingsPage() {
  const { baseUrl, servers } = useServer()
  const version = useServerVersion(baseUrl)
  const settings = useSettings()
  const configSettings = useSettingsCatalog(baseUrl)
  const configLists = useSettingsLists(baseUrl)
  const devices = useDevices({ baseUrl })
  const registry = useMemo(() => configSettings.data?.settings ?? [], [configSettings.data])
  const fileOnly = configSettings.data?.file_only ?? []
  const lists = configLists.data ?? []
  const [showKeys, setShowKeys] = useState(storedShowKeys)
  const [showPairDevice, setShowPairDevice] = useState(false)
  const pairing = usePairByQR()
  const scroller = useRef<HTMLDivElement>(null)
  const header = useRef<HTMLDivElement>(null)
  const wide = useMediaQuery("(min-width: 1024px)")
  const refetchCatalog = () => void configSettings.refetch()

  const cards = pageCards({
    baseUrl, registry, lists, settings: settings.data,
    refetchSettings: () => void settings.refetch?.(),
    refetchCatalog,
    pairBrowser: { onScan: pairing.openScanner, scanned: pairing.scanned },
    onPairPhone: () => setShowPairDevice(true),
  })
  const { target, destination, currentId, current, unavailable } = useSettingsTarget({ registry, fileOnly, wide, baseUrl, scroller, header })
  const pickers = usePickerData(baseUrl, lists, registry)
  const meters = useUsageMeters(baseUrl, currentId === "usage")
  const { box: searchBox, ...search } = useSettingsSearch({ registry, catalog: configSettings.data, lists: configLists.data, hotReload: Boolean(settings.data?.hot_reload_enabled) })
  const changes = waitingChanges(registry, lists)
  const states = sectionStates(registry, (devices.data?.devices?.length ?? 1) === 0, changes.length)
  const loaded = !configSettings.isPending && !configLists.isPending
  const groups = openGroups(current, { settings: registry, fileOnly, lists, cardIds: Object.keys(cards) })
  const openSection = search.searching ? undefined : current
  const toggleShowKeys = () => { const next = !showKeys; setShowKeys(next); storeShowKeys(next) }

  return (
    <div ref={scroller} className="flex-1 overflow-y-auto bg-lw-ground font-lw text-lw-text">
      <SettingsHeader headerRef={header} searchBox={searchBox} server={serverName(servers, baseUrl)} serverUrl={baseUrl || window.location.origin} search={search} wide={wide} changes={changes} baseUrl={baseUrl} />
      <div className="mx-auto grid w-full max-w-6xl gap-8 px-4 py-6 md:px-8 lg:grid-cols-[248px_minmax(0,1fr)]">
        <SettingsNav hidden={Boolean(current) || (search.searching && !wide)} wide={wide} currentId={currentId} states={states}
          counts={search.searching ? search.found.counts : undefined} onSectionClick={search.clear}
          openGroupLinks={current && <GroupLinks section={current} groups={groups} open={destination?.group} look="rail" />}
          showKeys={showKeys} onShowKeys={toggleShowKeys} version={version} />
        <main key={baseUrl} className="flex min-w-0 max-w-3xl flex-col gap-6">
          <SettingsLoadState loading={configSettings.isPending} error={configSettings.error} stale={Boolean(configSettings.data)} onRetry={refetchCatalog} />
          <ListsLoadState loading={configLists.isPending} error={configLists.error} stale={Boolean(configLists.data)} onRetry={() => void configLists.refetch()} />
          {loaded && unavailable && <UnavailableTarget target={target} />}
          {search.searching && <SettingsSearch query={search.query} groups={search.found.groups} total={search.found.total} active={search.active} onSelect={search.clear} />}
          {openSection && !wide && <PhoneSectionHead section={openSection} groups={groups} open={destination?.group} />}
          {openSection?.href && <SectionElsewhere section={openSection} href={openSection.href} />}
          {openSection && !openSection.href && <ShowKeysContext.Provider value={showKeys}><PickerContext.Provider value={pickers}>
            <SettingsSectionView section={openSection} content={{ settings: registry, fileOnly, fileOnlyValues: configSettings.data?.file_only_values ?? {}, lists, meters, baseUrl, cards }} />
          </PickerContext.Provider></ShowKeysContext.Provider>}
        </main>
      </div>

      {showPairDevice && <PairDeviceDialog baseUrl={baseUrl} onClose={() => setShowPairDevice(false)} />}
      {pairing.open && <QRScanner onScan={pairing.onScan} onClose={pairing.close} />}
    </div>
  )
}
