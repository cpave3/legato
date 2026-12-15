package service

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// How a saved settings change applies (LEG-1106). Every save result names,
// for each change, one of these, so the operator and the Reeve never guess.
const (
	// AppliesNow: the next use sees it, by running agents too.
	AppliesNow = "now"
	// AppliesNewSessions: agents started from now on get it; running ones
	// keep the old value until they are resumed or reloaded.
	AppliesNewSessions = "new_sessions"
	// AppliesRestart: it takes effect when Legato restarts.
	AppliesRestart = "restart"
)

// What a change did to an entry.
const (
	ChangeAdded   = "added"
	ChangeChanged = "changed"
	ChangeRemoved = "removed"
)

// SettingEffect is what one saved change does.
type SettingEffect struct {
	// Setting is the setting's key or the list's ("credentials").
	Setting string `json:"setting"`
	// Name is the entry of a list, "" for a setting.
	Name   string   `json:"name,omitempty"`
	Change string   `json:"change"`
	Fields []string `json:"fields,omitempty"`
	// Applies is AppliesNow, AppliesNewSessions or AppliesRestart.
	Applies string `json:"applies"`
	// Detail says it in words, for the operator.
	Detail string `json:"detail,omitempty"`
}

// EntryChange is one saved change of a list's entry.
type EntryChange struct {
	List, Name string
	// Change is ChangeChanged (an entry saved, new or not) or ChangeRemoved.
	Change string
	By     string
}

// EntryApplier applies a saved change of a list in this process, from the
// effective configuration with the change in it, and says what each change
// did. An error leaves what runs as it was.
type EntryApplier func(ctx context.Context, effective *config.Config, change EntryChange) ([]SettingEffect, error)

// SetEntryApplier makes f apply each saved change of list, in place of the
// list's mode.
// codeeval-ignore duplication: a three-line setter under the service lock; nothing to share with a test fake.
func (s *SettingsService) SetEntryApplier(list string, f EntryApplier) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.appliers == nil {
		s.appliers = map[string]EntryApplier{}
	}
	s.appliers[list] = f
}

// SetWaitingEntries names, for a list that applies live, the entries that
// still wait for a restart (a credential whose profile changed).
func (s *SettingsService) SetWaitingEntries(list string, f func() []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == nil {
		s.waiting = map[string]func() []string{}
	}
	s.waiting[list] = f
}

// SaveEntry is SetEntry, and says what the change did.
func (s *SettingsService) SaveEntry(ctx context.Context, list, name string, raw json.RawMessage, by string) ([]SettingEffect, error) {
	if err := s.SetEntry(ctx, list, name, raw, by); err != nil {
		return nil, err
	}
	effects := s.entryEffects(ctx, list, name, ChangeChanged, by)
	s.record(ctx, effects, by)
	return effects, nil
}

// RemoveEntry is DeleteEntry, and says what the change did.
func (s *SettingsService) RemoveEntry(ctx context.Context, list, name, by string) ([]SettingEffect, error) {
	if err := s.DeleteEntry(ctx, list, name); err != nil {
		return nil, err
	}
	effects := s.entryEffects(ctx, list, name, ChangeRemoved, by)
	s.record(ctx, effects, by)
	return effects, nil
}

// entryEffects applies a saved change of a list where an applier does,
// else says what the list's mode does with it.
func (s *SettingsService) entryEffects(ctx context.Context, list, name, change, by string) []SettingEffect {
	s.mu.Lock()
	apply := s.appliers[list]
	s.mu.Unlock()
	if apply != nil {
		cfg, err := s.EffectiveStrict(ctx)
		if err == nil {
			var effects []SettingEffect
			effects, err = apply(ctx, cfg, EntryChange{List: list, Name: name, Change: change, By: by})
			if err == nil {
				if len(effects) == 0 {
					return []SettingEffect{{Setting: list, Name: name, Change: change, Applies: AppliesNow, Detail: "nothing that runs changed"}}
				}
				return effects
			}
		}
		log.Printf("settings: %s %s was saved but not applied: %v", list, name, err)
		return []SettingEffect{{Setting: list, Name: name, Change: change, Applies: AppliesRestart,
			Detail: "saved, but it could not be applied now (" + err.Error() + "): it applies at the next restart"}}
	}
	l, _ := config.LookupEntryList(list)
	return []SettingEffect{modeEffect(list, name, change, l.Mode)}
}

// ModeEffect is what a change does by its setting's mode alone.
func ModeEffect(setting, name, change string, mode config.SettingMode) SettingEffect {
	return modeEffect(setting, name, change, mode)
}

func modeEffect(setting, name, change string, mode config.SettingMode) SettingEffect {
	e := SettingEffect{Setting: setting, Name: name, Change: change}
	switch mode {
	case config.ModeRestart:
		e.Applies, e.Detail = AppliesRestart, "saved: it applies when Legato restarts"
	case config.ModeNewAgents:
		e.Applies, e.Detail = AppliesNewSessions, "agents started from now on get it; running agents keep the old value until they are resumed or reloaded"
	default:
		e.Applies, e.Detail = AppliesNow, "applied now"
	}
	return e
}

// EffectiveStrict is Effective, but a database value that would leave the
// configuration invalid is an error instead of the file alone: what reads
// settings live must keep what it runs with rather than drop the
// database's entries.
func (s *SettingsService) EffectiveStrict(ctx context.Context) (*config.Config, error) {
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
		return nil, err
	}
	return cfg, nil
}

// SetEntryCheck makes f check the configuration a change of list would
// leave, before it is kept: what only a service knows (a credential's
// profile).
func (s *SettingsService) SetEntryCheck(list string, f func(*config.Config) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checks == nil {
		s.checks = map[string]func(*config.Config) error{}
	}
	s.checks[list] = f
}

func (s *SettingsService) entryCheck(list string) func(*config.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks[list]
}

// ChangeEffect is what a saved change of a registry setting does: its
// mode's effect. A restart setting whose value is back to what this
// process started with waits for nothing.
func (s *SettingsService) ChangeEffect(v SettingValue) SettingEffect {
	e := modeEffect(v.Key, "", ChangeChanged, v.Mode)
	s.mu.Lock()
	_, known := s.started[v.Key]
	s.mu.Unlock()
	if v.Mode == config.ModeRestart && known && !v.PendingRestart {
		e.Applies, e.Detail = AppliesNow, "it is back to the value Legato runs with"
	}
	return e
}

// record keeps an audit row for each applied change (LEG-1106). A failure
// to keep it is logged: the change has been applied.
func (s *SettingsService) record(ctx context.Context, effects []SettingEffect, by string) {
	rows := make([]store.SettingChangeRow, 0, len(effects))
	for _, e := range effects {
		rows = append(rows, store.SettingChangeRow{Setting: e.Setting, Name: e.Name, Change: e.Change,
			Fields: strings.Join(e.Fields, ","), Applies: e.Applies, Detail: e.Detail, ChangedBy: by})
	}
	if err := s.db.RecordSettingChanges(ctx, rows); err != nil {
		// codeeval-ignore silent-catch: the change is applied; only its audit row is lost, and the log says so.
		log.Printf("settings: keeping the audit of %d change(s): %v", len(rows), err)
	}
}

// AppliedSetting is ChangeEffect for a registry setting just saved, with
// its audit row kept.
func (s *SettingsService) AppliedSetting(ctx context.Context, v SettingValue, change, by string) SettingEffect {
	e := s.ChangeEffect(v)
	e.Change = change
	s.record(ctx, []SettingEffect{e}, by)
	return e
}
