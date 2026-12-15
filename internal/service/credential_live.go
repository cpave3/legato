package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/store"
)

// Credentials change while Legato runs (LEG-1106). The broker keeps the
// configured credentials as one credentialSet, which a change replaces
// whole: a use is decided under the old set or the new one, never a mix.
//
// What a change does:
//   - policy, secret, type and settings apply at the next use, for running
//     sessions too: every use reads the set, and the proxy looks each
//     credential up in it (CredentialChannels.Proxy).
//   - a rule that no longer allows a standing grant ends it, with a revoke
//     in the audit log; a grant a rule still allows stays.
//   - a removed credential stops at once: its uses find no credential, and
//     its grants end.
//   - an added credential reaches new sessions at once; a running session
//     gets its variables when it is resumed or reloaded.
//   - a changed profile waits for a restart: the set keeps the credential
//     with its old profile, since its channel (the proxy, the SSH agent)
//     and the variables sessions hold come from the profile.

// credentialSet is the configured credentials at one moment.
type credentialSet struct {
	byName map[string]brokerCredential
	names  []string
	// configs are the configurations the set was built from, by name, as
	// written (a profile change kept back holds the new one here, so it is
	// not applied again and again).
	configs map[string]config.CredentialConfig
}

// set is the configured credentials now, read again from the settings when
// the last read is liveEvery old.
func (b *CredentialBroker) set(ctx context.Context) *credentialSet {
	if b.live != nil {
		b.liveMu.Lock()
		due := b.now().Sub(b.liveAt) >= b.liveEvery
		if due {
			b.liveAt = b.now()
		}
		b.liveMu.Unlock()
		if due {
			// codeeval-ignore lost-errors/log-and-continue: the credentials in use stay as they were; the next read tries again, and the save that made the bad list was refused at save time
			if _, err := b.Reload(ctx, "settings"); err != nil {
				log.Printf("credentials: the changed credentials are not applied: %v", err)
			}
		}
	}
	return b.configured.Load()
}

// Reload reads the configured credentials again (CredentialBrokerOptions.Live)
// and applies what changed. by is who changed them, for the audit log.
func (b *CredentialBroker) Reload(ctx context.Context, by string) ([]SettingEffect, error) {
	if b.live == nil {
		return nil, nil
	}
	list, err := b.live(ctx)
	if err != nil {
		return nil, err
	}
	return b.Apply(ctx, list, by)
}

// Apply makes list the configured credentials. A list that is not valid is
// refused and the credentials in use stay as they were. It returns what
// each change did; nothing when nothing changed.
func (b *CredentialBroker) Apply(ctx context.Context, list []config.CredentialConfig, by string) ([]SettingEffect, error) {
	b.applyMu.Lock()
	defer b.applyMu.Unlock()
	old := b.configured.Load()
	if old != nil && sameConfigs(old.configs, list) {
		return nil, nil
	}
	profiles, err := LoadCredentialProfiles(b.profileDirs...)
	if err != nil {
		return nil, err
	}
	next, err := b.buildSet(profiles, list)
	if err != nil {
		return nil, err
	}
	if old == nil {
		b.configured.Store(next)
		return nil, nil
	}
	effects := credentialEffects(old, next, b.startChannels)
	keepRunning(old, next, effects)
	b.configured.Store(next)
	if b.db != nil {
		for _, e := range effects {
			b.endDisallowedGrants(ctx, e, by)
		}
	}
	return effects, nil
}

// keepRunning puts old's entries into next where what runs stays: a
// credential whose profile waits for a restart (its new configuration is
// remembered), and one whose configuration did not change, which keeps
// the tokens its issuer has cached.
func keepRunning(old, next *credentialSet, effects []SettingEffect) {
	for _, e := range effects {
		if e.Applies == AppliesRestart && e.Change == ChangeChanged {
			next.byName[e.Name] = old.byName[e.Name]
		}
	}
	for name, c := range next.configs {
		if was, ok := old.configs[name]; ok && reflect.DeepEqual(was, c) {
			next.byName[name] = old.byName[name]
		}
	}
}

