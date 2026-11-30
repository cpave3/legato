package config

import (
	"strings"
	"testing"
)

func TestCloneProvisioningIsOffUnlessARepositoryTurnsItOn(t *testing.T) {
	cfg, err := LoadBytes([]byte("{}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := cfg.Agents.ProvisionMode("acme/widget"); mode != ProvisionOff {
		t.Errorf("with no setting the mode is %q", mode)
	}

	cfg, err = LoadBytes([]byte(`
agents:
  provision:
    - {repo: github.com/Acme/Widget, mode: "on"}
    - {repo: acme/strict, mode: strict}
`))
	if err != nil {
		t.Fatal(err)
	}
	for repo, want := range map[string]string{
		"acme/widget":                    ProvisionOn,
		"git@github.com:acme/widget.git": ProvisionOn,
		"ACME/strict":                    ProvisionStrict,
		"acme/other":                     ProvisionOff,
		"gitlab.com/acme/widget":         ProvisionOff,
		"":                               ProvisionOff,
	} {
		if got := cfg.Agents.ProvisionMode(repo); got != want {
			t.Errorf("%q: %q, want %q", repo, got, want)
		}
	}
}

func TestCloneProvisioningIsChecked(t *testing.T) {
	for name, body := range map[string]string{
		"a mode that is not one": "- {repo: a/b, mode: maybe}",
		"no mode":                "- {repo: a/b}",
		"a pattern":              "- {repo: 'a/*', mode: strict}",
		"not a repository":       "- {repo: legato, mode: strict}",
		"the same repository":    "- {repo: a/B, mode: strict}\n    - {repo: github.com/A/b, mode: strict}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadBytes([]byte("agents:\n  provision:\n    " + body + "\n"))
			if err == nil || !strings.Contains(err.Error(), "agents.provision") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
