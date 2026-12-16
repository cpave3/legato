package main

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/site"
)

// processSettings holds this process's settings service for each store:
// one per process, made at start, so it knows the values the process
// started with (what waits for a restart).
var processSettings sync.Map

// liveStore is the store of the first host runtime (TUI, legato serve)
// this process wired settings for: the one liveConfig reads.
var liveStore atomic.Pointer[store.Store]

// lastLiveConfig is the last configuration liveConfig read that was valid.
var lastLiveConfig atomic.Pointer[config.Config]

// liveConfig is the effective configuration now, as this process's
// settings read it from config.yaml and the database, for what reads a
// setting at each use rather than once at start (LEG-1106). When they
// cannot be read as a valid configuration (config.yaml edited into one
// that does not load), the last valid one: what runs stays as it was.
// fallback when the process has no settings yet, or none was valid.
func liveConfig(fallback *config.Config) *config.Config {
	db := liveStore.Load()
	if db == nil {
		return fallback
	}
	cfg, err := settingsFor(db).EffectiveStrict(context.Background())
	if err == nil {
		lastLiveConfig.Store(cfg)
		return cfg
	}
	if last := lastLiveConfig.Load(); last != nil {
		return last
	}
	return fallback
}

// settingsFor is this process's settings service over db.
func settingsFor(db *store.Store) *service.SettingsService {
	if s, ok := processSettings.Load(db); ok {
		return s.(*service.SettingsService)
	}

	s := service.NewSettingsService(db, nil)
	s.MarkStarted(context.Background())
	s.SetReference(configReferencePage())
	// Settings say whether each secret setting's secret can be read.
	if cfg, err := config.Load(); err == nil {
		s.SetSecretResolver(settingSecrets(cfg, db))
	}
	actual, _ := processSettings.LoadOrStore(db, s)
	return actual.(*service.SettingsService)
}

// wireSettings serves the settings, tells the bus of each change, and puts
// changes waiting for a restart in Attention.
func wireSettings(db *store.Store, bus *events.Bus, attention *service.AttentionService) *service.SettingsService {
	settings := settingsFor(db)
	liveStore.CompareAndSwap(nil, db)
	if attention != nil {
		mover := settingsMover(db)
		_ = attention.RegisterProducerWithEvents(service.NewSettingsMoveAttentionAdapter(mover), events.EventSettingsChanged)
	}
	settings.OnChange(func() {
		bus.Publish(events.Event{Type: events.EventSettingsChanged, At: time.Now()})
	})
	// A workspace saved in Settings is on the board at once (LEG-1106).
	service.ApplyWorkspaceChanges(settings, db, func() {
		bus.Publish(events.Event{Type: events.EventCardsRefreshed, At: time.Now()})
	})
	if attention != nil {
		registerSettingsAttention(attention, settings)
	}
	return settings
}

// registerSettingsAttention puts changes waiting for a restart in an
// Attention service, with an action that restarts Legato.
func registerSettingsAttention(attention *service.AttentionService, settings *service.SettingsService) {
	adapter := service.NewSettingsAttentionAdapter(settings, restartAll)
	_ = attention.RegisterProducerWithEvents(adapter, events.EventSettingsChanged)
	_ = attention.RegisterHandler(adapter.Producer(), adapter)
}

// settingsMover moves pinned settings into the database for this process.
func settingsMover(db *store.Store) *service.SettingsMover {
	cfg, _ := config.Load()
	rb := &service.RestartRollback{Store: db, Settings: settingsFor(db)}
	if cfg != nil {
		resolved, _ := config.ResolveDatabase(cfg)
		rb.DBDriver, rb.DBPath = resolved.Driver, resolved.Path
	}
	return &service.SettingsMover{Settings: settingsFor(db), Rollback: rb}
}

// wizardSettings keeps what the first-run wizard is told in the database:
// Jira's settings, and its token in Legato's secret store.
type wizardSettings struct {
	cfg *config.Config
	db  *store.Store
}

func (w wizardSettings) SetSetting(ctx context.Context, key string, raw []byte) error {
	return settingsFor(w.db).Set(ctx, key, raw, "setup")
}

func (w wizardSettings) StoreSecret(ctx context.Context, name, value string) (string, error) {
	if err := configuredSecretStore(w.cfg, w.db).Add(ctx, name, credential.TypeValue, []byte(value)); err != nil {
		return "", err
	}
	return "legato://" + name, nil
}

// configReferencePage is the manual's configuration reference, which
// settings search reads and links to.
func configReferencePage() string {
	text, _ := site.Read("reference/configuration")
	return text
}

// settingsExplainer explains the settings that combine, with the
// configuration this process started with (cfg), which its review engine
// and agent service hold, and the live usage profile for a repository.
func settingsExplainer(cfg *config.Config, db *store.Store, live bool) *service.SettingsExplainer {
	return service.NewSettingsExplainer(service.SettingsExplainerOptions{
		Store: db, Settings: settingsFor(db), Live: live,
		Started: func() *config.Config { return cfg },
		Selection: func(ctx context.Context, repo string) (service.UsageSelection, error) {
			return usageSelection(ctx, db, repo)
		},
	})
}

// startConfigWatch applies edits to config.yaml while Legato runs
// (LEG-1106), in the one host process on the data directory that holds
// config-watch.lock: a valid edit is applied as a save is, an invalid one
// is refused with an Attention item. The returned function stops it.
func startConfigWatch(cfg *config.Config, db *store.Store, bus *events.Bus) func() {
	settings := settingsFor(db)
	return whileHoldingDataDirLock(config.ResolveDataDir(cfg), "config-watch.lock", 10*time.Second, func(ctx context.Context) {
		service.ConfigFileWatcher{Settings: settings, Path: config.ResolveConfigPath(), Changed: func() {
			bus.Publish(events.Event{Type: events.EventSettingsChanged, At: time.Now()})
		}}.Run(ctx)
	})
}