// sameConfigs reports whether a list holds exactly the configurations a
// set was built from.
func sameConfigs(configs map[string]config.CredentialConfig, list []config.CredentialConfig) bool {
	if len(configs) != len(list) {
		return false
	}
	for _, c := range list {
		if was, ok := configs[c.Name]; !ok || !reflect.DeepEqual(was, c) {
			return false
		}
	}
	return true
}

// buildSet checks configured credentials against the profiles and builds
// them. A credential with an unknown profile, or a secret type its profile
// does not take, is an error.
func (b *CredentialBroker) buildSet(profiles map[string]CredentialProfile, list []config.CredentialConfig) (*credentialSet, error) {
	set := &credentialSet{byName: map[string]brokerCredential{}, configs: map[string]config.CredentialConfig{}}
	for _, c := range list {
		if _, dup := set.byName[c.Name]; dup {
			return nil, fmt.Errorf("credentials %q: two credentials have this name", c.Name)
		}
		bc, err := b.buildCredential(profiles, c)
		if err != nil {
			return nil, fmt.Errorf("credentials %q: %w", c.Name, err)
		}
		set.byName[c.Name] = bc
		set.configs[c.Name] = c
		set.names = append(set.names, c.Name)
	}
	sort.Strings(set.names)
	return set, nil
}

// buildCredential checks one configured credential against its profile
// and builds it.
func (b *CredentialBroker) buildCredential(profiles map[string]CredentialProfile, c config.CredentialConfig) (brokerCredential, error) {
	profile, ok := profiles[c.Profile]
	if !ok {
		return brokerCredential{}, fmt.Errorf("no profile %q", c.Profile)
	}
	ref, err := checkCredentialSecret(profile, c)
	if err != nil {
		return brokerCredential{}, err
	}
	rules := c.Policy
	if len(rules) == 0 {
		rules = profile.Policy
	}
	bc := brokerCredential{config: c, ref: ref, profile: profile, rules: expandRepositories(rules, c.Settings.Repositories), issuer: credential.StaticIssuer{}}
	if profile.Issuer == "jwt-exchange" {
		bc.jwt = &credential.JWTExchange{Template: *profile.JWTExchange, Settings: map[string]string{"client_id": c.Settings.ClientID}, Client: b.httpClient, Now: b.now}
		bc.issuer = bc.jwt
	}
	if err := b.credentialUpstream(&bc); err != nil {
		return brokerCredential{}, err
	}
	return bc, nil
}

// checkCredentialSecret reads a credential's secret reference and checks
// its type against the profile.
func checkCredentialSecret(profile CredentialProfile, c config.CredentialConfig) (credential.Ref, error) {
	ref, err := credential.ParseRef(c.Secret)
	if err != nil {
		return ref, err
	}
	if ref.Scheme == "legato" && isMCPOAuthRecord(ref.Path) {
		return ref, fmt.Errorf("%s is an MCP OAuth record that only Legato uses; agents reach MCP servers through the broker", ref)
	}
	if c.Type != "" && !listHas(profile.Accepts, c.Type) {
		return ref, fmt.Errorf("profile %s does not take secrets of type %s", profile.Name, c.Type)
	}
	if listHas(profile.Channels, ChannelSSHAgent) && c.Type != "" && c.Type != credential.TypeKeyPair {
		return ref, fmt.Errorf("profile ssh takes a keypair secret")
	}
	return ref, nil
}

// credentialUpstream sets where a credential's requests go: the proxy's
// settings, or for a credential Legato uses itself (the reviewer App) the
// API it calls.
func (b *CredentialBroker) credentialUpstream(bc *brokerCredential) error {
	if listHas(bc.profile.Channels, ChannelHTTPProxy) {
		return bc.proxySettings(b.jira)
	}
	upstream := firstNonEmpty(bc.config.Settings.Upstream, bc.profile.Upstream)
	if upstream == "" {
		return nil
	}
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("upstream %q: want an https address", upstream)
	}
	bc.upstream = u
	return nil
}

// channelsOf are the channels a set's credentials use.
func channelsOf(set *credentialSet) map[string]bool {
	out := map[string]bool{}
	for _, bc := range set.byName {
		for _, ch := range bc.profile.Channels {
			out[ch] = true
		}
	}
	return out
}

