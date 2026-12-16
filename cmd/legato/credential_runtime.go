package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/discovery"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/service"
)

// newApprovalService is the approval service of any Legato process: changes
// reach other processes over IPC, and the process that creates an approval
// sends its phone notification. serverURL gives the address for the link;
// nil works it out from the configuration (a CLI process has no server).
func newApprovalService(cfg *config.Config, db *store.Store, bus *events.Bus, serverURL func() string) *service.ApprovalService {
	opts := service.ApprovalServiceOptions{
		Bus: bus,
		Broadcast: func(approvalID, taskID, kind string) {
			ipc.Broadcast(ipc.Message{Type: "approval_changed", TaskID: taskID, ItemID: approvalID, Kind: kind})
		},
	}
	if cfg.Notifications.ApprovalsEnabled() && cfg.Notifications.Ntfy.Topic != "" {
		notifier := service.NewNtfyNotifier(cfg.Notifications.Ntfy.URL, cfg.Notifications.Ntfy.Topic, cfg.Notifications.Ntfy.Token)
		opts.Created = func(approval service.Approval) {
			var url string
			if serverURL != nil {
				url = serverURL()
			} else {
				url = approvalServerURL(cfg, "", discovery.ReachableIPv4)
			}
			go service.ApprovalNotifications(notifier, url)(approval)
		}
	}
	approvals := service.NewApprovalService(db, opts)
	approvals.SetReeveName(reeveNameFor(db))
	return approvals
}

// configuredSecretStore is Legato's own secret store, legato://name.
func configuredSecretStore(cfg *config.Config, db *store.Store) *service.SecretStoreService {
	return service.NewSecretStoreService(db, credential.MasterKeyOptions{
		DataDir:    config.ResolveDataDir(cfg),
		Source:     cfg.Secrets.MasterKey,
		Passphrase: os.Getenv("LEGATO_SECRETS_PASSPHRASE"),
	})
}

// credentialProfileDirs are the folders whose profiles add to or replace the
// shipped ones: <config dir>/profiles.
func credentialProfileDirs() []string {
	return []string{filepath.Join(filepath.Dir(config.ResolveConfigPath()), "profiles")}
}

// logProfilesNamingNoApp logs a line for each override of the github or
// github-reviewer profile that names no App, with the file and the line to
// add: posting with its credentials fails closed until it does. Profiles
// that cannot be read are the broker's to report.
func logProfilesNamingNoApp(dirs []string, logf func(format string, args ...any)) {
	profiles, err := service.LoadCredentialProfiles(dirs...)
	if err != nil {
		return
	}
	for _, p := range service.ProfilesNamingNoApp(profiles) {
		logf("credentials: %s", p.AppProblem())
	}
}

// jiraDefaults are the Jira integration's site and account, which a jira
// credential uses when its settings name none.
func jiraDefaults(cfg *config.Config) service.JiraDefaults {
	return service.JiraDefaults{BaseURL: cfg.Jira.BaseURL, Email: cfg.Jira.Email}
}

// configuredCredentialBroker builds the broker over the configured
// credentials. messenger is set only in a host process.
func configuredCredentialBroker(cfg *config.Config, db *store.Store, approvals *service.ApprovalService, messenger service.AgentMessenger) (*service.CredentialBroker, error) {
	credential.OnePasswordIntegrationVersion = version.String()
	broker, err := service.NewCredentialBroker(db, approvals, service.CredentialBrokerOptions{
		Credentials:          cfg.Credentials,
		Sources:              cfg.CredentialSources,
		ProfileDirs:          credentialProfileDirs(),
		Stores:               map[string]credential.Store{"legato": configuredSecretStore(cfg, db)},
		OnePasswordToken:     cfg.Secrets.OnePassword.Token,
		OnePasswordTokenFile: cfg.Secrets.OnePassword.TokenFile,
		OnePasswordBackend:   cfg.Secrets.OnePassword.Backend,
		Messenger:            messenger,
		Jira:                 jiraDefaults(cfg),
		// Credentials changed in Settings or the API apply while Legato
		// runs (LEG-1106): read again before a use, at most every second.
		Live:      liveCredentials(db),
		LiveEvery: service.CredentialLiveCheckEvery,
	})
	if err != nil {
		return nil, err
	}
	// pull_requests.rules: drafts refused or ready pull requests granted.
	broker.SetPullRequestModes(pullRequestModes(cfg, db))
	return broker, nil
}

// startCredentials gives a host process (TUI, legato serve) the broker that
// applies decisions on credential approvals and ends the grants of agents
// that end. nil, with the reason logged, when the credentials are wrong.
func startCredentials(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, approvals *service.ApprovalService, agents service.AgentService) (*service.CredentialBroker, func()) {
	var messenger service.AgentMessenger
	if m, ok := agents.(service.AgentMessenger); ok {
		messenger = m
	}
	logProfilesNamingNoApp(credentialProfileDirs(), log.Printf)
	broker, err := configuredCredentialBroker(cfg, db, approvals, messenger)
	if err != nil {
		log.Printf("credentials: %v (credential requests are refused until this is fixed)", err)
		return nil, func() {}
	}
	broker.RegisterResolver()
	service.ApplyCredentialChanges(settingsFor(db), broker)
	return broker, broker.StartEventLoop(ctx, bus)
}

// liveCredentials reads the configured credentials as the settings have
// them now. A database entry that would make the configuration invalid is
// an error, so the broker keeps what it runs with.
func liveCredentials(db *store.Store) func(ctx context.Context) ([]config.CredentialConfig, error) {
	if db == nil {
		return nil
	}
	return func(ctx context.Context) ([]config.CredentialConfig, error) {
		cfg, err := settingsFor(db).EffectiveStrict(ctx)
		if err != nil {
			return nil, err
		}
		return cfg.Credentials, nil
	}
}
