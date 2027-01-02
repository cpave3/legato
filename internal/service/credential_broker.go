package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// ApprovalSourceCredential is the source of approvals for credential access.
const ApprovalSourceCredential = "credential"

// What a request for access came to.
const (
	AccessGranted = "granted"
	AccessPending = "pending"
	AccessDenied  = "denied"
)

// The grants an approval can leave, from the loosest.
const (
	grantSession = "session"
	grantWindow  = "window"
	grantOnce    = "once"
	// grantAuto records what an auto rule allowed. It answers a request but
	// never allows a use: the rule decides each use, within its limits.
	grantAuto = "auto"
)

// defaultWindow is the window a session rule offers as a stricter choice.
const defaultWindow = 30 * time.Minute

// AccessRequest is an agent asking for a scope of a credential.
type AccessRequest struct {
	TaskID      string
	ExecutionID string
	Credential  string
	Operations  []string
	Resources   []string
	Reason      string
	Blocking    bool
	// amounts are those of the use a request is made for, so a rule whose
	// limit the use would pass gives way as it does for the use.
	amounts map[string]int64
	// noWait asks the person and returns pending at once, for a channel
	// that cannot hold its caller (a git push).
	noWait bool
	// wide is the scope a wide grant of the request would have, "" when it
	// is offered none (wideResource); asked is what the request named when
	// its grant is wider than that, for the audit row.
	wide  string
	asked []string
}