// credentialEffects says what each change between two sets does. served
// are the channels Legato serves since it started (the proxy and the SSH
// agent start only with a credential that uses them).
func credentialEffects(old, next *credentialSet, served map[string]bool) []SettingEffect {
	var effects []SettingEffect
	for _, name := range next.names {
		c := next.configs[name]
		was, existed := old.configs[name]
		if !existed {
			e := SettingEffect{Setting: "credentials", Name: name, Change: ChangeAdded, Applies: AppliesNewSessions,
				Detail: "new agents get it now; running agents get it when they are resumed or reloaded"}
			for _, ch := range next.byName[name].profile.Channels {
				if (ch == ChannelHTTPProxy || ch == ChannelSSHAgent) && !served[ch] {
					e.Applies = AppliesRestart
					e.Detail = fmt.Sprintf("Legato serves no %s yet: it starts with the next restart, and agents get the credential after it", channelPhrase(ch))
				}
			}
			effects = append(effects, e)
			continue
		}
		fields := changedCredentialFields(was, c)
		if len(fields) == 0 {
			continue
		}
		e := SettingEffect{Setting: "credentials", Name: name, Change: ChangeChanged, Fields: fields, Applies: AppliesNow,
			Detail: "applied now: the next use, by running agents too, is decided with it"}
		if listHas(fields, "profile") {
			e.Applies = AppliesRestart
			e.Detail = "a changed profile changes how agents get the credential: it applies at the next restart, and until then the credential works as before"
		}
		effects = append(effects, e)
	}
	for _, name := range old.names {
		if _, ok := next.configs[name]; !ok {
			effects = append(effects, SettingEffect{Setting: "credentials", Name: name, Change: ChangeRemoved, Applies: AppliesNow,
				Detail: "applied now: no agent can use it, running agents included, and its grants have ended"})
		}
	}
	return effects
}

func channelPhrase(channel string) string {
	if channel == ChannelSSHAgent {
		return "SSH agent"
	}
	return "credential proxy"
}

// changedCredentialFields names the parts of a credential that changed.
func changedCredentialFields(was, now config.CredentialConfig) []string {
	var out []string
	if was.Profile != now.Profile {
		out = append(out, "profile")
	}
	if was.Secret != now.Secret {
		out = append(out, "secret")
	}
	if was.Type != now.Type {
		out = append(out, "type")
	}
	if !reflect.DeepEqual(was.Policy, now.Policy) {
		out = append(out, "policy")
	}
	if !reflect.DeepEqual(was.Settings, now.Settings) {
		out = append(out, "settings")
	}
	return out
}

// endDisallowedGrants ends the standing grants a change leaves no rule to
// allow: all of a removed credential's, and those of a changed one whose
// rules now deny them or name nothing that covers them.
func (b *CredentialBroker) endDisallowedGrants(ctx context.Context, e SettingEffect, by string) {
	if e.Change == ChangeAdded || (e.Change == ChangeChanged && e.Applies != AppliesNow) {
		return
	}
	grants, err := b.db.ListLiveCredentialGrants(ctx, b.now())
	if err != nil {
		log.Printf("credentials: the grants of %s: %v", e.Name, err)
		return
	}
	c, known := b.configured.Load().byName[e.Name]
	removed := !known || e.Change == ChangeRemoved
	for _, g := range grants {
		if g.Credential != e.Name {
			continue
		}
		var ops, resources []string
		_ = json.Unmarshal([]byte(g.OperationsJSON), &ops)
		_ = json.Unmarshal([]byte(g.ResourcesJSON), &resources)
		if reason := disallowedBecause(c, removed, ops, resources); reason != "" {
			b.endGrant(ctx, g, ops, resources, by, reason)
		}
	}
}

// disallowedBecause is why a grant of ops on resources no longer stands,
// "" while c's rules still allow it.
func disallowedBecause(c brokerCredential, removed bool, ops, resources []string) string {
	if removed {
		return "the credential was removed"
	}
	for _, p := range pairs(ops, resources) {
		if r := ruleFor(c, p); r == nil || r.Approve == "deny" {
			return fmt.Sprintf("its rules no longer allow %s on %s", p.operation, orAll(p.resource))
		}
	}
	return ""
}

