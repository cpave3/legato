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
			if _, err := b.Reload(ctx, reloadedBy); err != nil {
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
		return b.takeReloaded(by), nil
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
			b.AuditSettingsChange(ctx, e, by)
		}
	}
	if by == reloadedBy {
		b.reloaded, b.reloadedAt = effects, b.now()
	} else {
		b.reloaded = nil
	}
	return effects, nil
}

// reloadedBy is who a reload before a use names: the settings, read
// again, whoever saved them.
const reloadedBy = "settings"

// reloadedKeep is how long a reload's effects wait for the save that made
// them: a reload before a use may apply a save before its own applier
// runs, which then finds nothing to apply (the config.yaml watcher, up to
// its 2-second poll later).
const reloadedKeep = 10 * time.Second

// takeReloaded gives the effects of the last reload to the save that made
// them, once, when they are recent; they were applied and audited then.
// Called under applyMu.
func (b *CredentialBroker) takeReloaded(by string) []SettingEffect {
	if by == reloadedBy || b.reloaded == nil || b.now().Sub(b.reloadedAt) > reloadedKeep {
		return nil
	}
	effects := b.reloaded
	b.reloaded = nil
	return effects
}

// keepRunning makes next run what old ran wherever a credential's change
// waits for a restart (its new configuration is remembered), and keeps the
// entry of one whose configuration did not change, with the tokens its
// issuer has cached. A credential that waits and has never run (a channel
// Legato does not serve yet) is left out of what runs: no agent is given
// it, nor a socket or proxy address for it, until the restart.
func keepRunning(old, next *credentialSet, effects []SettingEffect) {
	waits := map[string]bool{}
	for _, e := range effects {
		waits[e.Name] = e.Applies == AppliesRestart
	}
	for name, c := range next.configs {
		was, existed := old.configs[name]
		if !waits[name] && !(existed && reflect.DeepEqual(was, c)) {
			continue
		}
		if running, ok := old.byName[name]; ok {
			next.byName[name] = running
		} else {
			delete(next.byName, name)
		}
	}
	next.names = next.names[:0]
	for name := range next.byName {
		next.names = append(next.names, name)
	}
	sort.Strings(next.names)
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
		if e, ok := credentialEffect(old, next, served, name); ok {
			effects = append(effects, e)
		}
	}
	for _, name := range sortedNames(old.configs) {
		if _, ok := next.configs[name]; !ok {
			effects = append(effects, SettingEffect{Setting: "credentials", Name: name, Change: ChangeRemoved, Applies: AppliesNow,
				Detail: "applied now: no agent can use it, running agents included, and its grants have ended"})
		}
	}
	return effects
}

// credentialEffect is what saving next's credential name does; false when
// nothing of it changed. A credential waits for a restart while what runs
// cannot take it: a profile other than the one it runs with, or a channel
// Legato does not serve yet.
func credentialEffect(old, next *credentialSet, served map[string]bool, name string) (SettingEffect, bool) {
	c := next.configs[name]
	e := SettingEffect{Setting: "credentials", Name: name, Change: ChangeAdded, Applies: AppliesNewSessions,
		Detail: "new agents get it now; running agents get it when they are resumed or reloaded"}
	if was, existed := old.configs[name]; existed {
		e.Fields = changedCredentialFields(was, c)
		if len(e.Fields) == 0 {
			return e, false
		}
		e.Change, e.Applies, e.Detail = ChangeChanged, AppliesNow, "applied now: the next use, by running agents too, is decided with it"
	}
	if running, ok := old.byName[name]; ok && running.profile.Name != c.Profile {
		e.Applies = AppliesRestart
		e.Detail = "a changed profile changes how agents get the credential: it applies at the next restart, and until then the credential works as before"
	}
	if ch := unservedChannel(next.byName[name].profile, served); ch != "" {
		e.Applies = AppliesRestart
		e.Detail = fmt.Sprintf("Legato serves no %s yet: it starts with the next restart, and agents get the credential after it", channelPhrase(ch))
	}
	return e, true
}

// unservedChannel is a channel of profile that Legato does not serve, "".
func unservedChannel(profile CredentialProfile, served map[string]bool) string {
	for _, ch := range profile.Channels {
		if (ch == ChannelHTTPProxy || ch == ChannelSSHAgent) && !served[ch] {
			return ch
		}
	}
	return ""
}

func sortedNames(configs map[string]config.CredentialConfig) []string {
	names := make([]string, 0, len(configs))
	for name := range configs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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
	enrolled := b.devicesEnrolled(ctx)
	for _, g := range grants {
		if g.Credential != e.Name {
			continue
		}
		ops, resources, err := grantScope(g)
		if err != nil {
			// codeeval-ignore silent-catch: a grant whose scope cannot be read cannot be checked against the rules; it is ended rather than kept.
			log.Printf("credentials: grant %s: %v", g.ID, err)
		}
		reason := ""
		switch {
		case removed:
			reason = "the credential was removed"
		case err != nil:
			reason = "its scope cannot be read"
		default:
			reason = b.disallowedBecause(ctx, c, g, ops, resources, enrolled)
		}
		if reason != "" {
			b.endGrant(ctx, g, ops, resources, by, reason)
		}
	}
}