// AccessResult is what a request came to.
type AccessResult struct {
	Status     string `json:"status"`
	ApprovalID string `json:"approval_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// Grant says for how long, when granted: "this session", "30m", "once".
	Grant string `json:"grant,omitempty"`
}

// CredentialUse is one use of a credential.
type CredentialUse struct {
	TaskID      string
	ExecutionID string
	Credential  string
	Operation   string
	Resource    string
	Amounts     map[string]int64
	// Call is what the channel saw, for the audit log: "POST /v1/voices".
	Call string
	// Detail says more of what the use does, for the operator asked to
	// allow it: the workflow files a push changes.
	Detail string
}

// UseDecision says whether a use may go ahead.
type UseDecision struct {
	Allowed    bool   `json:"allowed"`
	ApprovalID string `json:"approval_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// AgentMessenger tells an agent something, queued if it is at work.
type AgentMessenger interface {
	QueueMessage(ctx context.Context, taskID, message string) error
}

// CredentialBrokerOptions configures a CredentialBroker.
type CredentialBrokerOptions struct {
	Credentials []config.CredentialConfig
	// Sources are vaults whose SSH Key items are credentials too.
	Sources []config.CredentialSourceConfig
	// ProfileDirs hold profiles that add to or replace the shipped ones.
	ProfileDirs []string
	// Stores read secrets by scheme. Missing schemes get the built-in stores.
	Stores map[string]credential.Store
	// OnePasswordToken is the service account token for op:// references,
	// or OnePasswordTokenFile the file that holds it.
	OnePasswordToken     string
	OnePasswordTokenFile string
	// OnePasswordBackend is how op:// references are read: "sdk" (the
	// default, 1Password's Go SDK) or "op" (the op command).
	OnePasswordBackend string
	// Messenger tells an agent of a decision it no longer waits for. Only a
	// host process (TUI, legato serve) sets it.
	Messenger AgentMessenger
	// WaitTimeout is how long a request waits for the person. Default 60s.
	WaitTimeout time.Duration
	// HTTPClient reaches token endpoints and APIs (nil: a default one).
	HTTPClient *http.Client
	Now        func() time.Time
	// Jira is the Jira integration's site and account, which a jira
	// credential signs in to when its settings name none.
	Jira JiraDefaults
	// Live reads the configured credentials as the settings have them now
	// (credential_live.go). The broker reads it before a use when the last
	// read is LiveEvery old (0: before every use) and applies a change it
	// finds; Reload reads it at once. nil: Credentials, fixed.
	Live      func(ctx context.Context) ([]config.CredentialConfig, error)
	LiveEvery time.Duration
}

// CredentialBroker decides what an agent may do with a credential, keeps the
// grants it holds, and records every request and use. Every Legato process
// that acts for an agent builds one over the same database.
type CredentialBroker struct {
	db        *store.Store
	approvals *ApprovalService
	// configured is the configured credentials now: replaced whole when
	// the settings change (credential_live.go), so a use is decided under
	// the old set or the new one, never a mix.
	configured atomic.Pointer[credentialSet]
	// live reads the configured credentials as the settings have them now;
	// nil keeps those the broker was built with.
	live      func(ctx context.Context) ([]config.CredentialConfig, error)
	liveEvery time.Duration
	liveMu    sync.Mutex
	liveAt    time.Time
	applyMu   sync.Mutex
	// reloaded are the effects of the last reload before a use, kept
	// for the save that made them (takeReloaded); under applyMu.
	reloaded   []SettingEffect
	reloadedAt time.Time
	// startChannels are the channels the credentials used at start: the
	// proxy and the SSH agent are served only when one did.
	startChannels map[string]bool
	// profileDirs and jira rebuild the set from a changed list.
	profileDirs []string
	jira        JiraDefaults
	stores      map[string]credential.Store

	// Credentials from vaults change while Legato runs.
	sources     []brokerSource
	mu          sync.RWMutex
	fromSources map[string]brokerCredential
	refreshMu   sync.Mutex
	// mcp gives the rules of MCP connections, credentials mcp:<name>.
	mcp MCPRuleSource
	// prModes is each repository's pull request mode (pull_requests.rules).
	prModes     PullRequestModeSource
	refreshedAt time.Time
	messenger   AgentMessenger
	wait        time.Duration
	now         func() time.Time
	httpClient  *http.Client
}

type brokerCredential struct {
	config  config.CredentialConfig
	ref     credential.Ref
	profile CredentialProfile
	rules   []config.CredentialRule
	// upstream and key, for a credential the http-proxy channel serves.
	upstream *url.URL
	key      credential.KeyPlace
	// username is who a basic key signs in as.
	username string
	// source is the vault a credential came from; item is its item there.
	source string
	item   *credential.OnePasswordItem
	// issuer makes what the agent's tools use from the secret; jwt is it
	// when it makes tokens (jwt-exchange), with their cache.
	issuer credential.Issuer
	jwt    *credential.JWTExchange
}

// brokerSource is a vault whose items are credentials.
type brokerSource struct {
	config config.CredentialSourceConfig
	vault  string
	kinds  []sourceKind
}

// sourceKind is one category of 1Password item a source gives, with the
// profile and rules its credentials take.
type sourceKind struct {
	sourceItemKind
	profile CredentialProfile
	rules   []config.CredentialRule
}

// sourceItemKind says how an item of a 1Password category is a credential:
// its profile, the field its secret is in, and the secret's type.
type sourceItemKind struct {
	category, profile, field, secretType string
}

// sourceItemKinds are the items a vault gives: SSH keys for Legato's SSH
// agent, and API keys, passwords and logins as secrets handed out on request.
// Other items (notes, documents, cards) are not credentials.
var sourceItemKinds = []sourceItemKind{
	{category: "SSH Key", profile: "ssh", field: "private key?ssh-format=openssh", secretType: credential.TypeKeyPair},
	{category: "API Credential", profile: "secret", field: "credential"},
	{category: "Password", profile: "secret", field: "password"},
	{category: "Login", profile: "secret", field: "password"},
}

// itemCategoryKey lets the names op and the SDK give a category match:
// "API Credential", "API_CREDENTIAL" and "ApiCredentials" are one.
func itemCategoryKey(name string) string {
	key := strings.ToLower(strings.NewReplacer(" ", "", "_", "").Replace(name))
	return strings.TrimSuffix(key, "s")
}

// sourceRules are the rules of a source an item of a profile takes: those
// that name an operation the profile's own rules name, or no operation.
// With none, the profile's own rules apply, so a source whose rules are all
// for SSH logins still gives secrets their usual rules.
func sourceRules(rules []config.CredentialRule, profile CredentialProfile) []config.CredentialRule {
	operations := map[string]bool{}
	for _, r := range profile.Policy {
		for _, op := range r.Operation {
			operations[op] = true
		}
	}
	var out []config.CredentialRule
	for _, r := range rules {
		applies := len(r.Operation) == 0
		for _, op := range r.Operation {
			applies = applies || operations[op]
		}
		if applies {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return profile.Policy
	}
	return out
}

// NewCredentialBroker checks the configured credentials against the
// profiles and builds the broker. A credential with an unknown profile, or a
// secret type its profile does not take, is an error.
func NewCredentialBroker(db *store.Store, approvals *ApprovalService, opts CredentialBrokerOptions) (*CredentialBroker, error) {
	profiles, err := LoadCredentialProfiles(opts.ProfileDirs...)
	if err != nil {
		return nil, err
	}
	b := &CredentialBroker{db: db, approvals: approvals, messenger: opts.Messenger, wait: opts.WaitTimeout, now: opts.Now, httpClient: opts.HTTPClient,
		live: opts.Live, liveEvery: opts.LiveEvery, profileDirs: opts.ProfileDirs, jira: opts.Jira}
	if b.wait <= 0 {
		b.wait = 60 * time.Second
	}
	if b.now == nil {
		b.now = time.Now
	}
	b.stores = map[string]credential.Store{
		"env": credential.EnvStore{}, "file": credential.FileStore{}, "systemd-creds": credential.SystemdCredsStore{},
		"op": onePasswordStore(opts), "keychain": credential.KeychainStore{},
	}
	for scheme, s := range opts.Stores {
		b.stores[scheme] = s
	}
	set, err := b.buildSet(profiles, opts.Credentials)
	if err != nil {
		return nil, err
	}
	b.configured.Store(set)
	b.liveAt = b.now()
	b.startChannels = channelsOf(set)
	for _, src := range opts.Sources {
		if src.Profile != "" && src.Profile != "ssh" && src.Profile != "secret" {
			return nil, fmt.Errorf("credential_sources %s: profile %q: a vault gives SSH keys (profile ssh) and secrets (profile secret)", src.Vault, src.Profile)
		}
		vault, err := credential.ParseVaultRef(src.Vault)
		if err != nil {
			return nil, fmt.Errorf("credential_sources: %w", err)
		}
		bs := brokerSource{config: src, vault: vault}
		for _, kind := range sourceItemKinds {
			if src.Profile != "" && src.Profile != kind.profile {
				continue
			}
			profile, ok := profiles[kind.profile]
			if !ok {
				return nil, fmt.Errorf("credential_sources %s: no profile %q", src.Vault, kind.profile)
			}
			bs.kinds = append(bs.kinds, sourceKind{sourceItemKind: kind, profile: profile, rules: sourceRules(src.Policy, profile)})
		}
		b.sources = append(b.sources, bs)
	}
	return b, nil
}

// expandRepositories turns a rule naming {repositories} into one rule for
// each repository a credential lists. With none listed the rule is dropped:
// nothing matches it, so nothing is allowed by it.
func expandRepositories(rules []config.CredentialRule, repositories []string) []config.CredentialRule {
	var out []config.CredentialRule
	for _, r := range rules {
		if !strings.Contains(r.Resource, "{repositories}") {
			out = append(out, r)
			continue
		}
		for _, repo := range repositories {
			each := r
			each.Resource = strings.ReplaceAll(r.Resource, "{repositories}", repo)
			out = append(out, each)
		}
	}
	return out
}

// onePasswordStore reads op:// references with the backend opts names.
func onePasswordStore(opts CredentialBrokerOptions) credential.Store {
	if opts.OnePasswordBackend == "op" {
		return credential.OnePasswordStore{Token: opts.OnePasswordToken, TokenFile: opts.OnePasswordTokenFile}
	}
	return &credential.OnePasswordSDKStore{Token: opts.OnePasswordToken, TokenFile: opts.OnePasswordTokenFile}
}

// sourceStaleAfter is how long a vault's list of keys is used before it is
// listed again, when a use needs it.
const sourceStaleAfter = 30 * time.Second

// vaultLister is a store that can list a vault's items (1Password).
type vaultLister interface {
	ListItems(ctx context.Context, vault string, categories ...string) ([]credential.OnePasswordItem, error)
	Field(ctx context.Context, vault, item, label string) (string, error)
}

// CredentialSourceSummary describes a vault credentials come from: the
// profiles its items take and their channels.
type CredentialSourceSummary struct {
	Vault    string   `json:"vault"`
	Profiles []string `json:"profiles"`
	Channels []string `json:"channels"`
}

// Sources lists the vaults credentials come from.
func (b *CredentialBroker) Sources() []CredentialSourceSummary {
	out := make([]CredentialSourceSummary, 0, len(b.sources))
	for _, src := range b.sources {
		summary := CredentialSourceSummary{Vault: src.config.Vault, Profiles: []string{}, Channels: []string{}}
		for _, kind := range src.kinds {
			if !listHas(summary.Profiles, kind.profile.Name) {
				summary.Profiles = append(summary.Profiles, kind.profile.Name)
			}
			for _, ch := range kind.profile.Channels {
				if !listHas(summary.Channels, ch) {
					summary.Channels = append(summary.Channels, ch)
				}
			}
		}
		out = append(out, summary)
	}
	return out
}

// hasSourceChannel reports whether a source gives credentials of a channel.
func (b *CredentialBroker) hasSourceChannel(channel string) bool {
	for _, src := range b.sources {
		for _, kind := range src.kinds {
			if listHas(kind.profile.Channels, channel) {
				return true
			}
		}
	}
	return false
}

// RefreshSources lists every vault again. A vault that cannot be listed
// keeps the credentials it gave last.
func (b *CredentialBroker) RefreshSources(ctx context.Context) error {
	if len(b.sources) == 0 {
		return nil
	}
	b.refreshMu.Lock()
	defer b.refreshMu.Unlock()
	return b.refreshLocked(ctx)
}

// refreshIfStale lists the vaults again when the last list is older than
// sourceStaleAfter. Callers that race wait for one list.
func (b *CredentialBroker) refreshIfStale(ctx context.Context) {
	if len(b.sources) == 0 {
		return
	}
	b.refreshMu.Lock()
	defer b.refreshMu.Unlock()
	if !b.refreshedAt.IsZero() && b.now().Sub(b.refreshedAt) < sourceStaleAfter {
		return
	}
	if err := b.refreshLocked(ctx); err != nil {
		log.Printf("credentials: %v", err)
	}
}

func (b *CredentialBroker) refreshLocked(ctx context.Context) error {
	b.mu.RLock()
	previous := b.fromSources
	b.mu.RUnlock()
	next := map[string]brokerCredential{}
	var errs []string
	for _, src := range b.sources {
		lister, ok := b.stores["op"].(vaultLister)
		if !ok {
			errs = append(errs, "no 1Password store in this Legato")
			continue
		}
		categories := make([]string, 0, len(src.kinds))
		kinds := map[string]sourceKind{}
		for _, kind := range src.kinds {
			categories = append(categories, kind.category)
			kinds[itemCategoryKey(kind.category)] = kind
		}
		items, err := lister.ListItems(ctx, src.vault, categories...)
		if err != nil {
			errs = append(errs, err.Error())
			for name, bc := range previous {
				if bc.source == src.config.Vault {
					next[name] = bc
				}
			}
			continue
		}
		for i := range items {
			item := items[i]
			kind, ok := kinds[itemCategoryKey(item.Category)]
			if !ok {
				continue
			}
			name := itemCredentialName(item)
			if _, configured := b.set(ctx).byName[name]; configured {
				continue
			}
			if _, taken := next[name]; taken {
				log.Printf("credentials: %s: two items are named %s; the first is used", src.config.Vault, name)
				continue
			}
			ref, err := credential.ParseRef("op://" + item.VaultID + "/" + item.ID + "/" + kind.field)
			if err != nil {
				continue
			}
			next[name] = brokerCredential{
				config: config.CredentialConfig{Name: name, Secret: ref.String(), Profile: kind.profile.Name, Type: kind.secretType, Policy: kind.rules},
				ref:    ref, profile: kind.profile, rules: kind.rules, source: src.config.Vault, item: &item, issuer: credential.StaticIssuer{},
			}
		}
	}
	b.mu.Lock()
	b.fromSources = next
	b.mu.Unlock()
	b.refreshedAt = b.now()
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

var credentialNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// itemCredentialName makes an item's title a credential name, or uses its
// identifier when nothing of the title is left.
func itemCredentialName(item credential.OnePasswordItem) string {
	name := strings.Trim(credentialNameUnsafe.ReplaceAllString(strings.TrimSpace(item.Title), "-"), "-._")
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		return item.ID
	}
	return name
}

// lookup finds a credential by name: a configured one, else one from a
// vault, listing the vaults again once when it is not known.
func (b *CredentialBroker) lookup(ctx context.Context, name string) (brokerCredential, bool) {
	if c, ok := b.set(ctx).byName[name]; ok {
		return c, true
	}
	if strings.HasPrefix(name, mcpCredentialPrefix) {
		b.mu.RLock()
		src := b.mcp
		b.mu.RUnlock()
		if src == nil {
			return brokerCredential{}, false
		}
		rules, ok := src.MCPRules(ctx, strings.TrimPrefix(name, mcpCredentialPrefix))
		if !ok {
			return brokerCredential{}, false
		}
		return brokerCredential{config: config.CredentialConfig{Name: name, Profile: mcpProfile.Name}, profile: mcpProfile, rules: rules}, true
	}
	b.mu.RLock()
	c, ok := b.fromSources[name]
	b.mu.RUnlock()
	if ok || len(b.sources) == 0 {
		return c, ok
	}
	b.refreshIfStale(ctx)
	b.mu.RLock()
	defer b.mu.RUnlock()
	c, ok = b.fromSources[name]
	return c, ok
}

// MCPRuleSource gives the broker rules of an MCP connection.
type MCPRuleSource interface {
	MCPRules(ctx context.Context, connection string) ([]config.CredentialRule, bool)
}

// SetMCPRules makes MCP connections credentials of the broker, mcp:<name>,
// with the registry's rules: none means nothing is allowed.
func (b *CredentialBroker) SetMCPRules(src MCPRuleSource) {
	b.mu.Lock()
	b.mcp = src
	b.mu.Unlock()
}

// permits says whether a use could go ahead: a running execution, no
// outright refusal, and a rule that does not deny it. It asks no one,
// spends no grant and records nothing: for listing tools.
func (b *CredentialBroker) permits(ctx context.Context, executionID, taskID, name, operation, resource string) bool {
	c, ok := b.lookup(ctx, name)
	if !ok || c.profile.HostOnly || !b.executionRunning(ctx, executionID, taskID) || b.readOnlyRefusal(ctx, executionID, operation) != "" ||
		b.trialOperationRefusal(ctx, executionID, operation) != "" {
		return false
	}
	r := b.selectRule(ctx, c, pair{operation, resource}, nil)
	return r != nil && r.Approve != "deny" && b.trialRuleRefusal(ctx, executionID, name, operation, resource, r) == ""
}

// GitHubRepositories are the repositories (owner/name, owner/*) the
// GitHub credentials that make git tokens list: what Legato's repository
// cache can clone. A worker advertises them to its mains.
func (b *CredentialBroker) GitHubRepositories() []string {
	out := []string{}
	for _, bc := range b.all() {
		if bc.jwt != nil && bc.profile.Git != "" {
			out = append(out, bc.config.Settings.Repositories...)
		}
	}
	return out
}

// all lists every credential known now, by name.
func (b *CredentialBroker) all() []brokerCredential {
	set := b.set(context.Background())
	out := make([]brokerCredential, 0, len(set.names))
	for _, name := range set.names {
		out = append(out, set.byName[name])
	}
	b.mu.RLock()
	var extra []string
	for name := range b.fromSources {
		extra = append(extra, name)
	}
	sort.Strings(extra)
	for _, name := range extra {
		out = append(out, b.fromSources[name])
	}
	b.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].config.Name < out[j].config.Name })
	return out
}