// endGrant ends a standing grant a settings change no longer allows, and
// audits it.
func (b *CredentialBroker) endGrant(ctx context.Context, g store.CredentialGrant, ops, resources []string, by, reason string) {
	if err := b.db.EndCredentialGrant(ctx, g.ID); err != nil {
		if err != store.ErrNotFound {
			log.Printf("credentials: ending grant %s: %v", g.ID, err)
		}
		return
	}
	b.audit(ctx, g.TaskID, g.ExecutionID, store.CredentialAuditEntry{Event: "revoke", Credential: g.Credential, Operation: strings.Join(ops, ","),
		Resource: strings.Join(resources, " "), ApprovalID: g.ApprovalID, DecidedBy: by, Detail: "settings changed: " + reason})
}

// ruleFor is the most specific rule that matches a use, its limits aside:
// whether a rule allows a grant at all, not whether this use fits now.
func ruleFor(c brokerCredential, p pair) *config.CredentialRule {
	best, bestScore := -1, -1
	for i, r := range c.rules {
		if len(r.Operation) > 0 && !listHas(r.Operation, p.operation) {
			continue
		}
		if !credential.Covers(r.Resource, p.resource) {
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

// AuditSettingsChange records one applied credential change in the audit
// log: who, which credential and what changed; never a value.
func (b *CredentialBroker) AuditSettingsChange(ctx context.Context, e SettingEffect, by string) {
	if b.db == nil || e.Setting != "credentials" {
		return
	}
	detail := e.Change
	if len(e.Fields) > 0 {
		detail += " (" + strings.Join(e.Fields, ", ") + ")"
	}
	detail += " · " + e.Applies
	b.audit(ctx, "", "", store.CredentialAuditEntry{Event: "settings", Credential: e.Name, DecidedBy: by, Detail: detail})
}

// liveCheckEvery is how often a broker reads the settings again before a
// use, in a process that did not make the change (the one that did applies
// it at once).
const liveCheckEvery = time.Second

// WaitingForRestart names the configured credentials a change left waiting
// for a restart: a changed profile, or a channel Legato does not serve yet.
func (b *CredentialBroker) WaitingForRestart() []string {
	set := b.set(context.Background())
	var out []string
	for _, name := range set.names {
		bc := set.byName[name]
		waiting := set.configs[name].Profile != bc.profile.Name
		for _, ch := range bc.profile.Channels {
			waiting = waiting || ((ch == ChannelHTTPProxy || ch == ChannelSSHAgent) && !b.startChannels[ch])
		}
		if waiting {
			out = append(out, name)
		}
	}
	return out
}

// CredentialLiveCheckEvery is how often a broker reads the settings again
// before a use, so a change saved in another Legato process reaches it.
const CredentialLiveCheckEvery = liveCheckEvery

// Check says whether a list of configured credentials is valid, as Apply
// would take it, applying nothing.
func (b *CredentialBroker) Check(list []config.CredentialConfig) error {
	profiles, err := LoadCredentialProfiles(b.profileDirs...)
	if err != nil {
		return err
	}
	_, err = b.buildSet(profiles, list)
	return err
}

// ApplyCredentialChanges makes a settings service check each credentials
// change against the profiles before it is kept, apply it to the broker at
// once, audit each change, and say which wait for a restart.
func ApplyCredentialChanges(settings *SettingsService, broker *CredentialBroker) {
	settings.SetEntryCheck("credentials", func(cfg *config.Config) error { return broker.Check(cfg.Credentials) })
	settings.SetEntryApplier("credentials", func(ctx context.Context, effective *config.Config, by string) ([]SettingEffect, error) {
		effects, err := broker.Apply(ctx, effective.Credentials, by)
		if err != nil {
			return nil, err
		}
		for _, e := range effects {
			broker.AuditSettingsChange(ctx, e, by)
		}
		return effects, nil
	})
	settings.SetWaitingEntries("credentials", broker.WaitingForRestart)
}
