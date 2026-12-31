package hooks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const piModelsJSON = `{
  "providers": {
    "citron": {
      "baseUrl": "http://127.0.0.1:8080/v1",
      "api": "openai-completions",
      "apiKey": "citron",
      "models": [
        { "id": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "name": "Glimmer" },
        { "id": "ternary-bonsai" }
      ]
    },
    "ollama": {
      "baseUrl": "http://localhost:11434/v1",
      "api": "openai-completions",
      "apiKey": "ollama",
      "models": [ { "id": "qwen2.5-coder:7b" } ]
    }
  }
}`

func piAdapterWithHome(t *testing.T, home string) *PiAdapter {
	t.Helper()
	a := NewPiAdapter("legato", "pi")
	a.SetModelsFileReader(os.ReadFile, func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	return a
}

func writePiModels(t *testing.T, home, body string) {
	t.Helper()
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPiModelCapabilitiesEnumeratesModelsJSONAndConfigured(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writePiModels(t, home, piModelsJSON)

	a := piAdapterWithHome(t, home)
	a.SetModelsSource(func() []string { return []string{"citron/extra-model", "ollama/qwen2.5-coder:7b"} })

	caps := a.ModelCapabilities(context.Background(), "")
	if caps.Adapter != "pi" || !caps.SupportsSelection || !caps.SupportsEnumeration || !caps.AllowsCustom || !caps.ProviderQualified {
		t.Fatalf("capabilities = %+v, want selection, enumeration, custom, provider-qualified", caps)
	}
	if !slices.Equal(caps.Providers, []string{"citron", "ollama"}) {
		t.Fatalf("providers = %v, want [citron ollama]", caps.Providers)
	}
	var ids []string
	for _, m := range caps.Models {
		ids = append(ids, m.ID)
	}
	// models.json first (providers sorted), then the configured model that
	// is not already there; the configured ollama entry dedupes onto the
	// models.json one.
	want := []string{
		"citron/Muse Glimmer 1.5 30B INT4 (Q4_K)",
		"citron/ternary-bonsai",
		"ollama/qwen2.5-coder:7b",
		"citron/extra-model",
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("models = %v, want %v", ids, want)
	}
	if caps.Models[0].Label != "Glimmer" || caps.Models[0].Provider != "citron" || caps.Models[0].Source != "models.json" {
		t.Fatalf("first model = %+v, want label Glimmer, provider citron, source models.json", caps.Models[0])
	}
	if caps.Models[3].Source != "adapter_config" {
		t.Fatalf("configured model source = %q, want adapter_config", caps.Models[3].Source)
	}
}

func TestPiModelCapabilitiesWithoutModelsJSONStillSelects(t *testing.T) {
	t.Parallel()
	a := piAdapterWithHome(t, t.TempDir())

	caps := a.ModelCapabilities(context.Background(), "")
	if !caps.SupportsSelection || caps.SupportsEnumeration || len(caps.Models) != 0 || !caps.AllowsCustom || !caps.ProviderQualified {
		t.Fatalf("capabilities = %+v, want selection without enumeration, custom, provider-qualified", caps)
	}
	if !strings.Contains(caps.Note, "<provider>/<model>") {
		t.Fatalf("note = %q, want provider-qualified guidance", caps.Note)
	}
}

func TestPiResolveLaunchModelAcceptsConfiguredProvidersAndCustomIDs(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writePiModels(t, home, piModelsJSON)
	a := piAdapterWithHome(t, home)

	res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)"})
	if err != nil {
		t.Fatalf("ResolveLaunchModel: %v", err)
	}
	if res.CanonicalModel != "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)" {
		t.Fatalf("canonical = %q, want the model as given (spaces preserved)", res.CanonicalModel)
	}
	// A model Pi has never seen on a configured provider is a custom model,
	// not a rejection: Pi itself accepts any ID its provider can serve.
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "ollama/not-yet-pulled:13b"}); err != nil {
		t.Fatalf("custom model on configured provider: %v", err)
	}
}

func TestPiResolveLaunchModelRejectsUnknownProvidersAndBareNames(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writePiModels(t, home, piModelsJSON)
	a := piAdapterWithHome(t, home)

	for _, model := range []string{"unknown-provider/whatever", "bare-model", "/no-provider", "citron/", ""} {
		_, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: model})
		if !errors.Is(err, ErrInvalidModel) {
			t.Fatalf("model %q: err = %v, want ErrInvalidModel", model, err)
		}
	}
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "unknown-provider/whatever"}); err == nil || !strings.Contains(err.Error(), "available providers: citron, ollama") {
		t.Fatalf("unknown provider error = %v, want the available providers listed", err)
	}
}

func TestPiResolveLaunchModelWithoutModelsJSONAcceptsAnyQualifiedName(t *testing.T) {
	t.Parallel()
	a := piAdapterWithHome(t, t.TempDir())

	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "anthropic/claude-opus-4-7"}); err != nil {
		t.Fatalf("built-in provider without models.json: %v", err)
	}
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "claude-opus-4-7"}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("bare name: err = %v, want ErrInvalidModel", err)
	}
}

func TestPiResolveLaunchModelRejectsInvalidModelsJSON(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writePiModels(t, home, `{not json`)
	a := piAdapterWithHome(t, home)

	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "citron/whatever"}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("err = %v, want ErrInvalidModel for unparseable models.json", err)
	}
}

func TestPiAgentDirHonoursPI_CODING_AGENT_DIR(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	agentDir := filepath.Join(home, "custom-agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(piModelsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	a := NewPiAdapter("legato", "pi")
	a.SetModelsFileReader(os.ReadFile, func(string) string { return "" })
	caps := a.ModelCapabilities(context.Background(), "")
	if len(caps.Models) != 0 {
		t.Fatalf("without PI_CODING_AGENT_DIR or HOME the file must not be found, got %v", caps.Models)
	}

	// The request environment overrides both the process env and HOME.
	a.SetModelsFileReader(os.ReadFile, func(key string) string { return "" })
	res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{
		Model: "citron/ternary-bonsai", Env: map[string]string{"PI_CODING_AGENT_DIR": agentDir},
	})
	if err != nil {
		t.Fatalf("ResolveLaunchModel with PI_CODING_AGENT_DIR: %v", err)
	}
	if res.CanonicalModel != "citron/ternary-bonsai" {
		t.Fatalf("canonical = %q", res.CanonicalModel)
	}
}