// proxySettings works out where the proxy sends a credential's requests,
// where the key goes and who a basic key signs in as: the credential's
// settings, else its profile's, else (a jira or confluence credential) the Jira
// integration's.
func (bc *brokerCredential) proxySettings(jira JiraDefaults) error {
	jiraUpstream, jiraUser := jira.defaults(bc.profile.Name)
	upstream := firstNonEmpty(bc.config.Settings.Upstream, bc.profile.Upstream, jiraUpstream)
	if upstream == "" && atlassianProfile(bc.profile.Name) {
		return fmt.Errorf("profile %s needs settings.upstream or jira.base_url, the Atlassian site", bc.profile.Name)
	}
	if upstream == "" {
		return fmt.Errorf("profile %s needs settings.upstream", bc.profile.Name)
	}
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("upstream %q: want an https address", upstream)
	}
	bc.upstream = u
	bc.key = bc.profile.Key
	if k := bc.config.Settings.Key; k != (config.CredentialKeyPlace{}) {
		bc.key = credential.KeyPlace{Header: k.Header, Format: k.Format, Query: k.Query, Scheme: k.Scheme}
	}
	if err := bc.key.Validate(); err != nil {
		return fmt.Errorf("profile %s: %w (settings.key)", bc.profile.Name, err)
	}
	bc.username = firstNonEmpty(bc.config.Settings.Username, jiraUser)
	if bc.key.Scheme == credential.SchemeBasic && bc.username == "" {
		if atlassianProfile(bc.profile.Name) {
			return fmt.Errorf("profile %s needs settings.username or jira.email, the Atlassian account's email", bc.profile.Name)
		}
		return fmt.Errorf("profile %s: a basic key needs settings.username", bc.profile.Name)
	}
	return nil
}

// RegisterResolver makes this process apply decisions on credential
// approvals. Only a host process (TUI, legato serve) calls it.
func (b *CredentialBroker) RegisterResolver() {
	b.approvals.RegisterResolver(ApprovalSourceCredential, credentialResolver{b: b})
}

// StartEventLoop ends the grants of agents that end, until stop is called.
func (b *CredentialBroker) StartEventLoop(ctx context.Context, bus *events.Bus) (stop func()) {
	if bus == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	died := bus.Subscribe(events.EventAgentDied)
	go func() {
		// A vault is listed at start and every two minutes, so the person
		// sees its keys; a use lists it again when the list is stale.
		var refresh <-chan time.Time
		if len(b.sources) > 0 {
			// codeeval-ignore lost-errors/log-and-continue: a vault's keys are listed again every two minutes, and a use lists a stale list again
			if err := b.RefreshSources(ctx); err != nil {
				log.Printf("credentials: %v", err)
			}
			tick := time.NewTicker(2 * time.Minute)
			defer tick.Stop()
			refresh = tick.C
		}
		for {
			select {
			case <-refresh:
				// codeeval-ignore lost-errors/log-and-continue: the next two-minute tick lists it again
				if err := b.RefreshSources(ctx); err != nil {
					log.Printf("credentials: %v", err)
				}
				continue
			case <-ctx.Done():
				return
			case _, ok := <-died:
				if !ok {
					return
				}
				b.endGrantsOfEndedAgents(ctx)
			}
		}
	}()
	return func() { cancel(); bus.Unsubscribe(died) }
}

func (b *CredentialBroker) endGrantsOfEndedAgents(ctx context.Context) {
	grants, err := b.db.ListLiveCredentialGrants(ctx, b.now())
	if err != nil {
		return
	}
	ended := map[string]bool{}
	for _, g := range grants {
		if ended[g.ExecutionID] {
			continue
		}
		if !b.executionRunning(ctx, g.ExecutionID, "") {
			ended[g.ExecutionID] = true
			_ = b.db.EndCredentialGrants(ctx, g.ExecutionID)
		}
	}
}

// CredentialSummary describes a configured credential, never its value.
type CredentialSummary struct {
	Name    string                  `json:"name"`
	Profile string                  `json:"profile"`
	Store   string                  `json:"store"`
	Secret  string                  `json:"secret"`
	Rules   []config.CredentialRule `json:"rules"`
	// Channels say how an agent gets it; Env names the variables a session
	// gets for it (a placeholder key and the proxy's address).
	Channels []string `json:"channels"`
	Env      []string `json:"env,omitempty"`
	// Source is the vault a credential came from, "" for a configured one.
	Source string `json:"source,omitempty"`
	// Git is the git host pushes of the credential go to (GitHub), and
	// Repositories the ones it may be used for.
	Git          string   `json:"git,omitempty"`
	Repositories []string `json:"repositories,omitempty"`
}

// Credentials lists the configured credentials.
func (b *CredentialBroker) Credentials() []CredentialSummary {
	all := b.all()
	out := make([]CredentialSummary, 0, len(all))
	for _, c := range all {
		out = append(out, CredentialSummary{Name: c.config.Name, Profile: c.profile.Name, Store: c.ref.Scheme, Secret: c.ref.String(), Rules: c.rules,
			Channels: c.profile.Channels, Env: c.envNames(), Source: c.source, Git: c.profile.Git, Repositories: c.config.Settings.Repositories})
	}
	return out
}

// DescribeCredentials summarizes configured credentials without a store,
// for text that tells agents about them.
func DescribeCredentials(credentials []config.CredentialConfig, sources []config.CredentialSourceConfig, profileDirs []string, jira JiraDefaults) ([]CredentialSummary, []CredentialSourceSummary, error) {
	b, err := NewCredentialBroker(nil, nil, CredentialBrokerOptions{Credentials: credentials, Sources: sources, ProfileDirs: profileDirs, Jira: jira})
	if err != nil {
		return nil, nil, err
	}
	return b.Credentials(), b.Sources(), nil
}

// envNames are the variables a session gets for a proxied credential, with
// the key's variable first.
func (bc brokerCredential) envNames() []string {
	if !listHas(bc.profile.Channels, ChannelHTTPProxy) {
		return nil
	}
	var names []string
	for key, value := range bc.profile.Env {
		name := strings.ReplaceAll(key, "{NAME}", credentialEnvName(bc.config.Name))
		if strings.Contains(value, "{placeholder}") {
			names = append([]string{name}, names...)
		} else {
			names = append(names, name)
		}
	}
	if len(names) > 1 {
		sort.Strings(names[1:])
	}
	return names
}

// pair is one operation on one resource.
type pair struct{ operation, resource string }

func pairs(operations, resources []string) []pair {
	if len(resources) == 0 {
		resources = []string{""}
	}
	var out []pair
	for _, op := range operations {
		for _, r := range resources {
			out = append(out, pair{op, r})
		}
	}
	return out
}

// strictness orders modes from loosest to strictest.
var strictness = map[string]int{"auto": 0, "session": 1, "window": 2, "request": 3, "deny": 4}

