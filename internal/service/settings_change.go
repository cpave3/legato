package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/leaf/linediff"
	"gopkg.in/yaml.v3"
)

// The actions PlanChange plans.
const (
	SettingActionSet    = "set"
	SettingActionReset  = "reset"
	SettingActionDelete = "delete"
)

// SettingChange is a change to one setting, entry or field, checked and
// planned but not made: the calls a change set makes it with (the
// existing settings routes, or a config.yaml edit for what the file pins),
// its class and the value before and after, secrets hidden.
type SettingChange struct {
	Ref    string `json:"ref"`
	Kind   string `json:"kind"`
	Action string `json:"action"`
	// Class is the setting's or list's own class, which the change set's
	// classifier gives the route; a config.yaml edit is classed by itself.
	Class string `json:"class"`
	// ConfigEdit says the change is an edit to config.yaml, and Why why.
	ConfigEdit bool         `json:"config_edit,omitempty"`
	Why        string       `json:"why,omitempty"`
	Calls      []ChangeCall `json:"calls"`
	Before     any          `json:"before"`
	After      any          `json:"after"`
	Diff       string       `json:"diff,omitempty"`
}

// PlanChange checks a change to ref (a setting, list/name, or
// list/name.field) and plans it: set it to value, or reset it (a setting
// back to its default, an entry deleted, a field removed). It writes
// nothing. A setting or entry config.yaml pins, and a file-only setting,
// become a config.yaml edit; everything else is a call of the settings
// routes, PUT or DELETE /api/config/settings/{key} and
// /api/config/lists/{list}/{name}, so the change set classes it as the
// setting's own class.
func (s *SettingsService) PlanChange(ctx context.Context, ref string, value json.RawMessage, action string) (SettingChange, error) {
	if action == "" {
		action = SettingActionSet
	}
	if action == SettingActionSet && len(value) == 0 {
		return SettingChange{}, errors.New("give a value to set")
	}
	r, _, err := s.parseRef(ctx, ref)
	if err != nil {
		return SettingChange{}, err
	}
	cfg, err := s.load()
	if err != nil {
		return SettingChange{}, err
	}
	detail, err := s.Describe(ctx, ref)
	if err != nil && !(r.Kind == SettingKindEntry && errors.Is(err, config.ErrUnknownSetting)) {
		return SettingChange{}, err
	}
	plan, err := s.planFor(ctx, cfg, r, value, action, detail)
	if err != nil {
		return SettingChange{}, err
	}
	plan.Ref, plan.Kind, plan.Action = strings.TrimSpace(ref), r.Kind, action
	plan.Diff = valueDiff(plan.Ref, plan.Before, plan.After)
	return plan, nil
}

// planFor plans a change by what ref names.
func (s *SettingsService) planFor(ctx context.Context, cfg *config.Config, r settingRef, value json.RawMessage, action string, detail SettingDetail) (SettingChange, error) {
	switch r.Kind {
	case SettingKindSetting:
		return s.planSetting(ctx, cfg, r.Key, value, action, detail)
	case SettingKindFileOnly:
		return planFileOnly(r.Key, value, action, detail)
	case SettingKindEntry:
		return s.planEntry(ctx, cfg, r, value, action, detail)
	case SettingKindField:
		return s.planField(ctx, cfg, r, value, action, detail)
	}
	return SettingChange{}, fmt.Errorf("%s is a list: change one entry, as %s/<name>", r.Key, r.Key)
}

const pinnedWhy = "config.yaml pins this, so it is proposed as an edit to config.yaml"

func (s *SettingsService) planSetting(ctx context.Context, cfg *config.Config, key string, value json.RawMessage, action string, before SettingDetail) (SettingChange, error) {
	setting, _ := config.LookupSetting(key)
	plan := SettingChange{Class: string(setting.Class), Before: before.Value}
	path := "/api/config/settings/" + url.PathEscape(key)
	if action != SettingActionSet {
		plan.After = before.Default
		if cfg.Pinned(key) {
			plan.ConfigEdit, plan.Why = true, pinnedWhy+": removed from the file, then reset"
			plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Remove: true}}}, {Kind: CallAPI, Method: http.MethodDelete, Path: path}})
			return plan, nil
		}
		plan.Calls = []ChangeCall{{Kind: CallAPI, Method: http.MethodDelete, Path: path}}
		return plan, nil
	}
	if cfg.Pinned(key) {
		decoded, err := config.DecodeSetting(setting, value)
		if err != nil {
			return SettingChange{}, err
		}
		plan.After = redactSettingValue(setting, decoded)
		plan.ConfigEdit, plan.Why = true, pinnedWhy
		plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Value: decoded}}}})
		return plan, nil
	}
	canonical, err := s.Check(ctx, key, value)
	if err != nil {
		return SettingChange{}, err
	}
	var after any
	_ = json.Unmarshal(canonical, &after)
	plan.After = redactSettingValue(setting, after)
	body, _ := json.Marshal(map[string]json.RawMessage{"value": canonical})
	plan.Calls = []ChangeCall{{Kind: CallAPI, Method: http.MethodPut, Path: path, Body: body}}
	return plan, nil
}

