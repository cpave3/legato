package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/cpave3/legato/config"
)

// Finding and reading settings by name, for the Reeve's settings tool and
// legato config search|get: the registry, the file-only settings, the
// lists of named entries and the fields inside their entries, each with
// its value, where it comes from, its class and its line in the
// configuration reference. Local and deterministic: no model, no map order.

// The kinds of thing a settings reference names.
const (
	SettingKindSetting  = "setting"
	SettingKindFileOnly = "file_only"
	SettingKindList     = "list"
	SettingKindEntry    = "entry"
	SettingKindField    = "field"
	SettingKindRelated  = "related"
)

// SettingHit is one setting, list, entry or field inside an entry, as
// search and get give it. Value never holds a secret: a secret setting
// shows its name (legato://…), and a secret given in config.yaml is hidden.
type SettingHit struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"`
	Title string `json:"title,omitempty"`
	Help  string `json:"help,omitempty"`
	Value any    `json:"value,omitempty"`
	// Source is default, config.yaml or database; FileLine the line of
	// config.yaml when it is config.yaml.
	Source         string `json:"source,omitempty"`
	FileLine       int    `json:"file_line,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	UpdatedBy      string `json:"updated_by,omitempty"`
	Class          string `json:"class,omitempty"`
	Mode           string `json:"mode,omitempty"`
	FileOnly       bool   `json:"file_only,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	PendingRestart bool   `json:"pending_restart,omitempty"`
	Secret         bool   `json:"secret,omitempty"`
	SecretStatus   string `json:"secret_status,omitempty"`
	// Docs is the page of the manual that describes it.
	Docs string `json:"docs,omitempty"`
	// Match says what of it matched a search: ref, key, title, help,
	// value or reference.
	Match string `json:"match,omitempty"`
	score int
	order int
}

// SettingDetail is one reference in full (get): a setting with its default
// and the value Legato started with, a list with every entry.
type SettingDetail struct {
	SettingHit
	ValueKind    string       `json:"value_kind,omitempty"`
	Enum         []string     `json:"enum,omitempty"`
	Default      any          `json:"default,omitempty"`
	StartedValue any          `json:"started_value,omitempty"`
	Entries      []SettingHit `json:"entries,omitempty"`
	// Fields are the fields an entry of a list can have.
	Fields []string `json:"fields,omitempty"`
	// Explain names the key to explain, for a setting that combines with
	// others (the reviewer, new work's agent).
	Explain string `json:"explain,omitempty"`
}

// SetReference gives the service the configuration reference
// (site/src/content/docs/reference/configuration.md), which search reads
// and each hit links to.
func (s *SettingsService) SetReference(markdown string) {
	ref := parseConfigReference(markdown)
	s.mu.Lock()
	s.reference = ref
	s.mu.Unlock()
}

// configReference is the configuration reference as search reads it: for
// each name in backticks, the section it is first named in and the lines
// that name it.
type configReference struct {
	anchors map[string]string
	lines   map[string][]string
}

var backticked = regexp.MustCompile("`([^`]+)`")

const configReferencePage = "/legato/reference/configuration/"

func parseConfigReference(markdown string) configReference {
	ref := configReference{anchors: map[string]string{}, lines: map[string][]string{}}
	anchor := ""
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(line, "#") {
			if heading := strings.TrimSpace(strings.TrimLeft(line, "#")); heading != "" {
				anchor = slugify(heading)
			}
			continue
		}
		for _, m := range backticked.FindAllStringSubmatch(line, -1) {
			name := strings.TrimSpace(m[1])
			if _, seen := ref.anchors[name]; !seen {
				ref.anchors[name] = anchor
			}
			if !slices.Contains(ref.lines[name], line) {
				ref.lines[name] = append(ref.lines[name], line)
			}
		}
	}
	return ref
}

// slugify makes a heading's anchor as Starlight does (github-slugger):
// lower case, punctuation dropped, spaces as dashes.
func slugify(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}