// selectRule returns the most specific rule that matches a use, passing over
// rules whose limits are spent. nil when none matches.
func (b *CredentialBroker) selectRule(ctx context.Context, c brokerCredential, p pair, amounts map[string]int64) *config.CredentialRule {
	best, bestScore := -1, -1
	for i, r := range c.rules {
		if len(r.Operation) > 0 && !listHas(r.Operation, p.operation) {
			continue
		}
		if !credential.Covers(r.Resource, p.resource) {
			continue
		}
		if b.limitSpent(ctx, c.config.Name, r, amounts) {
			continue
		}
		score := credential.Specificity(r.Resource)
		if len(r.Operation) > 0 {
			score++
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil
	}
	return &c.rules[best]
}

// limitSpent reports whether a use of these amounts would take a rule's
// meters past a limit. A use counts one request whatever it says.
func (b *CredentialBroker) limitSpent(ctx context.Context, name string, r config.CredentialRule, amounts map[string]int64) bool {
	for _, limit := range r.Limits {
		total, err := b.db.CredentialMeterTotal(ctx, name, limit.Meter, b.now().Add(-limit.Period))
		if err != nil {
			continue
		}
		add := amounts[limit.Meter]
		if limit.Meter == "requests" {
			add = 1
		}
		if total+add > limit.Count || (add == 0 && total >= limit.Count) {
			return true
		}
	}
	return false
}

// meter records what an allowed use measured: one request and its amounts.
func (b *CredentialBroker) meter(ctx context.Context, name string, amounts map[string]int64) {
	// codeeval-ignore lost-errors/log-and-continue: the use was allowed before it is metered, and meter has no way to take that back. A request not counted is a request the limits never see: while the store refuses writes, a credential's limits are not reached at all. Known gap, not repaired by any sweep
	if err := b.db.AddCredentialMeter(ctx, name, "requests", 1, b.now()); err != nil {
		log.Printf("credentials: meter: %v", err)
	}
	b.RecordMeasured(ctx, name, amounts)
}

// RecordMeasured adds what a channel measured after a use ended (response
// bytes) to the credential's totals. Requests are counted by the use.
func (b *CredentialBroker) RecordMeasured(ctx context.Context, name string, amounts map[string]int64) {
	for meter, amount := range amounts {
		if meter == "requests" || amount <= 0 {
			continue
		}
		// codeeval-ignore lost-errors/log-and-continue: the use has ended, so there is nothing left to refuse. An amount not counted is one the limits never see (the same gap as meter's)
		if err := b.db.AddCredentialMeter(ctx, name, meter, amount, b.now()); err != nil {
			log.Printf("credentials: meter: %v", err)
		}
	}
}

// executionRunning reports whether an execution runs, for taskID when set.
func (b *CredentialBroker) executionRunning(ctx context.Context, executionID, taskID string) bool {
	if executionID == "" {
		return false
	}
	execution, err := b.db.GetExecution(ctx, executionID)
	if err != nil || execution.Status != store.ExecutionRunning {
		return false
	}
	return taskID == "" || taskID == execution.TaskID || taskID == execution.ExecutionTaskID || taskID == execution.SwarmSubtaskID
}

// grantRecordWait is how long a request that was approved waits for its
// grant to be recorded, which follows the decision at once.
const grantRecordWait = 10 * time.Second

// Request asks for a scope. Rules that say auto grant at once and rules that
// say deny refuse; otherwise the person is asked, and Request waits up to the
// wait timeout for the decision before it returns pending.
func (b *CredentialBroker) Request(ctx context.Context, req AccessRequest) (AccessResult, error) {
	c, ok := b.lookup(ctx, req.Credential)
	if !ok {
		return AccessResult{}, fmt.Errorf("no credential named %q (legato credential list names them)", req.Credential)
	}
	if len(req.Operations) == 0 {
		return AccessResult{}, errors.New("a request names at least one operation")
	}
	b.audit(ctx, req.TaskID, req.ExecutionID, store.CredentialAuditEntry{Event: "request", Credential: req.Credential, Operation: strings.Join(req.Operations, ","), Resource: strings.Join(req.Resources, " "), Detail: clip(req.Reason, 500)})
	if !b.executionRunning(ctx, req.ExecutionID, req.TaskID) {
		return b.refuse(ctx, req, "the agent is not running"), nil
	}
	if c.profile.HostOnly {
		return b.refuse(ctx, req, hostOnlyReason(req.Credential)), nil
	}
	for _, op := range req.Operations {
		if reason := b.readOnlyRefusal(ctx, req.ExecutionID, op); reason != "" {
			return b.refuse(ctx, req, reason), nil
		}
		if reason := b.trialOperationRefusal(ctx, req.ExecutionID, op); reason != "" {
			return b.refuse(ctx, req, reason), nil
		}
	}
	ps := pairs(req.Operations, req.Resources)
	var strictest *config.CredentialRule
	rules := make([]*config.CredentialRule, 0, len(ps))
	for _, p := range ps {
		r := b.selectRule(ctx, c, p, req.amounts)
		if r == nil {
			return b.refuse(ctx, req, fmt.Sprintf("no rule of %s allows %s on %s", req.Credential, p.operation, orAll(p.resource))), nil
		}
		if r.Approve == "deny" {
			return b.refuse(ctx, req, fmt.Sprintf("%s does not allow %s on %s", req.Credential, p.operation, orAll(p.resource))), nil
		}
		if reason := b.trialRuleRefusal(ctx, req.ExecutionID, req.Credential, p.operation, p.resource, r); reason != "" {
			return b.refuse(ctx, req, reason), nil
		}
		if strictest == nil || strictness[r.Approve] > strictness[strictest.Approve] {
			strictest = r
		}
		rules = append(rules, r)
	}
	if b.covered(ctx, req, rules) {
		return AccessResult{Status: AccessGranted, Grant: "already granted"}, nil
	}
	if strictest.Approve == "auto" {
		if err := b.grant(ctx, req, grantAuto, 0, "", "rule", ""); err != nil {
			return AccessResult{}, err
		}
		return AccessResult{Status: AccessGranted, Grant: "this session"}, nil
	}
	req.wide = wideResource(c, req, rules)
	approval, err := b.submit(ctx, req, c, *strictest)
	if err != nil {
		return AccessResult{}, err
	}
	b.audit(ctx, req.TaskID, req.ExecutionID, store.CredentialAuditEntry{Event: "pending", Credential: req.Credential, Operation: strings.Join(req.Operations, ","), Resource: strings.Join(req.Resources, " "), ApprovalID: approval.ID})
	if req.noWait {
		return AccessResult{Status: AccessPending, ApprovalID: approval.ID}, nil
	}
	decided, err := b.approvals.Wait(ctx, approval.ID, b.wait)
	if err != nil {
		return AccessResult{}, err
	}
	return b.outcome(ctx, req, decided, rules)
}

// outcome is what a request came to once its approval was waited for: the
// grant of an approval, pending, or the refusal. A request another
// approval's wide grant settled was withdrawn, not refused: it goes on under
// that grant.
func (b *CredentialBroker) outcome(ctx context.Context, req AccessRequest, decided *Approval, rules []*config.CredentialRule) (AccessResult, error) {
	switch {
	case decided.Status == store.ApprovalApproved:
		recorded, err := b.awaitGrant(ctx, decided.ID)
		if err != nil {
			return AccessResult{}, err
		}
		if !recorded {
			return AccessResult{Status: AccessDenied, ApprovalID: decided.ID, Reason: "the operator allowed it, but the grant could not be recorded: ask again"}, nil
		}
		return AccessResult{Status: AccessGranted, ApprovalID: decided.ID, Grant: grantPhrase(decided)}, nil
	case decided.Status == store.ApprovalPending:
		return AccessResult{Status: AccessPending, ApprovalID: decided.ID}, nil
	case decided.Status == store.ApprovalWithdrawn && b.covered(ctx, req, rules):
		return AccessResult{Status: AccessGranted, ApprovalID: decided.ID, Grant: "already granted"}, nil
	}
	note := ""
	if decided.Decision != nil {
		note = decided.Decision.Feedback
	}
	return AccessResult{Status: AccessDenied, ApprovalID: decided.ID, Reason: firstNonEmpty(note, "the operator did not allow it")}, nil
}

// awaitGrant waits for the grant of an approved request: the decision closes
// the approval first, in this process or another, and its resolver records
// the grant after. False when it was not recorded, as when that failed.
func (b *CredentialBroker) awaitGrant(ctx context.Context, approvalID string) (bool, error) {
	deadline := time.NewTimer(grantRecordWait)
	defer deadline.Stop()
	tick := time.NewTicker(b.approvals.opts.PollInterval)
	defer tick.Stop()
	for {
		if recorded, err := b.db.CredentialGrantRecorded(ctx, approvalID); recorded || err != nil {
			return recorded, err
		}
		approval, err := b.approvals.Get(ctx, approvalID)
		if err != nil {
			return false, err
		}
		if approval.Status != store.ApprovalApproved {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return false, nil
		case <-tick.C:
		}
	}
}

func (b *CredentialBroker) refuse(ctx context.Context, req AccessRequest, reason string) AccessResult {
	b.audit(ctx, req.TaskID, req.ExecutionID, store.CredentialAuditEntry{Event: "refuse", Credential: req.Credential, Operation: strings.Join(req.Operations, ","), Resource: strings.Join(req.Resources, " "), Detail: reason})
	return AccessResult{Status: AccessDenied, Reason: reason}
}

// covered reports whether live grants of the request's execution cover
// every pair it names, each by a grant that fits the pair's rule (rules[i]
// decides the i-th of pairs(req.Operations, req.Resources)).
func (b *CredentialBroker) covered(ctx context.Context, req AccessRequest, rules []*config.CredentialRule) bool {
	grants, err := b.db.LiveCredentialGrants(ctx, req.ExecutionID, req.Credential, b.now())
	if err != nil {
		return false
	}
	for i, p := range pairs(req.Operations, req.Resources) {
		if findGrant(b.fittingGrants(ctx, grants, rules[i]), p) == nil {
			return false
		}
	}
	return true
}

func findGrant(grants []store.CredentialGrant, p pair) *store.CredentialGrant {
	for i := range grants {
		var ops, resources []string
		_ = json.Unmarshal([]byte(grants[i].OperationsJSON), &ops)
		_ = json.Unmarshal([]byte(grants[i].ResourcesJSON), &resources)
		if !listHas(ops, p.operation) {
			continue
		}
		if len(resources) == 0 {
			resources = []string{""}
		}
		for _, r := range resources {
			if r == p.resource || (r != "" && credential.Covers(r, p.resource)) || (r == "" && p.resource == "") {
				return &grants[i]
			}
		}
	}
	return nil
}

// grant records a grant of req's scope; req.asked is what the request named
// when the grant is wider than it (a wide option), for the audit row.
func (b *CredentialBroker) grant(ctx context.Context, req AccessRequest, kind string, window time.Duration, approvalID, decidedBy, verification string) error {
	ops, _ := json.Marshal(req.Operations)
	resources := req.Resources
	if resources == nil {
		resources = []string{}
	}
	res, _ := json.Marshal(resources)
	g := store.CredentialGrant{ID: newGrantID(), ExecutionID: req.ExecutionID, TaskID: req.TaskID, Credential: req.Credential,
		OperationsJSON: string(ops), ResourcesJSON: string(res), Mode: kind, ApprovalID: approvalID}
	switch kind {
	case grantWindow:
		expires := b.now().Add(window).UTC().Format(time.RFC3339Nano)
		g.ExpiresAt = &expires
	case grantOnce:
		one := 1
		g.UsesLeft = &one
	}
	if err := b.db.InsertCredentialGrant(ctx, g); err != nil {
		return err
	}
	detail := kind
	if kind == grantWindow {
		detail += " " + window.String()
	}
	if len(req.asked) > 0 {
		detail += " · wide, asked for " + orAll(strings.Join(req.asked, " "))
	}
	b.audit(ctx, req.TaskID, req.ExecutionID, store.CredentialAuditEntry{Event: "grant", Credential: req.Credential, Operation: strings.Join(req.Operations, ","), Resource: strings.Join(req.Resources, " "), ApprovalID: approvalID, DecidedBy: decidedBy, Verification: verification, Detail: detail})
	return nil
}

// credentialRequestDetails is what a credential approval's details hold.
type credentialRequestDetails struct {
	Credential    string   `json:"credential"`
	Profile       string   `json:"profile"`
	Operations    []string `json:"operations"`
	Resources     []string `json:"resources"`
	Reason        string   `json:"reason,omitempty"`
	Broader       bool     `json:"broader,omitempty"`
	Mode          string   `json:"mode"`
	WindowSeconds int      `json:"window_seconds,omitempty"`
	Signed        bool     `json:"signed,omitempty"`
	ScopeHash     string   `json:"scope_hash"`
	// WideResource is the scope the wide options grant in place of
	// Resources: the matched rule's resource pattern, "**" when it names
	// none. Empty when the approval offers no wide option.
	WideResource string `json:"wide_resource,omitempty"`
	TaskTitle    string `json:"task_title,omitempty"`
	AgentKind    string `json:"agent_kind,omitempty"`
	// NoWait says the requester did not wait for the decision (a push, which
	// git cannot hold): the agent is told of it however soon it comes.
	NoWait bool `json:"no_wait,omitempty"`
}

// submit asks the person, reusing a pending approval of the same scope.
func (b *CredentialBroker) submit(ctx context.Context, req AccessRequest, c brokerCredential, r config.CredentialRule) (*Approval, error) {
	scope := scopeHash(req)
	pending, err := b.approvals.List(ctx, store.ApprovalFilter{Status: store.ApprovalPending, ExecutionID: req.ExecutionID, Source: ApprovalSourceCredential})
	if err == nil {
		for i := range pending {
			var d credentialRequestDetails
			if json.Unmarshal(pending[i].Details, &d) == nil && d.ScopeHash == scope {
				return &pending[i], nil
			}
		}
	}
	window := r.WindowDuration
	if window <= 0 {
		window = defaultWindow
	}
	broader := false
	for _, resource := range req.Resources {
		broader = broader || credential.IsPattern(resource)
	}
	details := credentialRequestDetails{
		Credential: req.Credential, Profile: c.profile.Name, Operations: req.Operations, Resources: req.Resources,
		Reason: clip(req.Reason, 500), Broader: broader, Mode: r.Approve, WindowSeconds: int(window.Seconds()), Signed: needsSignature(r, b.devicesEnrolled(ctx)), ScopeHash: scope,
		NoWait: req.noWait,
	}
	if r.Approve != "request" {
		details.WideResource = req.wide
	}
	if task, err := b.db.GetTask(ctx, req.TaskID); err == nil {
		details.TaskTitle = task.Title
	}
	if execution, err := b.db.GetExecution(ctx, req.ExecutionID); err == nil {
		details.AgentKind = execution.AgentKind
	}
	approval, _, err := b.approvals.Submit(ctx, ApprovalInput{
		Source: ApprovalSourceCredential, SourceKey: req.ExecutionID + "/" + scope + "/" + strconv.FormatInt(b.now().UnixNano(), 36),
		TaskID: req.TaskID, ExecutionID: req.ExecutionID,
		Title:   "Use " + req.Credential,
		Summary: strings.Join(req.Operations, ", ") + " on " + orAll(strings.Join(req.Resources, ", ")),
		Details: details, Options: grantOptions(r.Approve, window, wideScope{resource: details.WideResource, credential: req.Credential, operations: req.Operations}), Blocking: req.Blocking, Signed: details.Signed,
	})
	return approval, err
}

// decidedBy names where a decision was made, with the device that signed it.
func decidedBy(decision ApprovalDecision) string {
	if decision.Device == "" {
		return decision.By
	}
	return strings.TrimSpace(decision.By + " " + decision.Device)
}

// needsSignature says whether a rule's approvals may be allowed only by a
// signed decision: what the rule says, else request rules once a device is
// enrolled (so nothing changes before the first enrollment).
func needsSignature(r config.CredentialRule, enrolled bool) bool {
	if r.Signed != nil {
		return *r.Signed
	}
	return enrolled && r.Approve == "request"
}

// devicesEnrolled reports whether any device can sign decisions.
func (b *CredentialBroker) devicesEnrolled(ctx context.Context) bool {
	devices, err := b.db.ListApprovalDevices(ctx, store.DeviceActive)
	return err == nil && len(devices) > 0
}

// The wide options: a session or window grant on the rule's whole resource
// scope, not only the resources asked for.
const (
	optionSessionWide = grantSession + "-wide"
	optionWindowWide  = grantWindow + "-wide"
)

// grantKind is the kind of grant an allow option gives, and whether it is
// on the approval's wide resource.
func grantKind(option string) (kind string, wide bool) {
	switch option {
	case optionSessionWide:
		return grantSession, true
	case optionWindowWide:
		return grantWindow, true
	}
	return option, false
}

// wideScope is what an approval's wide options would grant. No resource: no
// wide options.
type wideScope struct {
	resource   string
	credential string
	operations []string
}

func (w wideScope) option(id, duration string) ApprovalOption {
	ops := strings.Join(w.operations, ", ")
	description := "Any " + ops + " with " + w.credential + " on any resource"
	if w.resource != "**" {
		description = "Any " + ops + " with " + w.credential + " within " + w.resource
	}
	return ApprovalOption{ID: id, Label: duration + ", any " + ops, Kind: ApprovalAllow, Description: description}
}

// wideResource is the scope a wide grant of req would have, "" when it is
// offered none: the resource pattern of the one rule that decides every
// pair, "**" when that rule names none. Only for a credential an agent uses
// through the HTTP proxy, and not a Git host's, whose grants are per branch
// on purpose; and not when the request already names that scope.
func wideResource(c brokerCredential, req AccessRequest, rules []*config.CredentialRule) string {
	if c.profile.Git != "" || !listHas(c.profile.Channels, ChannelHTTPProxy) || len(rules) == 0 {
		return ""
	}
	for _, r := range rules[1:] {
		if r != rules[0] {
			return ""
		}
	}
	wide := rules[0].Resource
	if wide == "" {
		wide = "**"
	}
	if len(req.Resources) == 1 && req.Resources[0] == wide {
		return ""
	}
	return wide
}

// grantOptions are the rule's mode and every stricter one, then the wide
// forms of those that last (a session, a window) when the approval has a
// wide scope, then deny. The narrow options come first, so an allow that
// names no option stays narrow.
func grantOptions(mode string, window time.Duration, wide wideScope) []ApprovalOption {
	var options, wider []ApprovalOption
	switch mode {
	case "session":
		options = append(options, ApprovalOption{ID: grantSession, Label: "For this session", Kind: ApprovalAllow})
		wider = append(wider, wide.option(optionSessionWide, "For this session"))
		fallthrough
	case "window":
		options = append(options, ApprovalOption{ID: grantWindow, Label: "For " + humanDuration(window), Kind: ApprovalAllow})
		wider = append(wider, wide.option(optionWindowWide, "For "+humanDuration(window)))
		fallthrough
	case "request":
		options = append(options, ApprovalOption{ID: grantOnce, Label: "Once", Kind: ApprovalAllow})
	}
	if wide.resource != "" {
		options = append(options, wider...)
	}
	return append(options, ApprovalOption{ID: "deny", Label: "Deny", Kind: ApprovalDeny})
}

// SetPullRequestModes gives the broker each repository's pull request mode:
// with draft, a pull request that is not a draft (pr.create) is refused
// before the rules are read; with ready or agent, a branch grant also
// allows pr.create. Nil: no mode, as before there was one.
func (b *CredentialBroker) SetPullRequestModes(src PullRequestModeSource) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prModes = src
}