func planFileOnly(key string, value json.RawMessage, action string, before SettingDetail) (SettingChange, error) {
	plan := SettingChange{Class: string(config.ClassRisky), Before: before.Value, ConfigEdit: true, Why: "a file-only setting lives only in config.yaml"}
	if action != SettingActionSet {
		plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Remove: true}}}})
		return plan, nil
	}
	var decoded any
	if err := json.Unmarshal(value, &decoded); err != nil {
		return SettingChange{}, fmt.Errorf("%s: invalid JSON: %w", key, err)
	}
	plan.After = decoded
	if fileOnlySecret(key) {
		plan.After = HiddenValue
	}
	plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Value: decoded}}}})
	return plan, nil
}

// entryConfigKey is an entry's place in config.yaml, as a config edit
// names it.
func entryConfigKey(l config.EntryList, name string) string {
	if l.NameField == "" {
		return l.Key + "." + name
	}
	return l.Key + "[" + l.NameField + "=" + name + "]"
}

func entryPath(list, name string) string {
	return "/api/config/lists/" + url.PathEscape(list) + "/" + url.PathEscape(name)
}

func (s *SettingsService) planEntry(ctx context.Context, cfg *config.Config, r settingRef, value json.RawMessage, action string, before SettingDetail) (SettingChange, error) {
	plan := SettingChange{Class: string(r.List.Class), Before: before.Value}
	exists := before.Ref != ""
	if action != SettingActionSet {
		if !exists {
			return SettingChange{}, fmt.Errorf("%s has no entry %q", r.Key, r.Entry)
		}
		if cfg.PinnedEntry(r.Key, r.Entry) {
			plan.ConfigEdit, plan.Why = true, pinnedWhy+": removed from the file"
			plan.Calls = []ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: entryConfigKey(r.List, r.Entry), Remove: true}}}}
			if removalKeepsEntry(r.List) {
				// The edit keeps the file's entry in the database (a move);
				// the delete then removes that copy.
				plan.Why += ", then deleted from the database it is moved to"
				plan.Calls = append(plan.Calls, ChangeCall{Kind: CallAPI, Method: http.MethodDelete, Path: entryPath(r.Key, r.Entry)})
			}
			plan.Calls = restartIfNeeded(plan.Calls)
			return plan, nil
		}
		plan.Calls = []ChangeCall{{Kind: CallAPI, Method: http.MethodDelete, Path: entryPath(r.Key, r.Entry)}}
		return plan, nil
	}
	return s.planEntryValue(ctx, cfg, r, value, plan)
}

// removalKeepsEntry says whether removing one of list's entries from
// config.yaml keeps it in the database, as the config edit does
// (pinsLeaving): never for an ordered list, nor for a list the file gives
// with an environment variable. Only then is there a row to delete after.
func removalKeepsEntry(l config.EntryList) bool {
	if l.Ordered {
		return false
	}
	data, err := os.ReadFile(config.ResolveConfigPath())
	// codeeval-ignore lost-errors/error-to-success: with no file to read there is nothing that reads an environment variable; the edit itself reads the file and fails on its own
	if err != nil {
		return true
	}
	var doc yaml.Node
	_ = yaml.Unmarshal(data, &doc)
	return !readsEnv(lookupNode(&doc, l.Key))
}

// refusePlaceholder refuses a value that still holds the placeholder a
// hidden secret is shown as: saving it would replace the secret.
func refusePlaceholder(value json.RawMessage) error {
	if strings.Contains(string(value), `"`+HiddenValue+`"`) || strings.Contains(string(value), `"(set in config.yaml)"`) {
		return fmt.Errorf("the value holds %s, which stands for a secret that is not shown: give the secret's reference (legato://…) instead", HiddenValue)
	}
	return nil
}

// planEntryValue plans an entry's whole new value.
func (s *SettingsService) planEntryValue(ctx context.Context, cfg *config.Config, r settingRef, value json.RawMessage, plan SettingChange) (SettingChange, error) {
	if err := refusePlaceholder(value); err != nil {
		return SettingChange{}, err
	}
	var decoded any
	if err := json.Unmarshal(value, &decoded); err != nil {
		return SettingChange{}, fmt.Errorf("%s/%s: invalid JSON: %w", r.Key, r.Entry, err)
	}
	plan.After = RedactSecrets(decoded)
	if cfg.PinnedEntry(r.Key, r.Entry) {
		plan.ConfigEdit, plan.Why = true, pinnedWhy
		plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: entryConfigKey(r.List, r.Entry), Value: decoded}}}})
		return plan, nil
	}
	canonical, err := s.CheckEntry(ctx, r.Key, r.Entry, value)
	if err != nil {
		return SettingChange{}, err
	}
	body, _ := json.Marshal(map[string]json.RawMessage{"value": canonical})
	plan.Calls = []ChangeCall{{Kind: CallAPI, Method: http.MethodPut, Path: entryPath(r.Key, r.Entry), Body: body}}
	return plan, nil
}