// docs is the manual's link for a name, the nearest named parent's when it
// is not named itself.
func (r configReference) docs(names ...string) string {
	for _, name := range names {
		for n := name; n != ""; {
			if anchor, ok := r.anchors[n]; ok {
				if anchor == "" {
					return configReferencePage
				}
				return configReferencePage + "#" + anchor
			}
			i := strings.LastIndexAny(n, ".")
			if i < 0 {
				break
			}
			n = n[:i]
		}
	}
	if len(r.anchors) == 0 {
		return ""
	}
	return configReferencePage
}

// describeLine is a reference line naming name, as plain text: a table
// row's description, else the line.
func (r configReference) describeLine(name string) string {
	lines := r.lines[name]
	if len(lines) == 0 {
		return ""
	}
	line := strings.TrimSpace(lines[0])
	if strings.HasPrefix(line, "|") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		line = strings.TrimSpace(cells[len(cells)-1])
	}
	line = strings.ReplaceAll(line, "`", "")
	if len(line) > 240 {
		line = line[:240] + "…"
	}
	return line
}

// secretFields are the fields of an entry that hold a secret: shown only
// as a reference (legato://…, op://…, env:…), never a value.
var secretFields = map[string]bool{"secret": true, "token": true, "api_key": true, "apikey": true, "password": true, "key": true,
	"master_key": true, "client_secret": true, "private_key": true, "access_token": true, "refresh_token": true}

// HiddenValue stands for a secret search and get never show.
const HiddenValue = "(hidden)"

// RedactSecrets is v with every secret field's value hidden unless it is a
// reference, through maps and lists, as a copy. v is JSON-shaped.
func RedactSecrets(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if s, ok := val.(string); ok && secretFields[strings.ToLower(k)] && s != "" && !namesSecret(s) {
				out[k] = HiddenValue
				continue
			}
			out[k] = RedactSecrets(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = RedactSecrets(t[i])
		}
		return out
	}
	return v
}

// namesSecret reports whether s names a secret rather than holding one.
func namesSecret(s string) bool {
	switch {
	case s == HiddenValue, s == "(set in config.yaml)":
		return true
	case strings.Contains(s, "://"):
		// A store's reference, but not an address with a password in it.
		return !strings.Contains(s, "@")
	}
	return strings.HasPrefix(s, "env:") || strings.HasPrefix(s, "file:")
}

// redactSettingValue hides a secret setting's value unless it is a name.
func redactSettingValue(setting config.Setting, v any) any {
	if !setting.Secret {
		return v
	}
	if s, ok := v.(string); ok && s != "" && !namesSecret(s) {
		return HiddenValue
	}
	return v
}

// fileOnlySecret reports whether a file-only setting holds a secret, whose
// value is shown only as whether it is set.
func fileOnlySecret(key string) bool { return strings.HasPrefix(key, "secrets.") }

// relatedHits are things people look for under settings that are not
// settings: where to look instead.
var relatedHits = []SettingHit{
	{Ref: "review_passes.reviewer", Kind: SettingKindRelated, Title: "Review overrides: a workflow step's reviewer, or a main's Hand off review",
		Help: "Not a setting. A loop's override, the usage profile's reviewer and review_passes.reviewer combine: explain review_passes.reviewer (with repo, or loop=<id>) says which wins."},
	{Ref: "agents.default_tool", Kind: SettingKindRelated, Title: "Which agent new work starts with",
		Help: "Not one setting: the usage profile's agent, agents.default_tool and swarm.worker.agent combine. explain agents.default_tool (with repo) says which wins."},
}

// catalogue is every reference search can find, with its value, in a
// fixed order: the registry, the file-only settings, then each list with
// its entries and their fields.
func (s *SettingsService) catalogue(ctx context.Context) ([]SettingHit, error) {
	ref := s.configReference()
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	var out []SettingHit
	for _, part := range []func(context.Context, *config.Config, configReference) ([]SettingHit, error){s.settingHits, s.fileOnlyHits, s.listHits} {
		hits, err := part(ctx, cfg, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, hits...)
	}
	out = append(out, otherHits(ref)...)
	for i := range out {
		out[i].order = i
	}
	return out, nil
}

func (s *SettingsService) settingHits(ctx context.Context, cfg *config.Config, ref configReference) ([]SettingHit, error) {
	values, err := s.List(ctx)
	out := make([]SettingHit, 0, len(values))
	for _, v := range values {
		out = append(out, settingHit(v, cfg, ref))
	}
	return out, err
}