// grantScope reads a grant's operations and resources.
func grantScope(g store.CredentialGrant) (ops, resources []string, err error) {
	if err := json.Unmarshal([]byte(g.OperationsJSON), &ops); err != nil {
		return nil, nil, fmt.Errorf("operations: %w", err)
	}
	if err := json.Unmarshal([]byte(g.ResourcesJSON), &resources); err != nil {
		return nil, nil, fmt.Errorf("resources: %w", err)
	}
	return ops, resources, nil
}

// grantStrictness is how strict a rule a grant's kind needs at most: a
// once grant fits a request rule, the others their own mode.
var grantStrictness = map[string]int{grantAuto: strictness["auto"], grantSession: strictness["session"], grantWindow: strictness["window"], grantOnce: strictness["request"]}

// handedGrant reports whether a grant was given with no decision and no
// rule: a handoff's branch grant (GrantBranches), which the operator gave
// whatever the rules ask. Only a deny, or no rule, ends it.
func handedGrant(g store.CredentialGrant) bool {
	return g.ApprovalID == "" && g.Mode == grantSession
}

// disallowedBecause is why a grant of ops on resources no longer stands,
// "" while c's rules still give it: each pair still matches a rule that is
// not deny, no stricter than the grant's kind, and that needs no signature
// the grant's decision lacked.
func (b *CredentialBroker) disallowedBecause(ctx context.Context, c brokerCredential, g store.CredentialGrant, ops, resources []string, enrolled bool) string {
	for _, p := range pairs(ops, resources) {
		r := ruleFor(c, p)
		switch b.grantMisfit(ctx, r, g, enrolled) {
		case misfitRefused:
			return fmt.Sprintf("its rules no longer allow %s on %s", p.operation, orAll(p.resource))
		case misfitStricter:
			return fmt.Sprintf("%s on %s now needs approval %s", p.operation, orAll(p.resource), r.Approve)
		case misfitUnsigned:
			return fmt.Sprintf("%s on %s now needs a signed approval", p.operation, orAll(p.resource))
		}
	}
	return ""
}

// The ways a grant does not fit the rule that decides a use.
const (
	misfitNone     = ""
	misfitRefused  = "refused"  // no rule, or a deny rule
	misfitStricter = "stricter" // the rule asks more often than the grant's kind allows
	misfitUnsigned = "unsigned" // the rule needs a signature the grant's decision lacked
)

// grantMisfit is why a grant may not allow a use that rule r decides, or
// misfitNone: a grant allows a use only where the use's rule is not deny, is
// no stricter than the grant's kind, and needs no signature the grant's
// decision lacked. It is checked at every use and when rules change, so a
// grant on a pattern never reaches past the rule it was approved under.
func (b *CredentialBroker) grantMisfit(ctx context.Context, r *config.CredentialRule, g store.CredentialGrant, enrolled bool) string {
	switch {
	case r == nil || r.Approve == "deny":
		return misfitRefused
	case handedGrant(g):
		return misfitNone
	case strictness[r.Approve] > grantStrictness[g.Mode]:
		return misfitStricter
	case needsSignature(*r, enrolled) && !b.signedGrant(ctx, g):
		return misfitUnsigned
	}
	return misfitNone
}

// fittingGrants are the grants that may allow a use rule r decides.
func (b *CredentialBroker) fittingGrants(ctx context.Context, grants []store.CredentialGrant, r *config.CredentialRule) []store.CredentialGrant {
	enrolled := b.devicesEnrolled(ctx)
	out := grants[:0:0]
	for _, g := range grants {
		if b.grantMisfit(ctx, r, g, enrolled) == misfitNone {
			out = append(out, g)
		}
	}
	return out
}

// signedGrant reports whether a grant came from a decision a device signed.
func (b *CredentialBroker) signedGrant(ctx context.Context, g store.CredentialGrant) bool {
	if g.ApprovalID == "" {
		return false
	}
	a, err := b.db.GetApproval(ctx, g.ApprovalID)
	return err == nil && a != nil && a.DecidedDevice != ""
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
	for _, name := range sortedNames(set.configs) {
		bc, running := set.byName[name]
		if !running || set.configs[name].Profile != bc.profile.Name || unservedChannel(bc.profile, b.startChannels) != "" {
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
	settings.SetEntryApplier("credentials", func(ctx context.Context, effective *config.Config, change EntryChange) ([]SettingEffect, error) {
		return broker.Apply(ctx, effective.Credentials, change.By)
	})
	settings.SetWaitingEntries("credentials", broker.WaitingForRestart)
}