// planField plans a change to one field inside an entry: the whole entry
// with the field set (or removed), since the routes take whole entries.
// Another change to the entry between the read and the write is lost; the
// before and after show the whole entry, for the approver to see.
func (s *SettingsService) planField(ctx context.Context, cfg *config.Config, r settingRef, value json.RawMessage, action string, detail SettingDetail) (SettingChange, error) {
	plan := SettingChange{Class: string(r.List.Class)}
	if err := refusePlaceholder(value); err != nil {
		return SettingChange{}, err
	}
	if cfg.PinnedEntry(r.Key, r.Entry) {
		key := entryConfigKey(r.List, r.Entry) + "." + r.Field
		plan.ConfigEdit, plan.Why, plan.Before = true, pinnedWhy, detail.Value
		if action != SettingActionSet {
			plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Remove: true}}}})
			return plan, nil
		}
		var decoded any
		if err := json.Unmarshal(value, &decoded); err != nil {
			return SettingChange{}, fmt.Errorf("%s: invalid JSON: %w", r.Field, err)
		}
		plan.After = RedactSecrets(map[string]any{r.Field: decoded}).(map[string]any)[r.Field]
		plan.Calls = restartIfNeeded([]ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Value: decoded}}}})
		return plan, nil
	}
	entries, err := s.db.SettingEntries(ctx)
	if err != nil {
		return SettingChange{}, err
	}
	var raw json.RawMessage
	for name, v := range entries[r.Key] {
		if strings.EqualFold(name, r.Entry) {
			raw = v
		}
	}
	var whole map[string]any
	if err := json.Unmarshal(raw, &whole); err != nil || whole == nil {
		return SettingChange{}, fmt.Errorf("%s/%s is not an object with fields", r.Key, r.Entry)
	}
	before, _ := json.Marshal(whole)
	var beforeValue any
	_ = json.Unmarshal(before, &beforeValue)
	plan.Before = RedactSecrets(beforeValue)
	if err := setField(whole, r.Field, value, action != SettingActionSet); err != nil {
		return SettingChange{}, err
	}
	next, _ := json.Marshal(whole)
	return s.planEntryValue(ctx, cfg, r, next, plan)
}

// setField sets (or removes) a dotted field in m, making objects on the way.
func setField(m map[string]any, field string, value json.RawMessage, remove bool) error {
	parts := strings.Split(field, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			if remove {
				return nil
			}
			if _, set := m[p]; set {
				return fmt.Errorf("%s is not an object", p)
			}
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	last := parts[len(parts)-1]
	if remove {
		delete(m, last)
		return nil
	}
	var v any
	if err := json.Unmarshal(value, &v); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", field, err)
	}
	m[last] = v
	return nil
}

// valueDiff is the unified diff of two values as indented JSON.
func valueDiff(ref string, before, after any) string {
	text := func(v any) string {
		if v == nil {
			return ""
		}
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(data) + "\n"
	}
	return linediff.Unified(ref+" (before)", ref+" (after)", text(before), text(after), 3)
}

// ProposeSettingChange puts a planned setting change to the operator as a
// change set from outside a Reeve session (legato config set|reset), as
// ProposeImport does: it does not wait for the decision.
func (c *ChangeSetService) ProposeSettingChange(ctx context.Context, reason string, plan SettingChange) (ChangeSetOutcome, error) {
	return c.propose(ctx, "", reason, plan.Calls, time.Millisecond, false)
}

// Shown is the plan as it may be shown: each call's body with its secrets
// hidden. A field's call carries its whole entry, other fields included.
func (c SettingChange) Shown() SettingChange {
	calls := make([]ChangeCall, len(c.Calls))
	for i, call := range c.Calls {
		var body any
		if json.Unmarshal(call.Body, &body) == nil {
			call.Body, _ = json.Marshal(RedactSecrets(body))
		}
		calls[i] = call
	}
	c.Calls = calls
	return c
}

// restartIfNeeded adds an optional restart to calls when a config.yaml
// edit among them changes a key Legato reads at start (LEG-1106): Legato
// applies an edit of the file while it runs.
func restartIfNeeded(calls []ChangeCall) []ChangeCall {
	var edits []ConfigEdit
	for _, c := range calls {
		if c.Kind == CallConfigEdit {
			edits = append(edits, c.Edits...)
		}
	}
	if len(ConfigEditNeedsRestart(edits)) == 0 {
		return calls
	}
	return append(calls, ChangeCall{Kind: CallRestart, Optional: true})
}
