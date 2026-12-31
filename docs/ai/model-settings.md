## Native model settings: internals

The user guide is [Model settings](../../site/src/content/docs/agent-tools/model-settings.md) (on the site at `/legato/agent-tools/model-settings/`). This file keeps the implementation and rollout notes.

### Where it lives

- `web/src/components/ComposerModelMenu.tsx` — the model chip of the native composer and its menu: the models (with `default`, a vision mark and the context window), the effort levels, and **More session settings…**, which opens the form. `NativeAgentPanel` passes the form in as `settings`.
- `web/src/components/NativeModelSettings.tsx` — `NativeModelSettingsForm`, the form. The file also exports `NativeModelSettings`, a standalone button that opens the form in a dropdown; nothing renders it now that the form opens from the model menu.
- `web/src/lib/modelSettings.ts` — the types (`ModelSettings`, `ModelCapabilities`, `ModelSettingsState`) and the labels.
- The shared fixture is `contracts/model-settings-v1.json`.

The form reads `GET /api/agents/{task_id}/chimera/model` and writes `POST` to the same path with `{expectedModel, settings, resetSettings?}`; `/api/agents/{task_id}/chimera/models` lists models (`internal/server/server.go`). The Go proxy keeps model-specific choices such as `max` and `ultra`, forwards settings-only requests without resetting the model, and preserves Chimera's `400` and `409` responses. Only settings whose capability `status` is `supported` are drawn; the form is shown only for `schemaVersion: 1` capabilities whose `model` matches the session's. A response for another model is refused with "The model changed. Reopen its settings." Model changes, `model_settings_changed` events and reconnect snapshots replace the state from the agent (authoritative Chimera state), so a stale response cannot win.

The Claude Code bridge (`internal/engine/claudebridge/model.go`) and the Codex bridge (`internal/engine/codexbridge/model.go`) answer the same protocol with one setting, `reasoningEffort` (Codex: only when the model lists its effort levels); see [Claude Code native integration](claude-code-native.md) § Model and effort and [Codex native integration](codex-native.md).

Behaviour the tests cover: edits stay local until Apply; Cancel discards; Reset to defaults clears the current model's session overrides only after Apply; Default inherits the configured model value, then the endpoint default; Off, false and zero are explicit values, not defaults; Thinking set to Off clears and disables Reasoning effort and Thinking budget; Apply is disabled during a run or a save; a failed save keeps the draft and shows the returned error; old or unavailable capability metadata leaves the controls unavailable with an explanation.

### Vision metadata

The model selector's vision mark includes verified image support discovered by Chimera, including supported Manticore Codex aliases. The Go proxy and native state keep the additive `inputModalities` field. Image routing stays in Chimera: selected vision-capable models keep image turns, while text-only or unknown models use the configured fallback. No attachment composer or panel-side routing was added for it.

### Rollout

The feature spans three projects, released in this order:

1. Manticore's capability endpoint and Codex translation changes (and its image translation and capability metadata, before the Chimera build that reads them).
2. Chimera's settings resolver, session API and compatible adapter.
3. `"capabilitySource": "manticore"` added to the existing Manticore provider in Chimera's configuration. Existing provider credentials, URLs and headers stay; a configuration that already has it needs no change.
4. Legato's panel changes, through the normal release process.

The implementation does not edit global configuration, restart services or replace running executables. No database migration is required. Chimera's own `docs/model-settings.md` has provider examples and custom local-server declarations.

Capabilities are model-specific: Codex requires thinking; a reasoning summary can be disabled without disabling reasoning; some Kimi models have fixed sampling parameters; unknown local endpoints require an explicit profile.

### Verification

Tests cover Go serialization, settings patches, frontend controls, errors, reset and cancel, stale responses and reconnect state. Backend tests use local mocks. No browser, live-model or end-to-end tests were part of the change. The web build and the extension build stay separate from deployment.

## Launch-time model selection