func (s *SettingsService) fileOnlyHits(ctx context.Context, cfg *config.Config, ref configReference) ([]SettingHit, error) {
	values, err := s.FileOnlyValues(ctx)
	var out []SettingHit
	for _, key := range config.FileOnlySettings() {
		out = append(out, fileOnlyHit(key, values, cfg, ref))
	}
	return out, err
}

// listHits are each list, its entries with their fields, and the fields
// any entry can have.
func (s *SettingsService) listHits(ctx context.Context, cfg *config.Config, ref configReference) ([]SettingHit, error) {
	lists, err := s.Lists(ctx)
	var out []SettingHit
	for _, l := range lists {
		out = append(out, listHit(l, ref))
		for _, e := range l.Entries {
			entry := entryHit(l, e, cfg, ref)
			out = append(append(out, entry), fieldHits(entry, e.Value)...)
		}
		for _, f := range config.EntryFields(l.Key) {
			out = append(out, SettingHit{Ref: l.Key + "/*." + f, Kind: SettingKindField, Title: l.Title + ": " + f,
				Help: "A field of each entry of " + l.Key + ".", Class: string(l.Class), Mode: string(l.Mode), Docs: ref.docs(l.Key)})
		}
	}
	return out, err
}

// otherHits are the tabled lists and the related hints.
func otherHits(ref configReference) []SettingHit {
	var out []SettingHit
	for _, key := range tabledListKeys() {
		out = append(out, SettingHit{Ref: key, Kind: SettingKindList, Title: key,
			Help: "Kept in a table of its own: change it on its Settings page or its own route. " + ref.describeLine(key), Docs: ref.docs(key)})
	}
	for _, r := range relatedHits {
		r.Docs = ref.docs(r.Ref)
		out = append(out, r)
	}
	return out
}

// tabledListKeys are the lists config.EntryLists names that the entry
// table does not keep.
func tabledListKeys() []string {
	var out []string
	for _, key := range config.EntryLists() {
		if _, ok := config.LookupEntryList(key); !ok {
			out = append(out, key)
		}
	}
	return out
}

func (s *SettingsService) configReference() configReference {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reference
}

func settingHit(v SettingValue, cfg *config.Config, ref configReference) SettingHit {
	h := SettingHit{Ref: v.Key, Kind: SettingKindSetting, Title: v.Title, Help: firstNonEmpty(v.Help, ref.describeLine(v.Key)),
		Value: redactSettingValue(v.Setting, v.Value), Source: v.Source, UpdatedAt: v.UpdatedAt, UpdatedBy: v.UpdatedBy,
		Class: string(v.Class), Mode: string(v.Mode), Pinned: v.Pinned, PendingRestart: v.PendingRestart,
		Secret: v.Secret, SecretStatus: v.SecretStatus, Docs: ref.docs(v.Key)}
	if v.Source == SettingFromFile && cfg != nil {
		h.FileLine = cfg.FileLine(v.Key)
	}
	return h
}

func fileOnlyHit(key string, values map[string]string, cfg *config.Config, ref configReference) SettingHit {
	value := values[key]
	if fileOnlySecret(key) && value != "" {
		value = "set"
	}
	h := SettingHit{Ref: key, Kind: SettingKindFileOnly, Title: key, Help: firstNonEmpty(ref.describeLine(key), "Lives only in config.yaml."),
		Source: SettingFromFile, Class: string(config.ClassRisky), Mode: string(config.ModeRestart), FileOnly: true, Docs: ref.docs(key)}
	if value != "" {
		h.Value = value
	} else {
		h.Source = SettingFromDefault
	}
	if cfg != nil {
		h.FileLine = cfg.FileLine(key)
	}
	return h
}

func listHit(l SettingList, ref configReference) SettingHit {
	help := ref.describeLine(l.Key)
	if l.OwnRule {
		help = joinNote(help, "the Reeve's own rules: changed only with a signed approval")
	}
	return SettingHit{Ref: l.Key, Kind: SettingKindList, Title: l.Title, Help: help, Value: fmt.Sprintf("%d entries", len(l.Entries)),
		Class: string(l.Class), Mode: string(l.Mode), Docs: ref.docs(l.Key)}
}