func (b *CredentialBroker) pullRequestMode(ctx context.Context, repo string) string {
	b.mu.RLock()
	src := b.prModes
	b.mu.RUnlock()
	if src == nil {
		return ""
	}
	return src.PullRequestMode(ctx, repo)
}

// pullRequestModeRefusal refuses a pull request that is not a draft in a
// repository whose mode is draft.
func (b *CredentialBroker) pullRequestModeRefusal(ctx context.Context, operation, resource string) string {
	if operation != credential.OperationPRCreate {
		return ""
	}
	repo, err := repoOf(resource)
	if err != nil || b.pullRequestMode(ctx, repo) != config.PullRequestsDraft {
		return ""
	}
	return pullRequestDraftRefusal(repo)
}

// Authorize checks one use against the rules and the execution's grants. A
// use no grant covers becomes a request for exactly that use.
func (b *CredentialBroker) Authorize(ctx context.Context, use CredentialUse) (UseDecision, error) {
	r, reason, err := b.screenUse(ctx, use)
	if err != nil || reason != "" {
		return UseDecision{Reason: reason}, err
	}
	entry := useAuditEntry(use)
	if r.Approve == "auto" {
		entry.Event, entry.Detail = "use", withCall("auto", use.Call)
		b.audit(ctx, use.TaskID, use.ExecutionID, entry)
		b.meter(ctx, use.Credential, use.Amounts)
		return UseDecision{Allowed: true}, nil
	}
	if ok, err := b.useGrant(ctx, use, r, entry); ok || err != nil {
		return UseDecision{Allowed: ok}, err
	}
	result, err := b.Request(ctx, AccessRequest{TaskID: use.TaskID, ExecutionID: use.ExecutionID, Credential: use.Credential,
		Operations: []string{use.Operation}, Resources: nonEmpty(use.Resource), Reason: unaskedReason(use), Blocking: true, amounts: use.Amounts})
	if err != nil {
		return UseDecision{}, err
	}
	if result.Status == AccessGranted {
		if ok, err := b.useGrant(ctx, use, r, entry); ok || err != nil {
			return UseDecision{Allowed: ok, ApprovalID: result.ApprovalID}, err
		}
	}
	return UseDecision{ApprovalID: result.ApprovalID, Reason: firstNonEmpty(result.Reason, "waiting for the operator")}, nil
}

