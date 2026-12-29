package main

import "testing"

func TestTheProviderMapComesFromTheSessionEnvironment(t *testing.T) {
	t.Parallel()
	// What CodexAdapter.EnvVars writes for a configured session.
	providers, reason := codexProvidersFromEnv(`{"lmstudio":"http://127.0.0.1:1234/v1","other":"https://models.example/v1"}`)
	if reason != "" {
		t.Fatalf("a good map was refused: %s", reason)
	}
	if providers["lmstudio"] != "http://127.0.0.1:1234/v1" || providers["other"] != "https://models.example/v1" {
		t.Fatalf("providers = %#v", providers)
	}

	// No variable at all, or an empty map: a session with no providers, and
	// nothing to say about it.
	for name, raw := range map[string]string{"unset": "", "empty object": "{}"} {
		providers, reason = codexProvidersFromEnv(raw)
		if reason != "" || providers != nil {
			t.Fatalf("%s: providers = %#v, reason = %q", name, providers, reason)
		}
	}

	// A broken map says why, so the launcher can warn instead of failing the
	// session over it.
	for name, raw := range map[string]string{
		"not JSON":      "oops",
		"not an object": `["lmstudio"]`,
		"a flat value":  `"lmstudio"`,
	} {
		providers, reason = codexProvidersFromEnv(raw)
		if providers != nil || reason == "" {
			t.Fatalf("%s: providers = %#v, reason = %q", name, providers, reason)
		}
	}
}
