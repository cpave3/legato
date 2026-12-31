---
title: Model settings
description: Thinking, reasoning effort and generation controls for a native agent.
sidebar:
  order: 40
---

Model settings let you change how the model of one agent session thinks and writes, such as its reasoning effort, from the web UI while you talk to it. A change applies to that session only: it does not change your configuration or other agents.

The controls are in the native agent panel, the conversation view of an agent that Legato drives directly (see [Agents](/legato/using/agents/)). A terminal session does not have them.

## Choosing a model at launch

You can choose a model before an agent starts so the very first prompt runs on that model instead of the tool's default:

- **Web UI**: open **Spawn agent** (standalone), **Open agent** (on a card), or **Hand off** (for paired workers that support the `model` feature) and open the searchable **Model** picker. Use **Refresh** to force a fresh probe of the model list; adapters that allow custom IDs also let you select an unlisted ID from the picker's search field.
- **TUI**: press `a` on a card or `s` in the agents view, press `tab` to move to **model**, cycle offered choices with `h`/`l` (or arrows), or pick **custom** when the tool allows custom IDs.
- **API**: pass `"model"` in `POST /api/agents/spawn`, `POST /api/tasks/{id}/agent`, or `POST /api/tasks/{id}/handoff`. `GET /api/adapters` serves cached launch model lists (stale-while-revalidate) and accepts `?refresh=1` to revalidate synchronously.

Legato keeps a persistent stale-while-revalidate model cache populated from live tool probes (`agy models`, `codex app-server`), tool configuration files, observed live sessions, and recent usage history — so the picker opens immediately with real choices even when a tool cannot be queried live, and refreshes stale lists in the background.

Leaving **Model** empty keeps the existing adapter default, usage-profile tier, and resume behavior. A chosen model applies only to that launch and never edits global tool configuration. Switching the agent tool clears any previous model choice. Resuming a saved conversation keeps its saved model; start a new session to launch with a different model, or switch models inside the live session after resuming.

If a chosen model is unavailable, conflicts with a tier or a running session, or names a provider that cannot be used before launch, Legato refuses the start with an error instead of falling back to another model.

### Adapter support and limits

| Agent tool | Launch model choices | Limits and notes |
| --- | --- | --- |
| [Claude Code](/legato/agent-tools/claude-code/) | Configured `adapters.claude-code.models`, `~/.claude/settings.json` default, tier models, cached/observed session models, and built-in aliases (`sonnet`, `opus`, `haiku`), plus custom IDs from the picker | Claude Code does not enumerate models via CLI ahead of launch; Legato caches models observed from live sessions and usage history. `anthropic/<id>` is accepted and normalized; other provider prefixes are rejected. |
| [Chimera](/legato/agent-tools/chimera/) | Models from `~/.chimera/config.json` (and project `.chimera/config.json`) plus `adapters.chimera.models`, and custom `<provider>/<model>` | Must be provider-qualified (`<provider>/<model>`), including model names with spaces. The provider must exist in Chimera's config (and any `env:` API key for that provider must be set). |
| [Codex](/legato/agent-tools/codex/) | Live `codex app-server` model list, `~/.codex/config.toml` default, `adapters.codex.models`, and `<provider>/<model>` | `openai/<id>` is normalized. Project-only providers in `<dir>/.codex/config.toml` are ignored by Codex until `<dir>` is trusted in `~/.codex/config.toml`; Legato refuses those providers before launch with instructions to trust the workspace first. |
| [Antigravity](/legato/agent-tools/antigravity/) | Live `agy models` list plus `adapters.antigravity.models` | `google/<id>` is normalized. When `agy models` succeeds, only offered models are accepted; if the agent rejects the model while opening the session — including a model injected by a tier's `launch_args` — Legato aborts before sending the first prompt instead of falling back to the default model. |
| Shell | Not supported | Plain shell sessions do not use a model; passing one is refused. |

## Opening the settings

1. In the native agent panel, click the model chip in the message box. It shows the model, its context window and the effort in force.
2. The menu lists the models you can switch to and, when the model takes one, the effort levels. Click a level to change the effort at once.
3. Click **More session settings…** to open **Model settings**.

The form names the model and the model it resolved to. Only the settings that this model supports appear:

- **Thinking** and **Reasoning effort** come first.
- **Advanced** holds the rest the model supports: **Thinking budget**, **Reasoning summary**, **Verbosity**, **Service tier**, **Output limit**, **Temperature**, **Top-p** and **Parallel tool calls**.

Setting **Thinking** to Off also turns off **Reasoning effort** and **Thinking budget**.

## Applying a change

- Your edits stay in the form until you click **Apply**. They then apply to this session.
- **Cancel**, or Escape, closes the form and discards your edits.
- **Reset to defaults** clears every setting you made for this model in this session. It takes effect when you click **Apply**.
- You cannot apply settings while the agent is working on a turn. The form says so; wait for the turn to finish.
- When a save fails, the form keeps your edits and shows the error.

**Default** means that you set nothing: the session uses the value from the model's configuration, else the model provider's own default. The form shows that value beside **Default** when it is known. Off, false and zero are values of their own, not the default.

When the agent changes model while the form is open, the form asks you to reopen it, so that you never apply one model's settings to another.

## Which agents have which settings

| Agent tool | Settings |
| --- | --- |
| [Chimera](/legato/agent-tools/chimera/) | Every setting that Chimera reports the model supports |
| [Claude Code](/legato/agent-tools/claude-code/) with Legato's native bridge | **Reasoning effort** |
| [Codex](/legato/agent-tools/codex/) with Legato's native bridge | **Reasoning effort**, when the model lists its effort levels |

For Chimera, the settings come from Chimera itself, so they need:

- a Chimera release that has the session settings API;
- a source of capability information for the model in Chimera's configuration. For models served through Manticore, add `"capabilitySource": "manticore"` to the Manticore provider, with a Manticore release that reports model capabilities. For other servers, such as an unknown local endpoint, declare a model profile in Chimera.

Without them, the form says that settings information is unavailable for this model. Chimera's own `docs/model-settings.md` has provider examples and local-server declarations.

What a model supports differs from model to model. For example, Codex models require thinking, a reasoning summary can be turned off without turning off reasoning, and some Kimi models have fixed sampling settings. When a setting in force is one the current model does not support, the form names it and says why.

## Models that read images

In the model menu, an eye icon marks a model that Chimera has found can read images. When you send an image to a model without the mark, Chimera routes the turn to the fallback model in its configuration. Legato itself does not route images.

Internals (the API, the code, the rollout across Manticore, Chimera and Legato) are in [docs/ai/model-settings.md](https://github.com/cpave3/legato/blob/main/docs/ai/model-settings.md) on GitHub.