func entryHit(l SettingList, e SettingEntryValue, cfg *config.Config, ref configReference) SettingHit {
	h := SettingHit{Ref: l.Key + "/" + e.Name, Kind: SettingKindEntry, Title: l.Title + ": " + e.Name, Value: RedactSecrets(e.Value),
		Source: e.Source, UpdatedAt: e.UpdatedAt, UpdatedBy: e.UpdatedBy, Class: string(l.Class), Mode: string(l.Mode),
		Pinned: e.Pinned, PendingRestart: slices.Contains(l.PendingEntries, e.Name), Docs: ref.docs(l.Key)}
	if e.Pinned && cfg != nil {
		h.FileLine = cfg.FileEntryLine(l.Key, e.Name)
	}
	return h
}

// fieldHits are the fields inside an entry, objects and leaves, in sorted
// order.
func fieldHits(entry SettingHit, value any) []SettingHit {
	var out []SettingHit
	var walk func(path string, v any)
	walk = func(path string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := k
			if path != "" {
				p = path + "." + k
			}
			f := entry
			f.Ref, f.Kind, f.Title, f.Value, f.Help = entry.Ref+"."+p, SettingKindField, entry.Title+": "+p, m[k], ""
			out = append(out, f)
			walk(p, m[k])
		}
	}
	walk("", RedactSecrets(value))
	return out
}

// searchTokens splits a query on spaces, dots, slashes, underscores and
// dashes, lower-cased.
func searchTokens(q string) []string {
	return strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("./_-[]*=", r)
	})
}

// The weights of what a token matched, best first.
const (
	scoreExactRef  = 1000
	scoreSegment   = 60
	scorePrefix    = 50
	scoreSubstring = 40
	scoreTitle     = 30
	scoreHelp      = 20
	scoreValue     = 15
	scoreReference = 10
)

func scoreHit(h SettingHit, query string, tokens []string, ref configReference) (int, string) {
	if strings.EqualFold(strings.TrimSpace(query), h.Ref) {
		return scoreExactRef, "ref"
	}
	segments := searchTokens(h.Ref)
	fields := hitFields(h, ref)
	total, best, bestScore := 0, "", 0
	for _, t := range tokens {
		score, what := scoreToken(t, segments, fields)
		if score == 0 {
			return 0, ""
		}
		total += score
		if score > bestScore {
			bestScore, best = score, what
		}
	}
	return total, best
}

// hitField is a text of a hit a word may be found in, with its weight.
type hitField struct {
	hay   string
	score int
	what  string
}

// hitFields are a hit's texts, lower-cased, best first.
func hitFields(h SettingHit, ref configReference) []hitField {
	value := ""
	if h.Kind == SettingKindField || h.Kind == SettingKindEntry || h.Kind == SettingKindSetting {
		raw, _ := json.Marshal(h.Value)
		value = strings.ToLower(string(raw))
	}
	return []hitField{
		{strings.ToLower(h.Ref), scoreSubstring, "key"}, {strings.ToLower(h.Title), scoreTitle, "title"},
		{strings.ToLower(h.Help), scoreHelp, "help"}, {value, scoreValue, "value"},
		{strings.ToLower(strings.Join(ref.lines[h.Ref], "\n")), scoreReference, "reference"},
	}
}

// scoreToken is the best one word scores: a word of the key, its start,
// then the first text that holds it.
func scoreToken(t string, segments []string, fields []hitField) (int, string) {
	score := 0
	for _, seg := range segments {
		if seg == t {
			return scoreSegment, "key"
		}
		if strings.HasPrefix(seg, t) {
			score = scorePrefix
		}
	}
	if score > 0 {
		return score, "key"
	}
	for _, f := range fields {
		if strings.Contains(f.hay, t) {
			return f.score, f.what
		}
	}
	return 0, ""
}

// kindOrder breaks a tie: settings before lists, lists before entries,
// entries before their fields, related hints last.
var kindOrder = map[string]int{SettingKindSetting: 0, SettingKindFileOnly: 1, SettingKindList: 2, SettingKindEntry: 3, SettingKindField: 4, SettingKindRelated: 5}