// CheckUse decides a use as Authorize would, without spending a grant or
// recording a use: for a channel that must decide several uses together
// (the refs of a push) before it spends any. A use no grant covers asks the
// person without waiting. A refusal is recorded, as it is final.
func (b *CredentialBroker) CheckUse(ctx context.Context, use CredentialUse) (UseDecision, error) {
	r, reason, err := b.screenUse(ctx, use)
	if err != nil || reason != "" {
		return UseDecision{Reason: reason}, err
	}
	if r.Approve == "auto" {
		return UseDecision{Allowed: true}, nil
	}
	grants, err := b.db.LiveCredentialGrants(ctx, use.ExecutionID, use.Credential, b.now())
	if err != nil {
		return UseDecision{}, err
	}
	if findGrant(b.fittingGrants(ctx, personGrants(grants), r), pair{use.Operation, use.Resource}) != nil {
		return UseDecision{Allowed: true}, nil
	}
	result, err := b.Request(ctx, AccessRequest{TaskID: use.TaskID, ExecutionID: use.ExecutionID, Credential: use.Credential,
		Operations: []string{use.Operation}, Resources: nonEmpty(use.Resource), Reason: unaskedReason(use), Blocking: true, amounts: use.Amounts, noWait: true})
	if err != nil {
		return UseDecision{}, err
	}
	if result.Status == AccessGranted {
		return UseDecision{Allowed: true, ApprovalID: result.ApprovalID}, nil
	}
	return UseDecision{ApprovalID: result.ApprovalID, Reason: firstNonEmpty(result.Reason, "waiting for the operator")}, nil
}

// screenUse runs the refusals Authorize and CheckUse share, in order: an
// unknown credential (an error), an agent that is not running, a host-only
// credential, a read-only execution, a trial's non-read (credential_trial.go),
// a pull request mode, then no rule, a deny rule, or, for a trial, a rule
// that would ask. A refusal is recorded in the audit log with the use's call,
// as it is final, and its reason returned bare; otherwise the rule that
// decides the use is returned, never a deny rule.
func (b *CredentialBroker) screenUse(ctx context.Context, use CredentialUse) (*config.CredentialRule, string, error) {
	c, ok := b.lookup(ctx, use.Credential)
	if !ok {
		return nil, "", fmt.Errorf("no credential named %q", use.Credential)
	}
	var r *config.CredentialRule
	reason := b.useRefusal(ctx, c, use)
	if reason == "" {
		r = b.selectRule(ctx, c, pair{use.Operation, use.Resource}, use.Amounts)
		switch {
		case r == nil:
			reason = noRuleReason(c, use.Operation, use.Resource)
		case r.Approve == "deny":
			reason = fmt.Sprintf("%s does not allow %s on %s", use.Credential, use.Operation, orAll(use.Resource))
		default:
			reason = b.trialRuleRefusal(ctx, use.ExecutionID, use.Credential, use.Operation, use.Resource, r)
		}
	}
	if reason != "" {
		entry := useAuditEntry(use)
		entry.Event, entry.Detail = "refuse", withCall(reason, use.Call)
		b.audit(ctx, use.TaskID, use.ExecutionID, entry)
		return nil, reason, nil
	}
	return r, "", nil
}

// useRefusal is why a use is refused before any rule is read, or "".
func (b *CredentialBroker) useRefusal(ctx context.Context, c brokerCredential, use CredentialUse) string {
	if !b.executionRunning(ctx, use.ExecutionID, use.TaskID) {
		return "the agent is not running"
	}
	if c.profile.HostOnly {
		return hostOnlyReason(use.Credential)
	}
	if reason := b.readOnlyRefusal(ctx, use.ExecutionID, use.Operation); reason != "" {
		return reason
	}
	if reason := b.trialOperationRefusal(ctx, use.ExecutionID, use.Operation); reason != "" {
		return reason
	}
	return b.pullRequestModeRefusal(ctx, use.Operation, use.Resource)
}

// useAuditEntry is the audit entry of a use, its event and detail unset.
func useAuditEntry(use CredentialUse) store.CredentialAuditEntry {
	return store.CredentialAuditEntry{Credential: use.Credential, Operation: use.Operation, Resource: use.Resource, Amount: amounts(use.Amounts)}
}

// unaskedReason is the reason a request made for a use carries: that it
// was not asked for, and what it does when the channel said.
func unaskedReason(use CredentialUse) string {
	if use.Detail != "" {
		return "used without asking first: " + use.Detail
	}
	return "used without asking first"
}