Operators can choose a launch-scoped model before Turn 1 inference across web (ephemeral, task, and remote handoff) and TUI (`AgentSpawnOverlay`) launch surfaces.

### Capability & validation contract

- `internal/engine/hooks/models.go` defines `ModelCapabilities`, `LaunchModelOption`, `LaunchModelRequest`, `LaunchModelResolution`, and `ErrInvalidModel`; `internal/service/agent_models.go` aliases them onto `service.AdapterModelCapabilities` and defines `service.ModelCapabilityAdapter` and `service.ErrModelConflict`.
- Each supported AI adapter implements `ModelCapabilities(ctx, workingDir)` and `ResolveLaunchModel(ctx, req)`:
  - **`claude-code`** (`claude_models.go`): `SupportsEnumeration: false`, `AllowsCustom: true`; surfaces `~/.claude/settings.json` default model, live `adapters.claude-code.models` (`SetModelsSource`), `--model` flags from `adapters.claude-code.tiers`, cached/observed models, and built-in aliases (`sonnet`, `opus`, `haiku`) so the picker is always populated. Accepts raw IDs, aliases, and `anthropic/<id>` (stripping `anthropic/`). Rejects non-`anthropic` provider prefixes.
  - **`chimera`** (`chimera_models.go`): reads `~/.chimera/config.json` and `<workingDir>/.chimera/config.json` plus `adapters.chimera.models`, merged with live models observed from running Chimera sessions (filtered to configured providers). `ProviderQualified: true`, `AllowsCustom: true`. Preserves internal spaces verbatim (e.g. `local/My Model Name`) across validation and POSIX shell quoting inside `LaunchCommandWithSandbox` + `LEGATO_CHIMERA_SECRET_FILE`. Validates `<provider>` is configured and checks any `env:` API key on the requested provider only.
  - **`codex`** (`codex_models.go`): reads `<CODEX_HOME or ~/.codex>/config.toml` and `<workingDir>/.codex/config.toml` plus bounded/cached `codex app-server` `model/list` (4s timeout, 60s TTL cache) and `adapters.codex.models`. Strips `openai/` prefix; validates custom `<provider>/<model>` against global/trusted `[model_providers.*]`. Detects project-only providers in untrusted workspaces and rejects them with a workspace-trust error instead of falling back. Emits `-c model_provider=...`, `-c model=...` (forwarded to `codex app-server` by `codexServerArgs`), and `--model ...` on non-resume launches. On SWR cache hits, `ModelCapabilitiesFromCache` skips `codex app-server` while keeping local `config.toml` workspace-trust checks live.
  - **`pi`** (`pi_models.go`): reads only `id`/`name` from the providers in `<PI_CODING_AGENT_DIR or ~/.pi/agent>/models.json` plus `adapters.pi.models`; private provider fields are ignored and no credential command runs. `ProviderQualified: true`, `AllowsCustom: true`. Resolves a model's `name` to its canonical `id` (spaces preserved), rejects providers a readable `models.json` does not configure and models an enumerating provider does not declare, trusts exact `adapters.pi.models` entries, and refuses explicit choices when `models.json` exists but cannot be read. A missing file defers to Pi's built-in catalog. Validation happens in `planSpawn`/`ValidateLaunchModel` before any session starts, because `pi --model` warns and continues on unknown models.
  - **`antigravity`** (`antigravity_models.go` + `internal/engine/acpbridge/bridge.go`): parses bounded/cached `agy models` (`<id>\t<label>`, 8s timeout, 60s TTL cache) plus `adapters.antigravity.models`. Strips `google/` prefix and validates against enumerated models when available (degrading to `AllowsCustom: true` with an explanatory note if `agy models` fails). `acpbridge.Bridge.choose` strips `ModelProvider+"/"` and fails `Start()` closed before `b.prompt()` if `setModel` fails, so Turn 1 never falls back to the default model.
  - **`shell`**: `SupportsSelection: false`; rejected with `ErrInvalidModel` if a model is sent.