// Search finds settings, lists, entries and the fields inside entries that
// match every word of query, best first: the exact reference, then a word
// of the key, part of it, the title, the help, a value and the
// configuration reference. Ties keep the registry's order. At most limit
// (20 when 0).
func (s *SettingsService) Search(ctx context.Context, query string, limit int) ([]SettingHit, error) {
	tokens := searchTokens(query)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("give words to search for")
	}
	if limit <= 0 {
		limit = 20
	}
	all, err := s.catalogue(ctx)
	if err != nil {
		return nil, err
	}
	ref := s.configReference()
	var hits []SettingHit
	for _, h := range all {
		score, what := scoreHit(h, query, tokens, ref)
		if score == 0 {
			continue
		}
		h.score, h.Match = score, what
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if kindOrder[a.Kind] != kindOrder[b.Kind] {
			return kindOrder[a.Kind] < kindOrder[b.Kind]
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.Ref < b.Ref
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// settingRef is a reference split: a setting or file-only key, a list, an
// entry of it, or a field inside an entry.
type settingRef struct {
	Kind  string
	Key   string
	List  config.EntryList
	Entry string
	Field string
}

// parseRef splits ref against the registry and the lists' entries. An
// entry's name may hold dots and slashes (a repository, a path): the
// longest name that ref starts with is taken.
func (s *SettingsService) parseRef(ctx context.Context, ref string) (settingRef, *SettingList, error) {
	ref = strings.TrimSpace(ref)
	if r, ok, err := plainRef(ref); ok || err != nil {
		return r, nil, err
	}
	list, ok := entryListOf(ref)
	if !ok {
		return settingRef{}, nil, fmt.Errorf("%s: %w", ref, config.ErrUnknownSetting)
	}
	entries, err := s.listNamed(ctx, list.Key)
	if err != nil {
		return settingRef{}, nil, err
	}
	if ref == list.Key {
		return settingRef{Kind: SettingKindList, Key: list.Key, List: list}, entries, nil
	}
	return entryRef(list, strings.TrimPrefix(ref, list.Key+"/"), entries), entries, nil
}

// plainRef is a ref that names no list: a setting, a file-only setting, or
// one this tool refuses with why.
func plainRef(ref string) (settingRef, bool, error) {
	switch {
	case isRegistered(ref):
		return settingRef{Kind: SettingKindSetting, Key: ref}, true, nil
	case slices.Contains(config.FileOnlySettings(), ref):
		return settingRef{Kind: SettingKindFileOnly, Key: ref}, true, nil
	case slices.Contains(tabledListKeys(), ref):
		return settingRef{}, false, fmt.Errorf("%s is kept in a table of its own: change it on its Settings page or its own route", ref)
	case strings.HasPrefix(ref, "explain:"):
		return settingRef{}, false, fmt.Errorf("%s is not a setting: explain %s", ref, strings.TrimPrefix(ref, "explain:"))
	}
	return settingRef{}, false, nil
}

func isRegistered(key string) bool {
	_, ok := config.LookupSetting(key)
	return ok
}

// entryListOf is the list ref is or is inside: the longest list key it
// starts with.
func entryListOf(ref string) (config.EntryList, bool) {
	var found config.EntryList
	for _, l := range config.EntryListDefs() {
		if (ref == l.Key || strings.HasPrefix(ref, l.Key+"/")) && len(l.Key) > len(found.Key) {
			found = l
		}
	}
	return found, found.Key != ""
}

// listNamed is one list with its entries.
func (s *SettingsService) listNamed(ctx context.Context, key string) (*SettingList, error) {
	lists, err := s.Lists(ctx)
	if err != nil {
		return nil, err
	}
	for i := range lists {
		if lists[i].Key == key {
			return &lists[i], nil
		}
	}
	return nil, nil
}

// entryRef splits what follows a list's key: an entry's name, or the
// longest entry name followed by .field.
func entryRef(list config.EntryList, rest string, entries *SettingList) settingRef {
	out := settingRef{Kind: SettingKindEntry, Key: list.Key, List: list, Entry: rest}
	if entries == nil {
		return out
	}
	best := ""
	for _, e := range entries.Entries {
		if strings.EqualFold(e.Name, rest) {
			out.Entry = e.Name
			return out
		}
		if len(e.Name) > len(best) && strings.HasPrefix(strings.ToLower(rest), strings.ToLower(e.Name)+".") {
			best = e.Name
		}
	}
	if best != "" {
		out.Kind, out.Entry, out.Field = SettingKindField, best, rest[len(best)+1:]
	}
	return out
}

// Describe is one reference in full: a setting's key, a list's key, a
// list's entry (list/name) or a field inside one (list/name.field).
func (s *SettingsService) Describe(ctx context.Context, ref string) (SettingDetail, error) {
	r, entries, err := s.parseRef(ctx, ref)
	if err != nil {
		return SettingDetail{}, err
	}
	cfg, err := s.load()
	if err != nil {
		return SettingDetail{}, err
	}
	refs := s.configReference()
	switch r.Kind {
	case SettingKindSetting:
		return s.describeSetting(ctx, r.Key, cfg, refs)
	case SettingKindFileOnly:
		values, err := s.FileOnlyValues(ctx)
		if err != nil {
			return SettingDetail{}, err
		}
		return SettingDetail{SettingHit: fileOnlyHit(r.Key, values, cfg, refs)}, nil
	case SettingKindList:
		d := SettingDetail{SettingHit: listHit(*entries, refs), Fields: config.EntryFields(r.Key), Entries: []SettingHit{}, Explain: explainKeyFor(r.Key)}
		for _, e := range entries.Entries {
			d.Entries = append(d.Entries, entryHit(*entries, e, cfg, refs))
		}
		return d, nil
	}
	return describeEntry(r, entries, cfg, refs)
}

func (s *SettingsService) describeSetting(ctx context.Context, key string, cfg *config.Config, refs configReference) (SettingDetail, error) {
	v, err := s.Get(ctx, key)
	if err != nil {
		return SettingDetail{}, err
	}
	d := SettingDetail{SettingHit: settingHit(v, cfg, refs), ValueKind: string(v.Kind), Enum: v.Enum,
		Default: redactSettingValue(v.Setting, v.Default), Explain: explainKeyFor(key)}
	if v.HasStartedValue() {
		d.StartedValue = redactSettingValue(v.Setting, v.StartedValue)
	}
	return d, nil
}

// describeEntry is an entry in full, or a field inside it.
func describeEntry(r settingRef, entries *SettingList, cfg *config.Config, refs configReference) (SettingDetail, error) {
	entry := findEntry(entries, r.Entry)
	if entry == nil {
		return SettingDetail{}, fmt.Errorf("%s has no entry %q: %w", r.Key, r.Entry, config.ErrUnknownSetting)
	}
	hit := entryHit(*entries, *entry, cfg, refs)
	d := SettingDetail{SettingHit: hit, Fields: config.EntryFields(r.Key), Explain: explainKeyFor(r.Key + "/" + r.Field)}
	if r.Kind != SettingKindField {
		return d, nil
	}
	v, ok := fieldValue(hit.Value, r.Field)
	d.Ref, d.Kind, d.Title, d.Value = hit.Ref+"."+r.Field, SettingKindField, hit.Title+": "+r.Field, v
	if !ok {
		d.Help = "Not set in this entry."
	}
	return d, nil
}

func findEntry(entries *SettingList, name string) *SettingEntryValue {
	if entries == nil {
		return nil
	}
	for i := range entries.Entries {
		if strings.EqualFold(entries.Entries[i].Name, name) {
			return &entries.Entries[i]
		}
	}
	return nil
}

// fieldValue reads a dotted field from a JSON-shaped value.
func fieldValue(v any, field string) (any, bool) {
	for _, part := range strings.Split(field, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[part]; !ok {
			return nil, false
		}
	}
	return v, true
}

// explainKeyFor names the explanation that says which value wins, for a
// setting that combines with others.
func explainKeyFor(ref string) string {
	switch {
	case strings.HasPrefix(ref, "review_passes.reviewer"), strings.HasPrefix(ref, "usage.profiles/") && strings.Contains(ref, "reviewer"):
		return "review_passes.reviewer"
	case ref == "agents.default_tool", ref == "swarm.worker.agent", ref == "usage.profiles", ref == "usage.fallback_profile", ref == "usage.rules", ref == "usage.repositories":
		return "agents.default_tool"
	}
	return ""
}
