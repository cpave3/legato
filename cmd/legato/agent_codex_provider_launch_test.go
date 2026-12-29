package main

import (
	"reflect"
	"slices"
	"testing"
)

// replaceProviderStart swaps the launcher's provider-adapter start for the
// duration of a test.
func replaceProviderStart(t *testing.T, start func(self, taskID string) (string, error)) {
	t.Helper()
	previous := startCodexProviderAdapter
	startCodexProviderAdapter = start
	t.Cleanup(func() { startCodexProviderAdapter = previous })
}

func TestConfiguredProvidersArePointedAtTheAdapter(t *testing.T) {
	t.Parallel()
	var gotSelf, gotTask string
	replaceProviderStart(t, func(self, taskID string) (string, error) {
		gotSelf, gotTask = self, taskID
		return "http://127.0.0.1:45678", nil
	})
	getenv := func(key string) string {
		if key == codexProviderEnvVar {
			return `{"lmstudio":"http://127.0.0.1:1234/v1","remote":"https://models.example"}`
		}
		return ""
	}

	overrides := launchCodexProvider(getenv, "/usr/bin/legato", "task-9")
	if gotSelf != "/usr/bin/legato" || gotTask != "task-9" {
		t.Fatalf("the adapter was started for %q / %q", gotSelf, gotTask)
	}
	want := []string{
		"-c", `model_providers.lmstudio.base_url="http://127.0.0.1:45678/lmstudio/v1"`,
		"-c", `model_providers.remote.base_url="http://127.0.0.1:45678/remote"`,
	}
	if !reflect.DeepEqual(overrides, want) {
		t.Fatalf("overrides = %q\nwant           %q", overrides, want)
	}

	// The overrides come after every other argument, so they win over the
	// person's own launch args and tiers for the same key — and both the
	// terminal and the app server carry them.
	args := codexSessionArgs([]string{
		"--model", "qwen4-35b-a3b",
		"-c", `model_providers.lmstudio.base_url="http://elsewhere.example/v1"`,
	})
	args = append(args, overrides...)
	terminal, _ := codexTerminalArgs(args)
	if !slices.Equal(terminal[len(terminal)-len(want):], want) {
		t.Fatalf("the terminal arguments do not end with the overrides: %q", terminal)
	}
	server := codexServerArgs(args)
	if !slices.Equal(server[len(server)-len(want):], want) {
		t.Fatalf("the app server arguments do not end with the overrides: %q", server)
	}
	if slices.Index(server, `model_providers.lmstudio.base_url="http://elsewhere.example/v1"`) >
		slices.Index(server, `model_providers.lmstudio.base_url="http://127.0.0.1:45678/lmstudio/v1"`) {
		t.Fatalf("the person's own base_url wins over the adapter's: %q", server)
	}

	// A resume keeps them: base_url is not a permission choice.
	resume := append([]string{"resume", "saved-thread"}, args...)
	if terminal, left := codexTerminalArgs(resume); len(left) != 0 || !slices.Contains(terminal, `model_providers.lmstudio.base_url="http://127.0.0.1:45678/lmstudio/v1"`) {
		t.Fatalf("a resume lost the adapter's base_url: %q (left %q)", terminal, left)
	}
}

func TestASessionWithoutProvidersStartsNoAdapterAndChangesNoArguments(t *testing.T) {
	t.Parallel()
	replaceProviderStart(t, func(self, taskID string) (string, error) {
		t.Error("the provider adapter was started for a session with no providers")
		return "", nil
	})
	overrides := launchCodexProvider(func(string) string { return "" }, "/usr/bin/legato", "task-9")
	if overrides != nil {
		t.Fatalf("overrides = %q", overrides)
	}
	// A broken map warns on stderr but still changes no arguments.
	overrides = launchCodexProvider(func(string) string { return "not json" }, "/usr/bin/legato", "task-9")
	if overrides != nil {
		t.Fatalf("a broken map produced overrides: %q", overrides)
	}
}

func TestAFailedAdapterLeavesTheSessionAsItWas(t *testing.T) {
	t.Parallel()
	replaceProviderStart(t, func(self, taskID string) (string, error) {
		return "", &adapterStartError{}
	})
	overrides := launchCodexProvider(func(string) string {
		return `{"lmstudio":"http://127.0.0.1:1234/v1"}`
	}, "/usr/bin/legato", "task-9")
	if overrides != nil {
		t.Fatalf("a failed adapter produced overrides: %q", overrides)
	}
}

type adapterStartError struct{}

func (adapterStartError) Error() string { return "bind failed" }

func TestProviderOverridesCarryTheUpstreamsOwnPath(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		upstream string
		want     string
	}{
		{"http://127.0.0.1:1234/v1", "http://127.0.0.1:1/lmstudio/v1"},
		{"http://127.0.0.1:1234", "http://127.0.0.1:1/lmstudio"},
		{"http://127.0.0.1:1234/", "http://127.0.0.1:1/lmstudio"},
		{"https://models.example/api/v2", "http://127.0.0.1:1/lmstudio/api/v2"},
	} {
		overrides := codexProviderOverrideArgs("http://127.0.0.1:1", map[string]string{"lmstudio": test.upstream})
		if len(overrides) != 2 || overrides[0] != "-c" {
			t.Fatalf("upstream %s: overrides = %q", test.upstream, overrides)
		}
		if overrides[1] != `model_providers.lmstudio.base_url="`+test.want+`"` {
			t.Fatalf("upstream %s: override = %s, want base_url %q", test.upstream, overrides[1], test.want)
		}
	}
}