// useGrant spends a live grant that covers the use and fits r, the rule
// that decides it, if there is one.
func (b *CredentialBroker) useGrant(ctx context.Context, use CredentialUse, r *config.CredentialRule, entry store.CredentialAuditEntry) (bool, error) {
	grants, err := b.db.LiveCredentialGrants(ctx, use.ExecutionID, use.Credential, b.now())
	if err != nil {
		return false, err
	}
	g := findGrant(b.fittingGrants(ctx, personGrants(grants), r), pair{use.Operation, use.Resource})
	if g == nil {
		return false, nil
	}
	if g.UsesLeft != nil {
		if err := b.db.UseCredentialGrant(ctx, g.ID); errors.Is(err, store.ErrConflict) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	entry.Event, entry.ApprovalID, entry.Detail = "use", g.ApprovalID, withCall(g.Mode, use.Call)
	b.audit(ctx, use.TaskID, use.ExecutionID, entry)
	b.meter(ctx, use.Credential, use.Amounts)
	return true, nil
}

// personGrants are the grants a person made, not those an auto rule left.
func personGrants(grants []store.CredentialGrant) []store.CredentialGrant {
	out := grants[:0:0]
	for _, g := range grants {
		if g.Mode != grantAuto {
			out = append(out, g)
		}
	}
	return out
}

// noRuleReason says why no rule allows a use: for a credential that lists
// its repositories, that the repository is not one of them.
func noRuleReason(c brokerCredential, operation, resource string) string {
	if repos := c.config.Settings.Repositories; len(repos) > 0 {
		if repo, err := repoOf(resource); err == nil && !repoListed(repos, repo) {
			return fmt.Sprintf("%s is not one of the repositories of %s (settings.repositories in config.yaml)", repo, c.config.Name)
		}
	}
	return fmt.Sprintf("no rule of %s allows %s on %s", c.config.Name, operation, orAll(resource))
}

// repoListed reports whether owner/name is in a list of repositories, where
// owner/* stands for every repository of that owner.
func repoListed(list []string, repo string) bool {
	for _, entry := range list {
		if entry == repo || credential.Covers("github:"+entry, "github:"+repo) {
			return true
		}
	}
	return false
}

// withCall adds what the channel saw to an audit detail.
func withCall(detail, call string) string {
	if call == "" {
		return detail
	}
	return detail + " · " + clip(call, 300)
}

// UseForLegato reads a credential for Legato's own use on its host, which
// the person set up by naming it in a setting (reeve.voice.credential): no
// agent holds the value, so no rule is asked and no one is asked. The use
// is audited against the session it serves.
func (b *CredentialBroker) UseForLegato(ctx context.Context, use CredentialUse) (credential.Secret, error) {
	secret, err := b.readSecret(ctx, use.Credential)
	if err != nil {
		return credential.Secret{}, err
	}
	b.audit(ctx, use.TaskID, use.ExecutionID, store.CredentialAuditEntry{Event: "use", Credential: use.Credential, Operation: use.Operation,
		Resource: use.Resource, Amount: amounts(use.Amounts), Detail: withCall("Legato's own use", use.Call)})
	return secret, nil
}

// readSecret reads a credential's secret from its store, with no use: for a
// channel that has authorized the use itself, or needs a public key.
func (b *CredentialBroker) readSecret(ctx context.Context, name string) (credential.Secret, error) {
	c, ok := b.lookup(ctx, name)
	if !ok {
		return credential.Secret{}, fmt.Errorf("no credential named %q", name)
	}
	if c.profile.Brokered {
		return credential.Secret{}, brokeredError(name)
	}
	s, ok := b.stores[c.ref.Scheme]
	if !ok {
		return credential.Secret{}, fmt.Errorf("no store for %s:// references in this Legato", c.ref.Scheme)
	}
	secret, err := s.Get(ctx, c.ref)
	if err != nil {
		return credential.Secret{}, err
	}
	if secret.Type == "" || c.config.Type != "" {
		secret.Type = firstNonEmpty(c.config.Type, c.profile.defaultType(), credential.TypeValue)
	}
	return secret, nil
}

// Value is a use that also reads the credential, through its issuer. Only
// a credential of the helper channel has a value an agent may read: one
// that reaches agents through the proxy or the SSH agent is refused, since
// its value would let the agent skip that channel's checks.
func (b *CredentialBroker) Value(ctx context.Context, use CredentialUse) (credential.Secret, UseDecision, error) {
	if c, ok := b.lookup(ctx, use.Credential); ok {
		var refusal error
		switch {
		case c.profile.Brokered:
			refusal = brokeredError(use.Credential)
		case !listHas(c.profile.Channels, ChannelHelper) && (listHas(c.profile.Channels, ChannelHTTPProxy) || listHas(c.profile.Channels, ChannelSSHAgent)):
			refusal = channelOnlyError(use.Credential, c.profile.Channels)
		}
		if refusal != nil {
			b.audit(ctx, use.TaskID, use.ExecutionID, store.CredentialAuditEntry{Event: "refuse", Credential: use.Credential, Operation: use.Operation, Resource: use.Resource, Detail: refusal.Error()})
			return credential.Secret{}, UseDecision{Reason: refusal.Error()}, refusal
		}
	}
	decision, err := b.Authorize(ctx, use)
	if err != nil || !decision.Allowed {
		return credential.Secret{}, decision, err
	}
	c, _ := b.lookup(ctx, use.Credential)
	s, ok := b.stores[c.ref.Scheme]
	if !ok {
		return credential.Secret{}, decision, fmt.Errorf("no store for %s:// references in this Legato", c.ref.Scheme)
	}
	secret, err := s.Get(ctx, c.ref)
	if err != nil {
		return credential.Secret{}, decision, err
	}
	if secret.Type == "" || c.config.Type != "" {
		secret.Type = firstNonEmpty(c.config.Type, credential.TypeValue)
	}
	issued, err := credential.StaticIssuer{}.Issue(ctx, secret, credential.Scope{Operations: []string{use.Operation}, Resources: nonEmpty(use.Resource)})
	if err != nil {
		return credential.Secret{}, decision, err
	}
	return credential.Secret{Type: secret.Type, Value: issued.Value}, decision, nil
}

func (b *CredentialBroker) audit(ctx context.Context, taskID, executionID string, e store.CredentialAuditEntry) {
	e.TaskID, e.ExecutionID = taskID, executionID
	if execution, err := b.db.GetExecution(ctx, executionID); err == nil {
		e.AgentKind = execution.AgentKind
	}
	if task, err := b.db.GetTask(ctx, taskID); err == nil && task.WorkspaceID != nil {
		e.WorkspaceID = strconv.Itoa(*task.WorkspaceID)
	}
	if _, err := b.db.AppendCredentialAudit(ctx, e); err != nil {
		log.Printf("credentials: audit: %v", err)
	}
}

// credentialResolver turns decisions on credential approvals into grants,
// and tells the agent when it no longer waits for the answer.
type credentialResolver struct{ b *CredentialBroker }

func (r credentialResolver) Resolve(ctx context.Context, approval Approval, decision ApprovalDecision) error {
	var d credentialRequestDetails
	if err := json.Unmarshal(approval.Details, &d); err != nil {
		return err
	}
	var (
		message string
		settled []string
	)
	if decision.Decision == ApprovalAllow {
		var err error
		if message, settled, err = r.allow(ctx, approval, d, decision); err != nil {
			return err
		}
	} else {
		message = r.deny(ctx, approval, d, decision)
	}
	// A decision made while the requester still waited reached it directly;
	// a requester that did not wait hears every decision, and so does one
	// whose other requests the decision settled.
	if r.b.messenger != nil && (d.NoWait || len(settled) > 0 || r.b.now().Sub(parseApprovalTime(approval.CreatedAt)) >= r.b.wait) {
		if err := r.b.messenger.QueueMessage(ctx, approval.TaskID, message); err != nil {
			log.Printf("credentials: telling %s of %s: %v", approval.TaskID, approval.ID, err)
		}
	}
	return nil
}

// allow records the grant an allow decision gives, on the approval's wide
// resource for a wide option, and returns what to tell the agent and the
// other approvals a wide grant settled that it must be told of.
func (r credentialResolver) allow(ctx context.Context, approval Approval, d credentialRequestDetails, decision ApprovalDecision) (string, []string, error) {
	req := AccessRequest{TaskID: approval.TaskID, ExecutionID: approval.ExecutionID, Credential: d.Credential, Operations: d.Operations, Resources: d.Resources}
	scope := strings.Join(d.Operations, ", ") + " on " + orAll(strings.Join(d.Resources, ", "))
	window := time.Duration(d.WindowSeconds) * time.Second
	kind, wide := grantKind(decision.Option)
	if wide && d.WideResource == "" {
		return "", nil, fmt.Errorf("%s offers no wider scope", approval.ID)
	}
	if wide {
		req.asked, req.Resources = askedFor(d.Resources), []string{d.WideResource}
		scope = strings.Join(d.Operations, ", ") + " on " + wideWords(d.WideResource)
	}
	if err := r.b.grant(ctx, req, kind, window, approval.ID, decidedBy(decision), decision.Verification); err != nil {
		return "", nil, err
	}
	var settled []string
	if wide {
		settled = r.b.settleCovered(ctx, approval, d.Credential)
	}
	phrase := map[string]string{grantSession: "for this session", grantWindow: "for " + humanDuration(window), grantOnce: "once"}[kind]
	message := fmt.Sprintf("[legato approvals] %s approved: %s with %s %s. Carry on with what needed it.", approval.ID, scope, d.Credential, phrase)
	if d.NoWait {
		message = fmt.Sprintf("[legato approvals] %s approved: %s with %s %s. It was refused while it waited for the operator, so run it again now.", approval.ID, scope, d.Credential, phrase)
	}
	if len(settled) > 0 {
		message += fmt.Sprintf(" It also settles %s: run what they were for again.", strings.Join(settled, ", "))
	}
	return message, settled, nil
}

// askedFor is what a request named, for a wide grant's audit row: its
// resources, or the one empty resource of a request that named none.
func askedFor(resources []string) []string {
	if len(resources) == 0 {
		return []string{""}
	}
	return resources
}

// deny audits a decision that did not allow, and returns what to tell the
// agent.
func (r credentialResolver) deny(ctx context.Context, approval Approval, d credentialRequestDetails, decision ApprovalDecision) string {
	scope := strings.Join(d.Operations, ", ") + " on " + orAll(strings.Join(d.Resources, ", "))
	r.b.audit(ctx, approval.TaskID, approval.ExecutionID, store.CredentialAuditEntry{Event: "deny", Credential: d.Credential, Operation: strings.Join(d.Operations, ","), Resource: strings.Join(d.Resources, " "), ApprovalID: approval.ID, DecidedBy: decidedBy(decision), Verification: decision.Verification, Detail: clip(decision.Feedback, 500)})
	note := firstNonEmpty(decision.Feedback, "no reason given")
	return fmt.Sprintf("[legato approvals] %s denied: %s with %s. The operator said: %s. Do not look for another way to get this credential.", approval.ID, scope, d.Credential, note)
}

// wideWords says a wide grant's resource scope in words.
func wideWords(resource string) string {
	if resource == "**" {
		return "any resource"
	}
	return "any resource within " + resource
}

// settleCovered withdraws the other pending approvals of by's execution for
// the credential name that its live grants now cover (after by's wide
// grant), so one approval answers every request it covers. A request that
// still waits goes on under the grant (Request). It returns the withdrawn
// approvals whose requesters no longer wait, which the agent must be told of.
func (b *CredentialBroker) settleCovered(ctx context.Context, by Approval, name string) []string {
	c, ok := b.lookup(ctx, name)
	if !ok {
		return nil
	}
	pending, err := b.approvals.List(ctx, store.ApprovalFilter{Status: store.ApprovalPending, ExecutionID: by.ExecutionID, Source: ApprovalSourceCredential})
	if err != nil {
		log.Printf("credentials: the approvals %s also settles: %v", by.ID, err)
		return nil
	}
	var told []string
	for _, other := range pending {
		var d credentialRequestDetails
		if other.ID == by.ID || json.Unmarshal(other.Details, &d) != nil || d.Credential != name {
			continue
		}
		req := AccessRequest{ExecutionID: by.ExecutionID, Credential: name, Operations: d.Operations, Resources: d.Resources}
		var rules []*config.CredentialRule
		for _, p := range pairs(d.Operations, d.Resources) {
			rules = append(rules, b.selectRule(ctx, c, p, nil))
		}
		if !b.covered(ctx, req, rules) {
			continue
		}
		if err := b.approvals.Withdraw(ctx, ApprovalSourceCredential, other.SourceKey, "covered by "+by.ID); err != nil {
			log.Printf("credentials: withdrawing %s, which %s covers: %v", other.ID, by.ID, err)
			continue
		}
		if d.NoWait || b.now().Sub(parseApprovalTime(other.CreatedAt)) >= b.wait {
			told = append(told, other.ID)
		}
	}
	return told
}

func parseApprovalTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000Z", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func grantPhrase(approval *Approval) string {
	if approval.Decision == nil {
		return ""
	}
	kind, _ := grantKind(approval.Decision.Option)
	switch kind {
	case grantSession:
		return "this session"
	case grantWindow:
		var d credentialRequestDetails
		_ = json.Unmarshal(approval.Details, &d)
		return humanDuration(time.Duration(d.WindowSeconds) * time.Second)
	case grantOnce:
		return "once"
	}
	return approval.Decision.Option
}