### Stale-while-revalidate (SWR) model cache

- SQLite table `adapter_model_cache` (migration `20261231T045722_adapter_model_cache.sql`, `internal/engine/store/model_cache.go`) persists per-adapter (and workspace-scoped for Codex/Chimera) launch model lists with `updated_at` (5-minute fresh TTL).
- On `GET /api/adapters`, fresh cache hits return immediately without probing live CLIs; stale entries return cached options immediately with `stale: true, refreshing: true` and trigger a deduplicated background revalidation (`triggerModelRevalidate`). `?refresh=1` forces synchronous revalidation.
- Cold/unenumerated adapters are also enriched from recent distinct models in `usage_events` (`ListObservedModelsByTool`) and passively updated whenever `GET /api/agents/{task_id}/chimera/models` returns live models from any running session (`RecordObservedAdapterModels`).

### Precedence & conflict rules

- **Omitted model** leaves adapter defaults, usage-profile tiers, and resume behavior unchanged. One deliberate edge: Antigravity's fail-closed `choose` also covers a model injected by a tier's `launch_args` (`--model X` in `adapters.antigravity.tiers`), not only an explicit launch model. At merge-base an unofferable tier model produced a notice and the session ran on the default model; now `Bridge.Start` fails and the session never opens — the same silent-wrong-model fallback this change exists to remove. Claude Code, Codex and Chimera tiers already failed at their own CLIs.
- **Explicit model** suppresses usage-profile `Tier` in `followProfile` (`internal/service/agent_spawn.go`) and strips `--model`/`-m` from adapter base `launch_args` before emitting `--model <canonical>`.
- **A model chosen on Default pins the agent** to the default adapter of `GET /api/adapters` (`NewWorkDefaults` with no repository — the web's `effectiveAdapter`, the TUI's `defaultAdapter`), so the launch always runs on the adapter whose model list was shown. With a repository-scoped usage profile, "Default + model" can therefore start a different agent than "Default" alone would for that task; the model itself is always honored, and validation still fails closed at spawn.
- **Conflicts rejected before spawn** (zero tmux sessions, executions, or ephemeral tasks created):
  - `model` + explicit `tier` → `ErrModelConflict` (`409`).
  - `model` + `session_policy: "resume"` (interactive/board/TUI/ephemeral launches) → `ErrModelConflict` (`409`).
  - `model` + `--model`/`-m` in per-spawn `opt.LaunchArgs` → `ErrModelConflict` (`409`).
  - `model` sent to an already-running task agent (`POST /api/tasks/{id}/agent`) → `409 Conflict`.
  - Unknown JSON fields on `POST /api/agents/spawn` and `POST /api/tasks/{id}/agent` → `400 Bad Request` (`DisallowUnknownFields`).

### API, remote handoffs & surfaces

- `GET /api/adapters` (optional `?working_dir=...`) returns `models: Record<string, AdapterModelCapabilities>`.
- `POST /api/agents/spawn` and `POST /api/tasks/{id}/agent` accept `"model"` and run synchronous `ValidateLaunchModel` before asynchronous clone spawns.
- Remote handoffs: `HandoffFeatureModel` (`"model"`), `HandoffAdvertAgent.Models`, `handoffs.agent_model` column (migration `20261231T043537_handoff_agent_model.sql`), worker-side validation and tier suppression in `HandoffWorkerService.Accept`, and `ErrWorkerTooOld` refusal for workers lacking the feature.
- Web UI: `web/src/components/spawn/ModelField.tsx` in `SpawnAgentDialog` (task + ephemeral) and `HandOffModal`. Switching agent/worker clears stale choices; choosing a model on Default pins `agent_kind` to `effectiveAdapter` and overrides any macro `tier`.
- TUI: `internal/tui/overlay/agent_spawn.go` (`spawnFocusModel` cycling + custom input with spaces, async loaded via `App.spawnModels`); `AgentSessionOverlay` clears `Model` on Resume and preserves it on New.
