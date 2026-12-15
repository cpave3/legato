package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// Where a setting's value comes from.
const (
	SettingFromDefault  = "default"
	SettingFromFile     = "config.yaml"
	SettingFromDatabase = "database"
)

// ErrSettingPinned is a change to a setting config.yaml gives a value: only
// an edit to the file changes it.
var ErrSettingPinned = errors.New("this setting is pinned by config.yaml; change it there")

// ErrEntryInvalid: an entry refused for what it says (its name, shape or
// value), not for a failure to read or keep it.
var ErrEntryInvalid = errors.New("invalid entry")

// invalidEntryError is an entry refused for what it says; its message is
// the reason, and it unwraps to it.
type invalidEntryError struct{ err error }

func (e *invalidEntryError) Error() string        { return e.err.Error() }
func (e *invalidEntryError) Unwrap() error        { return e.err }
func (e *invalidEntryError) Is(target error) bool { return target == ErrEntryInvalid }

func invalidEntry(err error) error { return &invalidEntryError{err} }

// SettingValue is a setting with its effective value and where it comes
// from.
type SettingValue struct {
	config.Setting
	Value  any    `json:"value"`
	Source string `json:"source"`
	Pinned bool   `json:"pinned"`
	// PendingRestart: a restart-mode setting whose value changed since this
	// process started; it applies at the next restart.
	PendingRestart bool `json:"pending_restart,omitempty"`
	// StartedValue is the value this process started with, for a setting
	// that waits for a restart: what Legato uses until then.
	StartedValue any `json:"started_value,omitempty"`
	// Default is the value with nothing set, what Reset goes back to.
	Default any `json:"default"`
	// SecretStatus says, for a secret setting that names one, whether
	// Legato can read it: stored or missing. Never the value.
	SecretStatus string `json:"secret_status,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	UpdatedBy    string `json:"updated_by,omitempty"`
	// effective is the value before a pinned secret is masked: what a
	// restart compares against the value the process started with.
	effective any
	started   bool
}

// The statuses of a secret setting's secret.
const (
	SecretStored  = "stored"
	SecretMissing = "missing"
)

type secretCheck struct {
	status string
	at     time.Time
}

// secretCheckFor is how long a secret's status is kept before it is read
// again (1Password may be slow to answer).
const secretCheckFor = 30 * time.Second

// SetSecretResolver lets the service say whether each secret setting's
// secret can be read.
func (s *SettingsService) SetSecretResolver(resolve SecretResolver) {
	s.mu.Lock()
	s.resolve = resolve
	s.checked = map[string]secretCheck{}
	s.mu.Unlock()
}

// markSecret sets v's SecretStatus: a secret config.yaml gives is stored
// when it has a value; a name saved here, when the name resolves.
func (s *SettingsService) markSecret(ctx context.Context, v *SettingValue) {
	if !v.Secret {
		return
	}
	value, _ := v.effective.(string)
	if v.Pinned {
		if value != "" {
			v.SecretStatus = SecretStored
		}
		return
	}
	if value == "" {
		return
	}
	s.mu.Lock()
	resolve := s.resolve
	check, ok := s.checked[value]
	s.mu.Unlock()
	if resolve == nil {
		return
	}
	if ok && time.Since(check.at) < secretCheckFor {
		v.SecretStatus = check.status
		return
	}
	status := SecretStored
	if plain, err := resolve(ctx, value); err != nil || plain == "" {
		status = SecretMissing
	}
	s.mu.Lock()
	s.checked[value] = secretCheck{status: status, at: time.Now()}
	s.mu.Unlock()
	v.SecretStatus = status
}

// HasStartedValue says whether StartedValue is set (it may be a zero
// value, which JSON leaves out).
func (v SettingValue) HasStartedValue() bool { return v.started }

// SettingsService keeps the settings of the registry that live in the
// database, and gives the effective configuration: config.yaml, then the
// database's values for the settings the file does not pin.
type SettingsService struct {
	db   *store.Store
	load func() (*config.Config, error)

	mu      sync.Mutex
	started map[string]string // canonical JSON of each value at MarkStarted
	// startedEntries is each list's entries kept here at MarkStarted, as
	// name to JSON.
	startedEntries map[string]map[string]string
	// reference is the configuration reference search reads
	// (SetReference).
	reference configReference

	// resolve reads a secret a setting names, to say whether it can be
	// read; checked keeps each answer for a short while.
	resolve  SecretResolver
	checked  map[string]secretCheck
	onChange []func()
	// appliers apply a saved change of a list in this process and say
	// what it did; waiting names a live list's entries that still wait
	// for a restart (settings_effects.go).
	appliers map[string]EntryApplier
	waiting  map[string]func() []string
	checks   map[string]func(*config.Config) error
	// fileProblem is why config.yaml as edited is not used (settings_file.go).
	fileProblem string
}

// NewSettingsService keeps settings in db; load reads config.yaml
// (config.Load when nil).
func NewSettingsService(db *store.Store, load func() (*config.Config, error)) *SettingsService {
	if load == nil {
		load = config.Load
	}
	return &SettingsService{db: db, load: load}
}

// ApplySettings overlays the database's settings on cfg, a configuration
// loaded from config.yaml, in place. When the overlay would leave the
// configuration invalid (the file changed since the values were saved),
// cfg is left as the file has it and the error is returned: a database
// value never stops Legato from starting.
//
// A secret setting keeps a secret's name in the database; resolve reads the
// secret (nil leaves such settings empty).
func ApplySettings(ctx context.Context, db *store.Store, cfg *config.Config, resolve SecretResolver) error {
	values, err := db.SettingValues(ctx)
	if err != nil {
		return err
	}
	entries, err := db.SettingEntries(ctx)
	if err != nil {
		return err
	}
	if len(values) == 0 && len(entries) == 0 {
		return nil
	}
	probe, err := config.Load()
	if err == nil {
		err = overlayAll(probe, values, entries)
	}
	if err != nil {
		return fmt.Errorf("the settings saved in the database are not applied: %w", err)
	}
	if err := overlayAll(cfg, values, entries); err != nil {
		return err
	}
	var failed []string
	for _, setting := range config.Settings() {
		if !setting.Secret || cfg.Pinned(setting.Key) {
			continue
		}
		raw, ok := values[setting.Key]
		if !ok {
			continue
		}
		var ref string
		_ = json.Unmarshal(raw, &ref)
		plain := ""
		if ref != "" && resolve != nil {
			if plain, err = resolve(ctx, ref); err != nil {
				failed = append(failed, fmt.Sprintf("%s (%s): %v", setting.Key, ref, err))
				plain = ""
			}
		}
		_ = config.SetSetting(cfg, setting.Key, plain)
	}
	if len(failed) > 0 {
		return fmt.Errorf("secret settings not read: %s", strings.Join(failed, "; "))
	}
	return nil
}

// overlayAll applies the database's single values and its list entries,
// then checks the whole configuration once.
func overlayAll(cfg *config.Config, values map[string]json.RawMessage, entries map[string]map[string]json.RawMessage) error {
	return config.OverlayAll(cfg, values, entries)
}

// SecretResolver reads the secret a reference names (legato://name,
// op://vault/item/field).
type SecretResolver func(ctx context.Context, ref string) (string, error)

// Effective is the effective configuration.
func (s *SettingsService) Effective(ctx context.Context) (*config.Config, error) {
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	values, err := s.db.SettingValues(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return nil, err
	}
	if err := overlayAll(cfg, values, entries); err != nil {
		log.Printf("settings: %v", err)
		return s.load()
	}
	return cfg, nil
}

// List is every registered setting with its value and source.
func (s *SettingsService) List(ctx context.Context) ([]SettingValue, error) {
	cfg, err := s.Effective(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.ListSettings(ctx)
	if err != nil {
		return nil, err
	}
	byKey := map[string]store.SettingRow{}
	for _, r := range rows {
		byKey[r.Key] = r
	}
	var out []SettingValue
	defaults := config.Defaults()
	for _, setting := range config.Settings() {
		v, err := describeSetting(cfg, defaults, setting, byKey)
		if err != nil {
			return nil, err
		}
		s.markPending(&v)
		s.markSecret(ctx, &v)
		out = append(out, v)
	}
	return out, nil
}

// MarkStarted keeps the values this process started with: a restart-mode
// setting that changes after it waits for a restart.
func (s *SettingsService) MarkStarted(ctx context.Context) {
	cfg, err := s.Effective(ctx)
	if err != nil {
		return
	}
	started := map[string]string{}
	for _, setting := range config.Settings() {
		if v, err := config.SettingValue(cfg, setting.Key); err == nil {
			raw, _ := json.Marshal(v)
			started[setting.Key] = string(raw)
		}
	}
	entries := map[string]map[string]string{}
	if rows, err := s.db.ListSettingEntries(ctx); err == nil {
		for _, r := range rows {
			if entries[r.List] == nil {
				entries[r.List] = map[string]string{}
			}
			entries[r.List][r.Name] = r.Value
		}
	}
	s.mu.Lock()
	s.started = started
	s.startedEntries = entries
	s.mu.Unlock()
}

// pendingEntries names the entries of a restart list that changed here
// since start: added, changed or removed.
func (s *SettingsService) pendingEntries(l config.EntryList, rows []store.SettingEntry) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if waiting := s.waiting[l.Key]; waiting != nil {
		return waiting()
	}
	if l.Mode != config.ModeRestart || s.startedEntries == nil {
		return nil
	}
	was := s.startedEntries[l.Key]
	now := map[string]string{}
	for _, r := range rows {
		if r.List == l.Key {
			now[r.Name] = r.Value
		}
	}
	var names []string
	for name, v := range now {
		if old, ok := was[name]; !ok || old != v {
			names = append(names, name)
		}
	}
	for name := range was {
		if _, ok := now[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// markPending says whether v waits for a restart, and with what value
// Legato started.
func (s *SettingsService) markPending(v *SettingValue) {
	v.PendingRestart = s.pending(*v)
	if !v.PendingRestart {
		return
	}
	s.mu.Lock()
	was := s.started[v.Key]
	s.mu.Unlock()
	var started any
	if json.Unmarshal([]byte(was), &started) == nil {
		v.StartedValue, v.started = normalStarted(started, v.effective), true
	}
	// A secret config.yaml gave is never shown, then or now; a name of
	// one (legato://, op://) may be.
	if ref, ok := v.StartedValue.(string); v.Secret && ok && ref != "" && !strings.HasPrefix(ref, "legato://") && !strings.HasPrefix(ref, "op://") {
		v.StartedValue = "(set in config.yaml)"
	}
}

// normalStarted gives a started value the Go type of the value now (JSON
// reads every number as a float).
func normalStarted(started, now any) any {
	if f, ok := started.(float64); ok {
		if _, isInt := now.(int); isInt {
			return int(f)
		}
	}
	if list, ok := started.([]any); ok {
		out := make([]string, 0, len(list))
		for _, item := range list {
			s, _ := item.(string)
			out = append(out, s)
		}
		return out
	}
	return started
}

func (s *SettingsService) pending(v SettingValue) bool {
	if v.Mode != config.ModeRestart {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was, ok := s.started[v.Key]
	if !ok {
		return false
	}
	now, _ := json.Marshal(v.effective)
	return string(now) != was
}

// PendingRestart lists the settings waiting for a restart.
func (s *SettingsService) PendingRestart(ctx context.Context) ([]string, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, v := range all {
		if v.PendingRestart {
			keys = append(keys, v.Key)
		}
	}
	return keys, nil
}

// OnChange runs f after every change this service keeps.
func (s *SettingsService) OnChange(f func()) {
	s.mu.Lock()
	s.onChange = append(s.onChange, f)
	s.mu.Unlock()
}

func (s *SettingsService) changed() {
	s.mu.Lock()
	fs := append([]func(){}, s.onChange...)
	s.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// Get is one setting with its value and source.
func (s *SettingsService) Get(ctx context.Context, key string) (SettingValue, error) {
	setting, ok := config.LookupSetting(key)
	if !ok {
		return SettingValue{}, fmt.Errorf("%s: %w", key, config.ErrUnknownSetting)
	}
	cfg, err := s.Effective(ctx)
	if err != nil {
		return SettingValue{}, err
	}
	rows, err := s.db.ListSettings(ctx)
	if err != nil {
		return SettingValue{}, err
	}
	byKey := map[string]store.SettingRow{}
	for _, r := range rows {
		byKey[r.Key] = r
	}
	v, err := describeSetting(cfg, config.Defaults(), setting, byKey)
	if err != nil {
		return SettingValue{}, err
	}
	s.markPending(&v)
	s.markSecret(ctx, &v)
	return v, nil
}

func describeSetting(cfg, defaults *config.Config, setting config.Setting, rows map[string]store.SettingRow) (SettingValue, error) {
	value, err := config.SettingValue(cfg, setting.Key)
	if err != nil {
		return SettingValue{}, err
	}
	v := SettingValue{Setting: setting, Value: value, Source: SettingFromDefault, effective: value}
	v.Default, _ = config.SettingValue(defaults, setting.Key)
	if setting.Secret {
		v.Default = ""
	}
	switch row, inDB := rows[setting.Key]; {
	case cfg.Pinned(setting.Key):
		v.Source, v.Pinned = SettingFromFile, true
		if setting.Secret && value != "" {
			// A secret given in the file is never shown.
			v.Value = "(set in config.yaml)"
		}
	case inDB:
		v.Source, v.UpdatedAt, v.UpdatedBy = SettingFromDatabase, row.UpdatedAt, row.UpdatedBy
	}
	return v, nil
}

// Check says whether setting key to raw would be taken, without keeping
// it: the value by its own rule, then the whole effective configuration
// with the rules config.Load uses.
func (s *SettingsService) Check(ctx context.Context, key string, raw json.RawMessage) (json.RawMessage, error) {
	setting, ok := config.LookupSetting(key)
	if !ok {
		return nil, fmt.Errorf("%s: %w", key, config.ErrUnknownSetting)
	}
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	if cfg.Pinned(key) {
		return nil, fmt.Errorf("%s: %w", key, ErrSettingPinned)
	}
	value, err := config.DecodeSetting(setting, raw)
	if err != nil {
		return nil, err
	}
	canonical, _ := json.Marshal(value)
	values, err := s.db.SettingValues(ctx)
	if err != nil {
		return nil, err
	}
	values[key] = canonical
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return nil, err
	}
	if err := overlayAll(cfg, values, entries); err != nil {
		return nil, err
	}
	if err := checkEditedReviewPresets(cfg, key, ""); err != nil {
		return nil, err
	}
	return canonical, nil
}

// Set keeps a setting's value in the database, once Check takes it. by
// says who changed it.
func (s *SettingsService) Set(ctx context.Context, key string, raw json.RawMessage, by string) error {
	if err := ownRuleAllowed(ctx, key); err != nil && !s.tightensSetting(ctx, key, raw, false) {
		return err
	}
	canonical, err := s.Check(ctx, key, raw)
	if err != nil {
		return err
	}
	if err := s.db.SetSetting(ctx, key, canonical, by); err != nil {
		return err
	}
	s.changed()
	return nil
}

// Reset deletes a setting's database value, so the default applies.
func (s *SettingsService) Reset(ctx context.Context, key string) error {
	if err := ownRuleAllowed(ctx, key); err != nil && !s.tightensSetting(ctx, key, nil, true) {
		return err
	}
	if _, ok := config.LookupSetting(key); !ok {
		return fmt.Errorf("%s: %w", key, config.ErrUnknownSetting)
	}
	cfg, err := s.load()
	if err != nil {
		return err
	}
	if cfg.Pinned(key) {
		return fmt.Errorf("%s: %w", key, ErrSettingPinned)
	}
	values, err := s.db.SettingValues(ctx)
	if err != nil {
		return err
	}
	delete(values, key)
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return err
	}
	if err := overlayAll(cfg, values, entries); err != nil {
		return err
	}
	if err := s.db.DeleteSetting(ctx, key); err != nil {
		return err
	}
	s.changed()
	return nil
}

// RestoreSettings puts settings back to the values a restart record kept
// (service.SettingsRestorer): absent ones are deleted.
func (s *SettingsService) RestoreSettings(ctx context.Context, settings []RestartSetting) error {
	for _, setting := range settings {
		var err error
		if setting.List != "" {
			if len(setting.Old) == 0 {
				if err = s.db.DeleteSettingEntry(ctx, setting.List, setting.Key); errors.Is(err, store.ErrNotFound) {
					err = nil
				}
			} else {
				err = s.db.SetSettingEntry(ctx, setting.List, setting.Key, setting.Old, "rollback")
			}
			if err != nil {
				return err
			}
			continue
		}
		if len(setting.Old) == 0 {
			err = s.db.DeleteSetting(ctx, setting.Key)
		} else {
			err = s.db.SetSetting(ctx, setting.Key, setting.Old, "rollback")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// StringSetting reads and changes one string setting, as the tint and the
// update mode are kept (TintStore).
type StringSetting struct{ Settings *SettingsService }

// GetInstanceValue is the setting's effective value, "" when unset.
func (s StringSetting) GetInstanceValue(ctx context.Context, key string) (string, error) {
	v, err := s.Settings.Get(ctx, key)
	if err != nil {
		return "", err
	}
	str, _ := v.Value.(string)
	return str, nil
}

// SetInstanceValue changes it.
func (s StringSetting) SetInstanceValue(ctx context.Context, key, value string) error {
	raw, _ := json.Marshal(value)
	return s.Settings.Set(ctx, key, raw, "web")
}

// SettingEntryValue is one entry of a list, with where it comes from.
type SettingEntryValue struct {
	Name      string `json:"name"`
	Value     any    `json:"value"`
	Source    string `json:"source"`
	Pinned    bool   `json:"pinned"`
	UpdatedAt string `json:"updated_at,omitempty"`
	UpdatedBy string `json:"updated_by,omitempty"`
	// Builtin marks a built-in macro, which can be edited and reset but
	// not removed; Overridden one that is edited.
	Builtin    bool `json:"builtin,omitempty"`
	Overridden bool `json:"overridden,omitempty"`
}

// SettingList is a list of named entries with its entries.
type SettingList struct {
	config.EntryList
	Entries []SettingEntryValue `json:"entries"`
	// PendingEntries names the entries of a restart list added, changed
	// or removed here since this process started.
	PendingEntries []string `json:"pending_entries,omitempty"`
}

// Lists is every list of named entries the database keeps, with the
// file's entries (pinned) and the database's.
func (s *SettingsService) Lists(ctx context.Context) ([]SettingList, error) {
	cfg, err := s.Effective(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.ListSettingEntries(ctx)
	if err != nil {
		return nil, err
	}
	var out []SettingList
	for _, l := range config.EntryListDefs() {
		list := SettingList{EntryList: l, Entries: []SettingEntryValue{}}
		if l.Key == "macros" {
			list.Entries = macroSettingEntries(cfg, rows)
			out = append(out, list)
			continue
		}
		for _, name := range cfg.FileEntries(l.Key) {
			v, _, _ := config.EntryValue(cfg, l.Key, name)
			if l.Key == "credentials" || l.Key == "credential_sources" {
				v = redactEntry(v)
			}
			list.Entries = append(list.Entries, SettingEntryValue{Name: name, Value: v, Source: SettingFromFile, Pinned: true})
		}
		for _, r := range rows {
			if r.List != l.Key || cfg.PinnedEntry(l.Key, r.Name) {
				continue
			}
			var v any
			_ = json.Unmarshal([]byte(r.Value), &v)
			list.Entries = append(list.Entries, SettingEntryValue{Name: r.Name, Value: v, Source: SettingFromDatabase, UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy})
		}
		if l.Ordered {
			// In the order they apply: the file's, then those kept here by
			// name, as config.applyEntries adds them.
			kept := list.Entries[len(cfg.FileEntries(l.Key)):]
			sort.SliceStable(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
		}
		list.PendingEntries = s.pendingEntries(l, rows)
		out = append(out, list)
	}
	return out, nil
}

// redactEntry hides a secret given in the file: a credential's secret is a
// reference, but a file may hold anything.
func redactEntry(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if secret, ok := m["secret"].(string); ok && !strings.Contains(secret, "://") {
		m["secret"] = "(set in config.yaml)"
	}
	return m
}

// SetEntry keeps one entry of a list in the database: refused when the
// file has an entry of that name, or when the whole configuration would be
// invalid with it.
func (s *SettingsService) SetEntry(ctx context.Context, list, name string, raw json.RawMessage, by string) error {
	if err := ownRuleAllowed(ctx, list); err != nil && !s.tightensRule(ctx, list, name, raw) {
		return err
	}
	if _, err := s.CheckEntry(ctx, list, name, raw); err != nil {
		return err
	}
	if err := s.db.SetSettingEntry(ctx, list, strings.TrimSpace(name), raw, by); err != nil {
		return err
	}
	s.changed()
	return nil
}

// CheckEntry says whether SetEntry would take an entry. One refused for
// what it says, rather than for where it is kept, is ErrEntryInvalid.
func (s *SettingsService) CheckEntry(ctx context.Context, list, name string, raw json.RawMessage) (json.RawMessage, error) {
	if _, ok := config.LookupEntryList(list); !ok {
		return nil, fmt.Errorf("%s: %w", list, config.ErrUnknownSetting)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, invalidEntry(errors.New("an entry needs a name"))
	}
	var probe any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, invalidEntry(fmt.Errorf("%s %q: invalid JSON: %w", list, name, err))
	}
	if list == "agents.tmux_options" {
		if _, ok := probe.(string); !ok {
			return nil, invalidEntry(fmt.Errorf("%s %q: want a string", list, name))
		}
	} else if _, ok := probe.(map[string]any); !ok {
		return nil, invalidEntry(fmt.Errorf("%s %q: want an object", list, name))
	}
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	if cfg.PinnedEntry(list, name) {
		return nil, fmt.Errorf("%s %q: %w", list, name, config.ErrEntryPinned)
	}
	values, err := s.db.SettingValues(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return nil, err
	}
	if entries[list] == nil {
		entries[list] = map[string]json.RawMessage{}
	}
	entries[list][name] = raw
	if err := overlayAll(cfg, values, entries); err != nil {
		return nil, invalidEntry(err)
	}
	if err := checkEditedReviewPresets(cfg, list, name); err != nil {
		return nil, invalidEntry(err)
	}
	if check := s.entryCheck(list); check != nil {
		if err := check(cfg); err != nil {
			return nil, invalidEntry(err)
		}
	}
	return raw, nil
}

// RenameEntry gives one database entry of a list a new name. The caller
// says whether the new name is free; an entry config.yaml gives is refused.
func (s *SettingsService) RenameEntry(ctx context.Context, list, from, to, by string) error {
	if _, ok := config.LookupEntryList(list); !ok {
		return fmt.Errorf("%s: %w", list, config.ErrUnknownSetting)
	}
	cfg, err := s.load()
	if err != nil {
		return err
	}
	if cfg.PinnedEntry(list, from) || cfg.PinnedEntry(list, to) {
		return fmt.Errorf("%s %q: %w", list, from, config.ErrEntryPinned)
	}
	if err := s.checkUsageEntryRemoval(ctx, list, from, strings.TrimSpace(to)); err != nil {
		return err
	}
	if err := s.checkReviewPresetRemoval(ctx, list, from, strings.TrimSpace(to)); err != nil {
		return err
	}
	if err := s.db.RenameSettingEntry(ctx, list, from, strings.TrimSpace(to), by); err != nil {
		return err
	}
	s.changed()
	return nil
}

// DeleteEntry removes one database entry of a list.
func (s *SettingsService) DeleteEntry(ctx context.Context, list, name string) error {
	if err := ownRuleAllowed(ctx, list); err != nil && !s.tightensRule(ctx, list, name, nil) {
		return err
	}
	if _, ok := config.LookupEntryList(list); !ok {
		return fmt.Errorf("%s: %w", list, config.ErrUnknownSetting)
	}
	cfg, err := s.load()
	if err != nil {
		return err
	}
	if cfg.PinnedEntry(list, name) {
		return fmt.Errorf("%s %q: %w", list, name, config.ErrEntryPinned)
	}
	if err := s.checkUsageEntryRemoval(ctx, list, name, ""); err != nil {
		return err
	}
	if err := s.checkReviewPresetRemoval(ctx, list, name, ""); err != nil {
		return err
	}
	if err := s.db.DeleteSettingEntry(ctx, list, name); err != nil {
		return err
	}
	s.changed()
	return nil
}

// FileOnlyValues is each file-only setting's value as config.yaml has it,
// for Settings to show read-only: a secret's only as whether it is set.
func (s *SettingsService) FileOnlyValues(ctx context.Context) (map[string]string, error) {
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	set := func(on bool) string {
		if on {
			return "set"
		}
		return ""
	}
	count := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("%d", n)
	}
	tls := ""
	switch {
	case cfg.Web.TLS.Cert != "":
		tls = "its own certificate"
	case cfg.Web.TLS.Enabled:
		tls = "on"
	}
	port := cfg.Web.Port
	if port == "" {
		port = "3080"
	}
	return map[string]string{
		"db":                                   cfg.DB.Path,
		"data_dir":                             cfg.DataDir,
		"secrets.master_key":                   cfg.Secrets.MasterKey,
		"secrets.onepassword":                  set(cfg.Secrets.OnePassword.Token != "" || cfg.Secrets.OnePassword.TokenFile != ""),
		"web.enabled":                          fmt.Sprintf("%t", cfg.Web.Enabled),
		"web.port":                             port,
		"web.tls":                              tls,
		"web.public_url":                       cfg.Web.PublicURL,
		"approval_devices.android_app_digests": count(len(cfg.ApprovalDevices.AndroidAppDigests)),
		"agents.repository_resources":          count(len(cfg.Agents.RepositoryResources)),
	}, nil
}

// checkUsageEntryRemoval prevents a settings edit from leaving broken policy
// references. Existing generic list semantics remain unchanged elsewhere.
func (s *SettingsService) checkUsageEntryRemoval(ctx context.Context, list, name, rename string) error {
	if list != "usage.profiles" && list != "usage.rules" && list != "adapters" && list != "claude_accounts" {
		return nil
	}
	if list == "usage.profiles" {
		text, err := s.db.ActiveUsageProfile(ctx)
		if err != nil {
			return err
		}
		var state UsageProfileState
		if text != "" {
			if err := json.Unmarshal([]byte(text), &state); err != nil {
				return err
			}
		}
		if strings.EqualFold(state.Profile.Name, name) || (state.Pin != nil && strings.EqualFold(state.Pin.Profile, name)) {
			return fmt.Errorf("usage profile %q is active or pinned; switch away before removing or renaming it", name)
		}
	}
	_, err := s.effectiveWithoutEntry(ctx, list, name, rename)
	return err
}

// effectiveWithoutEntry is the effective configuration with list's database
// entry name removed, or renamed to rename when it is not empty.
func (s *SettingsService) effectiveWithoutEntry(ctx context.Context, list, name, rename string) (*config.Config, error) {
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	values, err := s.db.SettingValues(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return nil, err
	}
	for key, raw := range entries[list] {
		if strings.EqualFold(key, name) {
			delete(entries[list], key)
			if rename != "" {
				entries[list][rename] = raw
			}
			break
		}
	}
	return cfg, overlayAll(cfg, values, entries)
}
