package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKnowledgeIsOffUntilADriverIsSet(t *testing.T) {
	cfg, err := LoadBytes([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Knowledge.Driver != "" || cfg.Knowledge.Obsidian.Vault != "" || cfg.Knowledge.Obsidian.Folder != "" {
		t.Fatalf("knowledge = %+v, want all empty", cfg.Knowledge)
	}
}

func TestKnowledgeLoadsAVaultAndAFolderAndPinsThem(t *testing.T) {
	cfg, err := LoadBytes([]byte("knowledge:\n  driver: obsidian\n  obsidian:\n    vault: ~/Notes\n    folder: Legato/pages\n"))
	if err != nil {
		t.Fatal(err)
	}
	k := cfg.Knowledge
	if k.Driver != "obsidian" || k.Obsidian.Vault != "~/Notes" || k.Obsidian.Folder != "Legato/pages" {
		t.Fatalf("knowledge = %+v", k)
	}
	for _, key := range []string{"knowledge.driver", "knowledge.obsidian.vault", "knowledge.obsidian.folder"} {
		if !cfg.Pinned(key) {
			t.Errorf("%s is not pinned by config.yaml", key)
		}
	}
}

func TestKnowledgeRefusesABadPinnedValue(t *testing.T) {
	for name, file := range map[string]string{
		"unknown driver":     "knowledge:\n  driver: notion\n",
		"relative vault":     "knowledge:\n  obsidian:\n    vault: Notes\n",
		"folder with ..":     "knowledge:\n  obsidian:\n    vault: /v\n    folder: a/../b\n",
		"folder from root":   "knowledge:\n  obsidian:\n    vault: /v\n    folder: /pages\n",
		"folder only ..":     "knowledge:\n  obsidian:\n    vault: /v\n    folder: ..\n",
		"tilde without path": "knowledge:\n  obsidian:\n    vault: ~notes\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadBytes([]byte(file))
			if err == nil || !strings.Contains(err.Error(), "knowledge.") {
				t.Fatalf("err = %v, want one naming the knowledge setting", err)
			}
		})
	}
}

func TestKnowledgeSettingsAreLiveRiskyAndInTheirSection(t *testing.T) {
	for _, tc := range []struct{ key, group string }{
		{"knowledge.driver", GroupLead},
		{"knowledge.obsidian.vault", "Knowledge base"},
		{"knowledge.obsidian.folder", "Knowledge base"},
	} {
		s, ok := LookupSetting(tc.key)
		if !ok {
			t.Fatalf("%s is not registered", tc.key)
		}
		if s.Mode != ModeLive || s.Class != ClassRisky {
			t.Errorf("%s: mode %s, class %s, want live and risky", tc.key, s.Mode, s.Class)
		}
		if s.Section != SectionKnowledge || s.Group != tc.group {
			t.Errorf("%s: section %q group %q, want %q %q", tc.key, s.Section, s.Group, SectionKnowledge, tc.group)
		}
	}
	sections := SettingSections()
	for i, id := range sections {
		if id == SectionLearn && (i+1 >= len(sections) || sections[i+1] != SectionKnowledge) {
			t.Fatalf("sections %v: knowledge must come right after learn", sections)
		}
	}
}

func TestKnowledgeSettingsCheckWhatIsSavedHere(t *testing.T) {
	cases := []struct {
		key, raw string
		ok       bool
	}{
		{"knowledge.driver", `"obsidian"`, true},
		{"knowledge.driver", `""`, true},
		{"knowledge.driver", `"notion"`, false},
		{"knowledge.obsidian.vault", `"/home/me/Notes"`, true},
		{"knowledge.obsidian.vault", `"~/Notes"`, true},
		{"knowledge.obsidian.vault", `""`, true},
		{"knowledge.obsidian.vault", `"Notes"`, false},
		{"knowledge.obsidian.folder", `"Legato/pages"`, true},
		{"knowledge.obsidian.folder", `""`, true},
		{"knowledge.obsidian.folder", `"../out"`, false},
		{"knowledge.obsidian.folder", `"/abs"`, false},
	}
	for _, tc := range cases {
		s, _ := LookupSetting(tc.key)
		_, err := DecodeSetting(s, json.RawMessage(tc.raw))
		if (err == nil) != tc.ok {
			t.Errorf("%s = %s: err %v, want ok %v", tc.key, tc.raw, err, tc.ok)
		}
	}
}

func TestLegatoRunsObsidianSyncIsALiveRiskySwitchOffByDefault(t *testing.T) {
	s, ok := LookupSetting("knowledge.obsidian.run_sync")
	if !ok {
		t.Fatal("knowledge.obsidian.run_sync is not registered")
	}
	if s.Kind != KindBool || s.Mode != ModeLive || s.Class != ClassRisky {
		t.Errorf("kind %s, mode %s, class %s, want a live, risky bool", s.Kind, s.Mode, s.Class)
	}
	if s.Section != SectionKnowledge || s.Group != "Obsidian Sync" || s.Title != "Legato runs Obsidian Sync" {
		t.Errorf("section %q group %q title %q", s.Section, s.Group, s.Title)
	}
	cfg, err := LoadBytes([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Knowledge.Obsidian.RunSync {
		t.Fatal("run_sync is on by default")
	}
	cfg, err = LoadBytes([]byte("knowledge:\n  obsidian:\n    run_sync: true\n"))
	if err != nil || !cfg.Knowledge.Obsidian.RunSync || !cfg.Pinned("knowledge.obsidian.run_sync") {
		t.Fatalf("run_sync from config.yaml: %v, %+v", err, cfg.Knowledge.Obsidian)
	}
}

// LEG-849: the vault the operator confirmed the desktop app will not sync.
func TestTheDesktopAppConfirmationIsALiveRiskyStringInObsidianSync(t *testing.T) {
	s, ok := LookupSetting("knowledge.obsidian.desktop_confirmed")
	if !ok {
		t.Fatal("knowledge.obsidian.desktop_confirmed is not registered")
	}
	if s.Kind != KindString || s.Mode != ModeLive || s.Class != ClassRisky {
		t.Errorf("kind %s, mode %s, class %s, want a live, risky string", s.Kind, s.Mode, s.Class)
	}
	if s.Section != SectionKnowledge || s.Group != "Obsidian Sync" || s.Title != "App confirmed for this vault" {
		t.Errorf("section %q group %q title %q", s.Section, s.Group, s.Title)
	}
	cfg, err := LoadBytes([]byte("knowledge:\n  obsidian:\n    desktop_confirmed: ~/vault\n"))
	if err != nil || cfg.Knowledge.Obsidian.DesktopConfirmed != "~/vault" || !cfg.Pinned("knowledge.obsidian.desktop_confirmed") {
		t.Fatalf("desktop_confirmed from config.yaml: %v, %+v", err, cfg.Knowledge.Obsidian)
	}
}
