package service

import (
	"context"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
)

// config.yaml changes while Legato runs (LEG-1106). What reads a setting
// at each use reads the file then (Effective, EffectiveStrict, liveConfig),
// so an edit reaches it at once. A list with an applier (credentials,
// workspaces) also needs the applier run, which ApplyAll does; the
// ConfigFileWatcher runs it when the file changes, whoever edited it (a
// change set's edit included, at the watcher's next look).

// ApplyAll runs every list's applier against the configuration as it is
// now, as if each list had just been saved, and says what each did. A list
// whose applier fails is left as it runs, with a restart effect saying why.
func (s *SettingsService) ApplyAll(ctx context.Context, by string) []SettingEffect {
	cfg, err := s.EffectiveStrict(ctx)
	if err != nil {
		return []SettingEffect{{Setting: "config.yaml", Change: ChangeChanged, Applies: AppliesRestart, Detail: "not applied: " + err.Error()}}
	}
	s.mu.Lock()
	lists := make([]string, 0, len(s.appliers))
	for list := range s.appliers {
		lists = append(lists, list)
	}
	appliers := s.appliers
	s.mu.Unlock()
	sort.Strings(lists)
	var out []SettingEffect
	for _, list := range lists {
		effects, err := appliers[list](ctx, cfg, EntryChange{List: list, Change: ChangeChanged, By: by})
		if err != nil {
			log.Printf("settings: %s: not applied: %v", list, err)
			out = append(out, SettingEffect{Setting: list, Change: ChangeChanged, Applies: AppliesRestart, Detail: "not applied: " + err.Error()})
			continue
		}
		out = append(out, effects...)
	}
	return out
}

// FileProblem is why config.yaml as it is now is not used, "" when it is.
func (s *SettingsService) FileProblem() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fileProblem
}

func (s *SettingsService) setFileProblem(problem string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.fileProblem != problem
	s.fileProblem = problem
	return changed
}

// ConfigFileWatcher applies edits to config.yaml while Legato runs. One
// process on a data directory runs it.
type ConfigFileWatcher struct {
	Settings *SettingsService
	// Path is config.yaml's path.
	Path string
	// Every is how often the file is looked at. Default 2 seconds.
	Every time.Duration
	// Changed is told after each edit was read, valid or not, so Attention
	// and the web UI read the settings again.
	Changed func()
}

// fileStamp is what tells an edit: the file's size and time, or that it
// is not there.
type fileStamp struct {
	size    int64
	modTime time.Time
	missing bool
}

func stampOf(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{missing: true}
	}
	return fileStamp{size: info.Size(), modTime: info.ModTime()}
}

// Run looks at the file until ctx ends.
func (w ConfigFileWatcher) Run(ctx context.Context) {
	every := w.Every
	if every <= 0 {
		every = 2 * time.Second
	}
	last := stampOf(w.Path)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := stampOf(w.Path)
		if now == last {
			continue
		}
		last = now
		w.Check(ctx)
	}
}

// Check reads the file now: an invalid one is refused, and the settings in
// use stay as they were, with the problem for Attention; a valid one is
// applied.
func (w ConfigFileWatcher) Check(ctx context.Context) []SettingEffect {
	data, err := os.ReadFile(w.Path)
	if err != nil && !os.IsNotExist(err) {
		return w.refuse(err)
	}
	if _, err := config.LoadBytes(data); err != nil {
		return w.refuse(err)
	}
	if _, err := w.Settings.EffectiveStrict(ctx); err != nil {
		return w.refuse(err)
	}
	w.Settings.setFileProblem("")
	effects := w.Settings.ApplyAll(ctx, "config.yaml")
	w.Settings.record(ctx, append([]SettingEffect{{Setting: "config.yaml", Change: ChangeChanged, Applies: AppliesNow, Detail: "edited; applied"}}, effects...), "config.yaml")
	log.Printf("settings: config.yaml changed; applied %d change(s)", len(effects))
	if w.Changed != nil {
		w.Changed()
	}
	return effects
}

func (w ConfigFileWatcher) refuse(err error) []SettingEffect {
	problem := withoutQuotedValues(err.Error())
	log.Printf("settings: config.yaml is not used as it is now: %s", problem)
	if w.Settings.setFileProblem(problem) {
		w.Settings.record(context.Background(), []SettingEffect{{Setting: "config.yaml", Change: ChangeChanged, Applies: AppliesRestart, Detail: "edited; not used: " + problem}}, "config.yaml")
	}
	if w.Changed != nil {
		w.Changed()
	}
	return nil
}

// quotedValue is a value a YAML or validation error quotes: yaml.v3 puts
// the scalar it could not read in backquotes, and Legato's checks put
// values in double quotes.
var quotedValue = regexp.MustCompile("`[^`]*`|\"[^\"]*\"")

// withoutQuotedValues is a load error with every value it quotes taken
// out, since a value may be a secret typed into the file: what is wrong,
// and on which line, is enough to fix it.
func withoutQuotedValues(problem string) string {
	return quotedValue.ReplaceAllString(problem, "…")
}

// ConfigEditNeedsRestart names the keys of edits to config.yaml that apply
// only when Legato restarts (LEG-1106): a setting or list of mode restart,
// and any key Legato does not know the mode of, which reads at start. An
// edit of keys that all apply without one needs no restart.
func ConfigEditNeedsRestart(edits []ConfigEdit) []string {
	var out []string
	for _, e := range edits {
		if !configKeyApplies(config.PlainKey(e.Key)) {
			out = append(out, e.Key)
		}
	}
	return out
}

// configKeyApplies reports whether a plain dotted key applies without a
// restart: a setting, or one inside it, or a list's entry, whose mode is
// not restart. A credential's profile waits for a restart (the broker
// keeps the profile it runs with).
func configKeyApplies(key string) bool {
	if key == "credentials.profile" {
		return false
	}
	parts := strings.Split(key, ".")
	for n := len(parts); n > 0; n-- {
		prefix := strings.Join(parts[:n], ".")
		if s, ok := config.LookupSetting(prefix); ok {
			return s.Mode != config.ModeRestart
		}
		if l, ok := config.LookupEntryList(prefix); ok {
			return l.Mode != config.ModeRestart
		}
	}
	return false
}