func scopeHash(req AccessRequest) string {
	ops := append([]string{}, req.Operations...)
	resources := append([]string{}, req.Resources...)
	sort.Strings(ops)
	sort.Strings(resources)
	sum := sha256.Sum256([]byte(req.Credential + "\x00" + strings.Join(ops, "\x00") + "\x00\x00" + strings.Join(resources, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func newGrantID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return "cg-" + hex.EncodeToString(b)
}

func humanDuration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		if d == time.Hour {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

func amounts(m map[string]int64) string {
	if len(m) == 0 {
		return ""
	}
	data, _ := json.Marshal(m)
	return string(data)
}

func orAll(resource string) string {
	if resource == "" {
		return "all of it"
	}
	return resource
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func listHas(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// GrantInfo is a live grant, as the person sees it.
type GrantInfo struct {
	ID          string   `json:"id"`
	Credential  string   `json:"credential"`
	TaskID      string   `json:"task_id"`
	TaskTitle   string   `json:"task_title,omitempty"`
	ExecutionID string   `json:"execution_id"`
	Operations  []string `json:"operations"`
	Resources   []string `json:"resources"`
	Mode        string   `json:"mode"`
	UsesLeft    *int     `json:"uses_left,omitempty"`
	ExpiresAt   *string  `json:"expires_at,omitempty"`
	ApprovalID  string   `json:"approval_id,omitempty"`
	CreatedAt   string   `json:"created_at"`
	// Broader: a resource is a pattern, so the grant covers every resource
	// within it, not one.
	Broader bool `json:"broader,omitempty"`
}

// Grants lists every live grant.
func (b *CredentialBroker) Grants(ctx context.Context) ([]GrantInfo, error) {
	b.endGrantsOfEndedAgents(ctx)
	rows, err := b.db.ListLiveCredentialGrants(ctx, b.now())
	if err != nil {
		return nil, err
	}
	out := make([]GrantInfo, 0, len(rows))
	titles := map[string]string{}
	for _, g := range rows {
		info := GrantInfo{ID: g.ID, Credential: g.Credential, TaskID: g.TaskID, ExecutionID: g.ExecutionID, Mode: g.Mode,
			UsesLeft: g.UsesLeft, ExpiresAt: g.ExpiresAt, ApprovalID: g.ApprovalID, CreatedAt: g.CreatedAt, Operations: []string{}, Resources: []string{}}
		_ = json.Unmarshal([]byte(g.OperationsJSON), &info.Operations)
		_ = json.Unmarshal([]byte(g.ResourcesJSON), &info.Resources)
		for _, resource := range info.Resources {
			info.Broader = info.Broader || credential.IsPattern(resource)
		}
		title, known := titles[g.TaskID]
		if !known {
			if task, err := b.db.GetTask(ctx, g.TaskID); err == nil {
				title = task.Title
			}
			titles[g.TaskID] = title
		}
		info.TaskTitle = title
		out = append(out, info)
	}
	return out, nil
}

// EndGrant ends a grant before its time.
func (b *CredentialBroker) EndGrant(ctx context.Context, id, by string) error {
	grants, err := b.Grants(ctx)
	if err != nil {
		return err
	}
	for _, g := range grants {
		if g.ID != id {
			continue
		}
		if err := b.db.EndCredentialGrant(ctx, id); err != nil {
			return err
		}
		b.audit(ctx, g.TaskID, g.ExecutionID, store.CredentialAuditEntry{Event: "revoke", Credential: g.Credential, Operation: strings.Join(g.Operations, ","), Resource: strings.Join(g.Resources, " "), ApprovalID: g.ApprovalID, DecidedBy: by})
		return nil
	}
	return store.ErrNotFound
}

// Audit returns audit rows, newest first.
func (b *CredentialBroker) Audit(ctx context.Context, filter store.CredentialAuditFilter) ([]store.CredentialAuditEntry, error) {
	return b.db.ListCredentialAudit(ctx, filter)
}

// AuditRow is an audit row with the title of the task whose agent it was,
// when the task still exists.
type AuditRow struct {
	store.CredentialAuditEntry
	TaskTitle string `json:"task_title,omitempty"`
}

// AuditRows returns audit rows, newest first, each with its task's title.
func (b *CredentialBroker) AuditRows(ctx context.Context, filter store.CredentialAuditFilter) ([]AuditRow, error) {
	entries, err := b.db.ListCredentialAudit(ctx, filter)
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	rows := make([]AuditRow, len(entries))
	for i, e := range entries {
		title, known := titles[e.TaskID]
		if !known && e.TaskID != "" {
			if task, err := b.db.GetTask(ctx, e.TaskID); err == nil {
				title = task.Title
			}
			// The Reeve's rows show its name; the row keeps its task ID.
			if IsReeveTask(ctx, b.db, e.TaskID) {
				title = b.approvals.ReeveName(ctx).Start()
			}
			titles[e.TaskID] = title
		}
		rows[i] = AuditRow{CredentialAuditEntry: e, TaskTitle: title}
	}
	return rows, nil
}

// VerifyAudit walks the audit log's hash chain and returns the sequence
// number of the first row that does not match, or 0 when it holds.
func (b *CredentialBroker) VerifyAudit(ctx context.Context) (int64, error) {
	return b.db.VerifyCredentialAudit(ctx)
}

// readOnlyRefusal is why an execution that may only look (a find-out
// delegation's) is refused an operation that writes: a push, a ref deletion,
// or a pull request, issue or Actions write. Empty when it is not refused.
// brokeredError refuses the value of a credential the broker uses itself.
func brokeredError(name string) error {
	return fmt.Errorf("%s has no value an agent can read: the broker calls the MCP server for the agent", name)
}

// channelOnlyError refuses the value of a credential agents use only
// through the proxy or the SSH agent.
func channelOnlyError(name string, channels []string) error {
	return fmt.Errorf("%s has no value an agent can read: use it through %s, as Legato's guidance says", name, strings.Join(channels, " and "))
}

// hostOnlyReason refuses an agent a credential only Legato uses.
func hostOnlyReason(name string) string {
	return name + " is Legato's own credential: Legato uses it itself, and no agent is given it"
}

func (b *CredentialBroker) readOnlyRefusal(ctx context.Context, executionID, operation string) string {
	if !strings.HasPrefix(operation, "git.push") && operation != "git.delete-ref" && !strings.HasPrefix(operation, "pr.") && !strings.HasPrefix(operation, "issue.") && operation != "actions.write" && operation != mcpWrite {
		return ""
	}
	if readOnly, err := b.db.ExecutionReadOnly(ctx, executionID); err != nil || !readOnly {
		return ""
	}
	return "this agent may only look: it was started to find something out, so " + operation + " is refused"
}

// isMCPOAuthRecord is a sealed record of MCP OAuth (oauth_flow.go,
// oauth_registration.go, mcp_connections.go): never a credential.
func isMCPOAuthRecord(name string) bool {
	for _, prefix := range []string{"oauth-attempt-", "oauth-client-", "mcp-static-client-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
