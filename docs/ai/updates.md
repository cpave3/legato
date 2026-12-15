# Releases and updates

A Legato built from a GitHub release keeps itself on the newest stable release. A Legato built from source says it is `dev` and never updates itself: that is how a developer's checkout and a worker that runs releases live side by side.

## The version

`internal/engine/version` holds the version a release build stamps in (`-X github.com/cpave3/legato/internal/engine/version.stamped=vX.Y.Z`); without it the version is `dev`. `version.IsRelease` is true for a stable `vX.Y.Z` only, `version.Newer` compares two. `version.Commit` is the commit the Go toolchain stamped into the build (`vcs.revision` from `runtime/debug.ReadBuildInfo`, cut to 12 characters, `-dirty` for a modified tree; empty for a build without version control), so two `dev` builds can be told apart without any `-ldflags`. `GET /api/meta` gives it as `commit`, and a worker's handoff advert carries both: Settings › Connections › Workers shows `Legato <version> (<commit>)` for each worker and marks one whose release is older than this main's (`Worker.older`, `version.Newer`; never for `dev`). The version is in `legato version` (`--json`: `{version, release}`; it reads no configuration), `GET /health`, `GET /api/meta`, the MCP server's handshake and the 1Password integration's name.

## Making a release

`.github/workflows/release.yml`, run by hand on `main`:

```bash
gh workflow run release -f bump=patch    # or minor, major
```

1. `scripts/next-version.sh <bump>`: the newest stable tag (`vX.Y.Z`, compared as numbers; prereleases and other tags left out), bumped. The first release is `v0.0.1` (patch) or `v0.1.0` (minor).
2. `go vet ./...` and `go test -short ./...`.
3. `task release:dist VERSION=vX.Y.Z`: the web UI once, then `task build:release` for `linux/amd64`, `linux/arm64` and `darwin/arm64` into `dist/legato-<os>-<arch>` (`CGO_ENABLED=0`, `-trimpath -s -w`), and `dist/SHA256SUMS`. No Mac is needed: Legato builds without C, and Go's linker signs a `darwin/arm64` binary ad hoc, which Apple Silicon requires. The binaries are not notarized.
4. The Linux amd64 binary must say it is the version it was built as.
5. Build provenance (`actions/attest-build-provenance`) for each binary, then `gh release create vX.Y.Z` with the binaries and `SHA256SUMS`, its notes generated from the commits. The tag is the version: nothing is committed back to `main`.

The asset names have no version in them, so `https://github.com/cpave3/legato/releases/latest/download/legato-linux-amd64` is always the newest.

## The updater

`service.UpdateService`, wired in `cmd/legato/update_runtime.go` for `legato serve` and for the TUI's web server.

- **Mode**, the setting `updates.mode` (the `settings` table, or pinned by `config.yaml`; see [Settings](settings.md)): `auto`, `ask` (the default) or `off`. `PUT /api/settings/updates {mode}`, Settings › System › Updates.
- **Checks**: a minute after start, then every 6 hours, and at once when the mode changes; never in `off`. `selfupdate.Client.Latest` reads GitHub's latest release of `cpave3/legato`, which is never a draft or a prerelease, without a token (60 requests an hour).
- **ask**: the web UI's bar along the top says the release is out (`UpdateNotice`; "Later" hides it in that browser until the next release), and Attention has an item (`updates` producer, `update_available`) with **Update and restart**. Either calls `POST /api/updates/apply`.
- **auto**: installs once no agent is in the middle of a turn (`AgentsMidTurn`: an agent `working`, or `background` with work that will wake it; one `waiting` for the person is not) and no review pass is being posted to GitHub (`ReviewPassMidPost`: a loop still `reviewing` whose current pass is `submitted`, including a post a rate limit left for the next tick; a stuck or ended loop's is not), asking every 30 seconds (`service.UpdateBusy`, the runtime's `UpdateOptions.Busy`), and after 3 hours installs whatever the agents are doing.
- **Installing** (`selfupdate.Client.Install`): the binary for this OS and CPU is downloaded beside the running one (links followed, so `~/.local/bin/legato` pointing at a file elsewhere works), checked against `SHA256SUMS`, made executable and run (`<new> version --json` must say the release's version), then the running binary is kept as `<binary>.prev` and the new one renamed over it. Any failure leaves the running binary as it was, and the state `failed` with the reason; Attention offers **Try again**.
- **Restarting** (`processRestarter`):
  - under the hot-reload supervisor, which restarts its child when the binary changes, nothing more is done;
  - as the main process of a systemd service (`SYSTEMD_EXEC_PID` is Legato's own PID; a shell in a terminal that runs as a service inherits another), `legato serve` shuts down as on SIGTERM a second later and exits with status 75, which `Restart=on-failure` (and `RestartForceExitStatus=75`) starts again. `KillMode=process` keeps tmux and every agent running; Legato finds them again when it starts;
  - otherwise (the TUI, `legato serve` by hand, or `legato serve` as a macOS launchd agent, which has no `SYSTEMD_EXEC_PID`) the update is `installed` and waits: the bar says to restart Legato. Under launchd, **Restart Legato** or `legato restart` re-executes in place, so launchd sees the same process; the plist is in `site/src/content/docs/running/web-server.md` § macOS.
- **API**: `GET /api/updates` (`service.UpdateStatus`: `version`, `release`, `mode`, `state`, `available`, `latest`, `latest_url`, `checked_at`, `error`; `503` without an updater), `POST /api/updates/check` (`502` with GitHub's refusal), `POST /api/updates/apply` (`202`, then the update goes on in the background; `409` with nothing newer or for a build from source). `GET /api/settings` carries the same status as `updates` (absent without an updater), so the web UI's bar costs no request of its own. `EventUpdateChanged` becomes the `update_changed` WebSocket message, which refetches the settings.
- **States**: `unchecked`, `up_to_date`, `available`, `waiting` (for the agents), `installing`, `restarting`, `installed` (waits for a restart), `failed`.
- **Tools kept current: `st`, `chimera`, Claude Code and `ob` (below).** `UpdateOptions.Tools` holds a `ToolUpdater` for Staccato's `st` and Chimera (`service.NewSTUpdater`, `service.NewChimeraUpdater`, `update_tools.go`). At each check (and on `POST /api/updates/check`) it finds each tool on Legato's `PATH` (links followed), asks `<tool> version --json`, and for a release build `<tool> update --check --json`; the tool downloads and verifies its own release, Legato only runs it, each command for at most 2 minutes. A `dev` or `go install` build, or an `st` without `version`, is `unmanaged` and never changed; none on the `PATH` is `missing`; Legato installs none. It follows the mode, except that `auto` installs at once, without waiting for agents: the tool's update command renames its file into place, so a run under way is not disturbed. `ask` offers it in Settings › System › Updates (**Update st to …** or **Update chimera to …**) and in Attention (`tool-update:st`, `update_available`), and `POST /api/updates/tools/{name}/apply` installs it (`202`; `409` for a tool not looked after or with nothing newer). A failure is the tool's own `failed` with its last line of output, and does not touch Legato's state. `UpdateStatus.tools` carries `{name, path, managed, version, latest, available, state, error, checked_at}`, `state` also `missing` or `unmanaged`. A Legato built from source still runs the loop for its tools, and checks nothing of its own.

### Claude Code

`ClaudeCodeTool` (`internal/service/update_claude.go`) is the third `ManagedTool`; `st` and `chimera` stay `ToolUpdater`s behind the same interface (`ManagedTool`: `Name`, `Status`, `Check`, `Apply`, `setOnChange`; `RollbackTool` adds `Rollback`, found by type assertion in `UpdateService.RollbackTool`). It is named `claude`, so its Attention key is `tool-update:claude` and its routes `/api/updates/tools/claude/{apply,rollback}`.

- **State is files**, in `<data_dir>/tools/claude` (`service.ClaudeToolFolder`, `claudecode.Folder`): `versions/<v>`, a link `claude` → `versions/<v>` (renamed into place), `last-good` and `held` (a version each), and `lock` (a flock held by `Apply` and `Rollback`). Every process (TUI, serve, `legato tools`) reads the same state, with no migration. The link **must be named `claude`**: an agent is found by its pane's foreground process name (`agentForeground`), which is the name of the file executed, so launching `versions/<v>` directly would make every agent "not the agent".
- **Never the operator's install.** Legato does not run `claude install` or install.sh, both of which repoint `~/.local/bin/claude`. `claudecode.Releases` reads the channel (`<base>/stable` or `/latest`, a version or an error), then `<base>/<v>/manifest.json` and `<base>/<v>/<platform>/claude`, the files install.sh reads, checking SHA-256 and size before renaming into `versions/` (`Platform`: linux/darwin, x64/arm64, `-musl`). Base `https://downloads.claude.ai/claude-code-releases`.
- **Adoption.** With no link, `Check` takes the version the `claude` on `PATH` resolves to when it lies in a `versions/<v>` folder (`claudecode.InstalledVersion`), hard-linked or copied in (`Folder.Adopt`), and points the link at it: no download. An npm install, or none, is `missing`.
- **Check**: `Version` is the link's target; a target gone from disk is `failed` (`Apply` fetches it again, and the API accepts apply on a failed tool). `Latest` is the channel's version (`updates.claude.channel`, read live; `stable` by default); `Available` when it is newer (`claudecode.Newer`) and not `held`. `CanRollback` when `last-good` differs from the current version. `Detail` says what updating does, which Attention shows instead of "runs … update".
- **Apply** (under the lock, after a fresh check): fetch the new version if absent, `last-good` ← current, link ← new, clear `held`. **Rollback**: `ErrNoLastGood` without one; fetch it if absent, `held` ← current, link ← last good; `last-good` is left as it is, so `CanRollback` is then false. A failure leaves the link and the marks alone. A version becomes last known good only by being replaced by an update (the Reeve's choice); a later "mark good" action would be one more `RollbackTool`-style method.
- **Launch.** `ClaudeLaunchCommand(folder, override)`: `updates.claude.command` when set (unmanaged; `Detail` says so, and `Apply`/`Rollback` are `ErrToolNotManaged`), else the link while its version is on disk, else `claude` from `PATH`. `ClaudeCodeAdapter.SetCommand` asks it at each launch (`claudeLaunch` in `cmd/legato/claude_tool_runtime.go`), so an update or rollback reaches the next agent without a restart, for every Claude account (the command does not depend on `CLAUDE_CONFIG_DIR`); a managed launch also sets `DISABLE_AUTOUPDATER=1`. The doctor, the sandbox's tool mounts and the handoff advert use the same command.
- **Other processes.** `legato tools update|rollback` broadcasts IPC `tools_changed`; each process publishes `EventToolsChanged`, and `UpdateService.Run` checks its tools again.

### Chimera and its own background updater

Chimera uses the same `version --json` (`{version, release, modApi}`) and `update --check --json` (`{current, latest, available, url}`) contract as `st`; `chimera update --json` adds `updated` when installing. Legato only probes the version and checks for releases, then runs `chimera update` on an explicit apply or in `auto` mode. It does not start a Chimera session, alter Chimera's configuration, or restart running agents. A checkout reports `release: false`: Legato shows `unmanaged` and never invokes its update command (which would refuse with “was built from a checkout … so chimera update leaves it alone”). Missing tools are shown in Settings too, without an install action. Attention uses `tool-update:chimera`.

Chimera's TUI and `chimera serve` also have their own background updater: a minute after start, then every six hours, for releases outside CI, controlled by Chimera's own `updates.mode`. Those settings are independent of Legato's. Its `ask` only reports, `auto` installs, and `off` disables its background checks; `chimera update` still works. Set Chimera's `updates.mode: off` if Legato should be the sole update manager; Legato does not disable it for you. With both enabled they may both check or install (there is no shared scheduler or install lock). Each install downloads to a unique temporary file and renames it into place; an already-current CLI install is a no-op. A running Chimera keeps its old binary until its next start, and Legato picks up externally installed versions on its next check.

### ob (Obsidian Headless)

`ObsidianHeadless` (`internal/service/update_ob.go`, LEG-850) is the fourth `ManagedTool`, named `ob`: npm's `obsidian-headless`, the command Legato runs for Obsidian Sync ([Knowledge base](knowledge.md) § Legato runs Obsidian Sync). Legato never bundles it, and never installs or moves it unless the operator asks.

- **The tested version.** `ObsidianHeadlessTested` (`0.0.14`), which a Legato release moves forward; `ObInstallCommand` is `npm install -g obsidian-headless@0.0.14`. It needs Node 22 or newer.
- **Check.** `ob` has no `version --json` and no update check, so npm says what is installed: `npm ls -g obsidian-headless --json --depth=0` (`dependencies["obsidian-headless"].version`; npm exits 1 when the package is missing and still prints JSON, which is used). The states: no `ob` on Legato's `PATH` is `missing`; no `npm` is `unmanaged` ("npm not found"); an `ob` npm does not list is `unmanaged` ("not installed with npm, so Legato leaves it alone"); an `ob` on the `PATH` other than `$(npm prefix -g)/bin/ob` (links resolved on both) is `unmanaged`, naming both paths, so Apply never installs one `ob` while Legato runs another; npm output that does not parse is `failed` with npm's error; the tested version is `up_to_date`; any other is `available`, older **or newer**, with `ActionLabel` "Move ob to 0.0.14" and `Detail` "installed `<v>` is older (newer) than the tested 0.0.14" (versions compared as three numbers; one that does not parse "differs from"). `Latest` is always the tested version.
- **Apply** checks again, refuses an `ob` it does not manage (`ErrToolNotManaged`) or one on the tested version (`ErrNoUpdate`), refuses a Node older than 22 ("obsidian-headless needs Node 22 or newer (found `<v>`)"; the `node` beside the `npm` found, else the one on the `PATH`), then runs exactly `npm install -g obsidian-headless@0.0.14` (at most 5 minutes) and checks again. A newer `ob` is moved down.
- **Consent.** `ConsentTool` (`RequiresConsent() bool`, `update_tools.go`): `keepToolsCurrent` checks such a tool but never applies it, even in `auto` mode (`npm ls` and `npm prefix` run; `npm install` never). Only `POST /api/updates/tools/ob/apply` (Settings › Updates, Attention's item, the Reeve with the operator's approval, class risky) and `legato tools update ob` move it. `UpdateStatus.tools[].requires_consent` says so.
- **Quiet.** `ToolStatus.Quiet` is `!knowledge.obsidian.run_sync`, read live through `SettingsService.Effective` at each `Status` (`newObTool` in `cmd/legato/knowledge_runtime.go`). `toolUpdateItems` skips a quiet tool, so an operator's own `ob` is never nagged about while Legato does not run Obsidian Sync. In `auto` mode `toolUpdateItems` also lists consent tools that are not quiet (the others auto installs), so the operator learns that `ob` is off its tested version.
- **ActionLabel.** `ToolStatus.ActionLabel`, when set, is the Attention item's title and its action's label, and the Settings › Updates button; the row then shows `Detail` as its state.
- **Telling others.** `UpdateService.ApplyTool` publishes `EventToolsChanged` once a tool moved, so the knowledge service's one-minute `ob` cache (the health route) is cleared at once.
- **`updates.mode: off`** runs no check, so the Knowledge card does not rely on the updater: the health route finds `ob` itself, and Settings › Knowledge's **Install ob** installs a missing one ([Knowledge base](knowledge.md)).

### CodeEval

`CodeEvalService` (`internal/service/codeeval.go`, LEG-1050) keeps CodeEval (`cpave3/code-analyzer`), its managed hook, plugin and skill on the newest release. It is not one of `UpdateService`'s tools: it has its own mode and cadence, and its state is files every process and the CLI share. Site page: `agent-tools/codeeval`.

- **The engine** (`internal/engine/codeevalrelease`, stdlib only): `Client` reads `releases/latest` or `releases/tags/v<v>` of `Repo` only (drafts and prereleases refused; `VersionOf`, three numbers, since a version names a folder), and `Fetch` builds the download addresses itself (`https://github.com/<Repo>/releases/download/<tag>/<asset>`, never the API's), refuses plain HTTP and redirects off HTTPS, reads `checksums.txt` (1 MiB at most), downloads the tarball (512 MiB at most) beside the versions, checks its SHA-256 before unpacking anything (`ErrChecksumMismatch`), then unpacks only folders and regular files under the tarball's one top folder (no links, no `..`, 1 GiB in all, each size checked before it is added; 10,000 entries at most). A release's page (`Release.URL`) is built from the tag, never taken from the API's answer. `AssetName` knows linux/amd64, linux/arm64 and darwin/arm64; anything else is `ErrUnsupportedPlatform`. A failure leaves nothing behind.
- **The folder** (`codeevalrelease.Folder`, `~/.local/share/codeeval`, which the hook and plugin manifests name; not `XDG_DATA_HOME`): `<version>/` with a `.legato-install.json` mark (`Place`, `Owned`; a folder without it, such as a hand install's hash-named build, is never a version, switched to or removed), `current` switched by renaming a new link over it (`Switch`, `ReplaceLink`; relative inside the folder), `.legato-state.json` (`State`: previous, held, pinned and where current led before the pin, the last check, the last install error) and `.legato.lock` (flock, `Lock`, retried on `EINTR`). `Owned` is false for a link named as a version. `MoveAside` renames a path to `.<name>.replaced-<time>-<random>` beside it (`IsAside` tells such a name). `Prune` renames a version to `.trash-*` before removing it; `Leftovers` clears `.fetch-*` and `.trash-*`.
- **The parts follow `current`.** Legato links `<managed_hooks.dir>/codeeval` → `<root>/current/legato-hook`, `<plugins.dir>/codeeval` → `<root>/current/legato-plugin`, and `<skills.dir>/<name>` → `<root>/current/legato-skill`, a folder Legato makes in each version at install holding only its `SKILL.md` (a link to the version's top would copy the 35 MB binary into every agent's skills; `<name>` is the `SKILL.md`'s, `codeeval-complexity` in 0.11.0, and a link of an earlier name is removed). Links rather than serving the folders from the version: the scans already follow a link and name it by the link, the on/off states (`managed_hook_states`, `plugin_states`, `skill_states`) are kept by that name so they survive updates, and one rename of `current` moves binary, hook, plugin and skill together. This is the one thing Legato writes into the managed-hooks, plugins and skills folders.
- **Never mid-run.** A version's folder is whole before the switch and never changed after. An agent's managed hook is given, in `hook.env`, the folder `current` led to at its launch (`HostFS.Real`), and its hook copy is made at the same launch, so an agent keeps one version for its life; a hook that resolves `current` during a switch reads one version in full (`TestAHookDuringTheSwitchSeesOneVersionInFull`). The prune keeps the current version, the previous one, and every version a `hook.env` under `<data_dir>/capabilities` names (`CodeEvalVersionsInUse`). That scan reads this Legato's data folder only, while the install folder is shared by every Legato on the home: an agent of another Legato with another `data_dir` (a scratch instance) is not seen, so two updates while it runs could prune the version it uses. The copy of the hook and the resolution of its path are two reads at a launch, so a switch between them could give one agent an old script with a new binary; both are whole versions.
- **Install** (`Install`; `Start` for the API and Attention: `claim` marks it under way and refuses at once another install (`ErrCodeEvalInstalling`), no build, a pin, a hand install unless taking over; the rest runs in the background with its own context, and `Start` answers with the status already installing. `installClaimed` takes the lock, looks the release up, then `installLocked`): refuses a hand install (`ErrCodeEvalManual`), a pin (`ErrCodeEvalPinned`, checked again under the lock) and an unsupported platform; fetches unless the version is already Legato's; makes `legato-skill/`; places; runs the smoke check; switches; records the old version as `previous`; clears `held` when installing it or newer; links the parts (a missing one is made, Legato's left, anything else left alone); prunes. A failure, a failed release lookup included (with no `error_version`, so no Attention item and no day's hold), is the state's `error`, `error_version` and `error_at`; one that failed its smoke check is removed. A cancelled install, or one refused for a hand install or a pin, is not recorded. **Update** installs `latest` when newer and not held (`ErrNoUpdate`).
- **The smoke check** (`CodeEvalSmoke`, run only on a release whose checksum matched, with `PATH`, `HOME`, `USER`, `TMPDIR`, `LANG`, `TZ`, `LC_*` and `XDG_*` only (`smokeEnv`: none of Legato's secrets, no git variables), each stream kept to 64 KiB): `codeeval version`'s first line must be `codeeval <version>` with the version a whole word (`saysVersion`); `codeeval analyze --repo <fixture> --rev HEAD --format none --no-cache` must pass on a one-commit repository made with git without the operator's configuration or templates; `legato-hook/` and `legato-plugin/`, when there, must scan as usable `codeeval` manifests (`managedhooks.Scan`, `plugins.Scan` through a link named `codeeval`).
- **Rollback** switches to `previous` and holds the version left (`held`), which `available` and auto skip until a newer release; `CanRollback` is then false. `ErrCodeEvalNotManaged`, `ErrNoLastGood`.
- **A hand install** (`classify`): `current` that is not a link to a marked version (and not the pin), or a hook, plugin or skill path that is something other than Legato's link, is `manual`, listed in `Manual`. Nothing changes it, auto included. **Manage** (Let Legato manage it) installs the latest with `takeOver`: a link is replaced, a folder (`current`, or a part) is moved aside beside itself as `.<name>.replaced-<time>` (`MoveAside`; dot names no scan lists), never removed.
- **Pin**: `current` → an absolute folder with an executable `codeeval` (and `legato-hook/`, `legato-plugin/` for the parts to follow), `pinned_from` remembered (a folder-shaped `current` is moved aside, and `pinned_from` is that folder); state `pinned` while `current` leads to the pin (`pinned`, a relative target resolved in the folder), told before anything made by hand, which install, update, manage and auto leave alone. **Unpin** goes back to `pinned_from` (a folder moved aside is renamed back), else the newest marked version, else removes `current`; a `current` the operator removed or repointed is left as it is, and the pin ends. The Reeve may never pin (`legatoCommandAlternatives`): a pin points every agent's hook, plugin and skill at a folder of the pinner's choosing.
- **Mode** `codeeval.updates` (`auto`, `ask` default, `off`; registry, `ModeLive`, read through `StringSetting` at each use). `Run`: 30 s after start, then hourly; `off` looks for nothing; a check writes `last_check`, `latest`, `check_error`; `auto` installs a newer release, or the first where there is none, but not a version whose install failed in the last 24 hours. A hand install, a pin and an unsupported platform are never installed over. Runs in `legato serve` and the TUI's web server (`newCodeEvalService`, `wireCodeEval`, `cmd/legato/codeeval_runtime.go`); two processes are kept apart by the lock.
- **Attention**: producer `codeeval` (`CodeEvalAttentionAdapter`), signal `update_available`, source key `codeeval-update`, navigation `settings#codeeval`: a failed install ("Installing CodeEval 0.12.0 failed", urgency high, **Try again**), else in ask mode a newer release ("CodeEval 0.12.0 is available", **Update CodeEval**). The action runs `Start(latest)`, so leaving the page does not cancel it; `POST /api/attention/{id}/actions/update` is risky, as the install routes are (`route_classes.go`, for Legato's updates too). Reconciled on `EventUpdateChanged` (which the service publishes on each change, and the CLI's IPC `codeeval_changed` becomes) and `EventSettingsChanged` (a new `codeeval.updates`).
- **API** (`internal/server/codeeval.go`): `GET /api/codeeval` (`CodeEvalStatus`: state, mode, platform, root, path, version, latest, available, checked_at, check_error, error, previous, can_rollback, held, pinned, installing, manual, parts), `POST /api/codeeval/check` (502 with GitHub's refusal), `POST /api/codeeval/install {version?}` and `/manage` (through `Start`: 202 with the status, already installing; 409 for another install under way, a hand install (install only), a pin or no build), `/rollback` and `/unpin` (409 with nothing to do). **Settings › Agents › CodeEval** (`web/src/components/settings/CodeEvalSettings.tsx`) shows them, beside the registry row of `codeeval.updates`; it reads `queryKeys.codeeval`, which `update_changed` and `settings_changed` make stale, and puts an action's answer in it.
- **CLI**: `legato codeeval status|install [--version]|update|manage|rollback|pin <path>|unpin [--json]` (`cmd/legato/codeeval_cmd.go`), in-process on the host, then IPC `codeeval_changed` (not `tools_changed`, which would have every other tool checked again); a `--version` that is not one is a usage error.
- **Follow-ups**: signatures (cosign, or a minisign key pinned in Legato): the checksum gives integrity, not authenticity; CodeEval publishes no darwin/amd64 build.

## Restarting in place

Legato can restart itself, whatever started it (`cmd/legato/restart_runtime.go`).

- **One operation, three ways in**: `POST /api/restart` (`internal/server/restart.go`; `202`, then the restart; `503` when the server was given no restarter), **Restart Legato** in web Settings › System › Updates (`RestartLegato.tsx`, with a confirm step), and `legato restart` (`restart_cmd.go`). Each sends the IPC message `restart` (`ipc.Broadcast`) with the instance's `config.yaml` path in `content` (known without loading the file, so `legato restart` works after a bad edit); every Legato process (the TUI, `legato serve`) whose `config.ResolveConfigPath` is that path takes it (`isRestartFor`), so a scratch instance sharing the runtime folder is left alone.
- **How a process restarts** (`requestRestart`): it sets `restartInPlace` and signals itself SIGTERM 300 ms later, so the answer goes out first. `legato serve` shuts down with its usual bound; the TUI quits its program, which puts the terminal back. When `runApplication` returns, `main` calls `reexec`:
  - under the hot-reload supervisor (`LEGATO_HOT_RELOAD_CHILD`), the child exits with `hotreload.RestartExitCode` (75), and the supervisor starts a new child at once;
  - otherwise `syscall.Exec` of the binary resolved at start (`launchExecutable`, links followed, so an update renamed over it is what runs) with the same arguments and environment, plus `LEGATO_SECRETS_PASSPHRASE` and `OP_SERVICE_ACCOUNT_TOKEN` as the process was started with them (`dropSecretEnv` takes them out of the process's environment so agents never inherit them, and keeps them aside for `restartEnv` only). The PID stays the same, so a systemd service is the same service, and the TUI draws again in the same terminal.
- **Rollback** (`service.RestartRollback`, `internal/service/restart_rollback.go`; `cmd/legato/restart_rollback_runtime.go`):
  - *Recording.* A process keeps `config.yaml` as it loaded it (`configAtStart`). Taking the `restart` message, it calls `prepareRestart`: when the file changed since, the old bytes become `config.yaml.<UTC time>.bak` and `RestartRollback.Begin` writes a `restart_records` row and the pointer `config.yaml.restart-pending` (created exclusively: one pending restart, `ErrRestartPending` for the second process). Change sets add the database settings they altered (`RestartPlan.Settings`), which a `SettingsRestorer` puts back.
  - *A start that does not load.* `loadConfig` replaces `config.Load` for the TUI and `legato serve`. When the configuration fails to load and a pointer names a backup, `RollBackUnloadable` takes the pointer (a rename, so one process acts), copies the backup over `config.yaml`, marks the record `rolled_back` with the load error (opening the database the pointer names), and `reexec`s at once, before anything else starts.
  - *A start that fails.* When the TUI or `legato serve` exits with an error while a restart is pending (its port taken, its database not opened: anything that ends it before the health check could), `main` calls `rollBackFailedStart`: `RestartRollback.RollBackFailedStart` puts the backup and the settings back in the database the pointer names, marks the record `rolled_back` ("Legato did not start: …"), and the process `reexec`s on the old configuration (under the hot-reload supervisor it exits for a new child). A CLI command, a clean exit and an update restart (`exitRestart`) do not count.
  - *A start that is not healthy.* Once up, `settleRestart` polls every 500 ms for 30 s (`restartHealthTimeout`): `/health` answering 200 (when the process serves the web UI) and the broker answering at its socket (any reply, a refusal included). Healthy: the record is `applied`. Not: the backup and the settings are put back, the record is `rolled_back` with the last failure, and the process restarts. Settling works in the database the pointer names (`pointerStore`: this process's own when it is the same, else that one opened), so a restart that moved `db.path` settles where it was recorded; the record is read before the pointer is claimed, so a pointer whose record is missing is kept.
  - *Saying so.* The `restart` Attention producer lists rolled-back records of the last week (`restart_rolled_back`). Tested end to end by `TestARestartAfterABadEditComesBackOnTheOldFile`.
- **What survives**: agents keep running in tmux. The messages an agent is launched with (its brief kickoff, the first message) are kept in `launch_messages` before delivery (`agentService.launchWith`, `internal/service/launch_messages.go`) and each row is taken as its message is sent; at start, after native endpoints are recovered, `ResumeLaunchMessages` adopts the undelivered messages of agents still running (the first process to adopt them delivers them) and drops those of agents that ended. An agent switched to its terminal on purpose stays there (`agent_sessions.native_off`). Broker clients wait up to 30 s for the broker to come back (see [CLI](cli.md) § The host broker).
- **Tested** by `TestServeRestartsInPlaceAndKeepsItsPID` (`cmd/legato`, skipped with `-short`), which builds the binary and runs a scratch `legato serve` with its own configuration, data, runtime and tmux folders and port.

## The upgrade restart

A new binary must not migrate the database under an old Legato still running on the same data folder: a TUI started by hand keeps the old binary after an update, and could take the broker and tick the review engine against tables it does not know (spec LEG-559 M7, D13). `openStore` (`cmd/legato/database.go`) opens every database through `upgradeOpener.open` (`cmd/legato/upgrade_restart.go`):

1. `store.OpenWithoutMigrating`, then `Pending`. Nothing pending, or a new database (no file, or an empty one, which no other process can be using): `Migrate` at once, with no broadcast.
2. Otherwise it takes `<data_dir>/upgrade.lock` exclusively (`beginUpgrade`) and holds it to the end of the migration, so one upgrade runs at a time. One that finds it held waits, at most `upgradeQueueWait` (5 min), and then reads `Pending` again: nothing left, it opens with no broadcast. A second upgrade never broadcasts again: a second `restart` could reach an older build that is already shutting down, and a second SIGTERM after its signal handler is gone would end it without its restart (and systemd counts a SIGTERM exit as clean).
3. It broadcasts the IPC message `upgrade_exit` (`ipc.Broadcast`, injected as `broadcast` so tests send nothing): `content` is the data folder (`config.ResolveDataDir`, absolute with links resolved: `dataFolderKey`), `pid` the sender and `schema` its `store.SupportedSchema()`. A TUI or `legato serve` exits on it (`onUpgradeExit`, once) only when the folder is its own, the sender is another process and `schema` is newer than the one it knows, so a Legato on another data folder ignores it, and two new processes that both read the migrations as pending never stop each other.
   - The TUI gets `tui.LegatoUpdatedMsg`: the key bar says "Legato updated: restart" and it quits, whatever is in front; after the alt screen closes it prints the line again.
   - `legato serve` (`serveExitForUpgrade`) shuts down as on SIGTERM and exits with `exitRestart` (75), so systemd or the hot-reload supervisor starts it again on the new binary; that start waits behind the migration and finds nothing pending.
   - Legato builds older than the upgrade restart know neither `upgrade_exit` nor the process lock. For them it also broadcasts the IPC message `restart` (`upgradeRestartMessage`) in the form they act on (`isRestartFor`, there since v0.10.0): `content` is the config path (`config.ResolveConfigPath`), so it reaches the processes of the same configuration only. They restart in place (`requestRestart`, then `reexec`), which runs the binary on disk: after an update, the new one. Its `pid` and `schema`, which they do not read, mark it as an upgrade's: a build that knows `upgrade_exit` ignores it (`isUpgradeRestart` in `onUpgradeExit`, ahead of `isRestartFor`), so it neither restarts into an upgrade of its own nor loops; `legato restart`'s message carries no `schema` and still restarts it. The older build's new binary opens the store as a second upgrade, which waits behind the first (below) and finds nothing pending.
4. It waits, at most `upgradeExitWait` (30 s), for them to be gone:
   - each TUI and `legato serve` holds `<data_dir>/processes.lock` shared for as long as it runs (`holdLegatoProcess`, taken after its own `openStore`), and the upgrade polls for it exclusively (`awaitLegatoProcessesExit`), holding it through the backup and the migration;
   - an older build holds no lock, so before broadcasting the upgrade notes the processes listening on a Legato IPC socket (`ipc.Listening`: `legato-<pid>.sock` that accepts a connection) that have the database, or its `-wal` or `-shm`, open (`upgradePeers`, `usesFile`: `/proc/<pid>/fd` on Linux; elsewhere every listener counts), itself left out, and waits until none of them listens. A process closes its socket before it exits or re-executes, and the new binary it becomes listens only after its own `openStore`, past the migration. A Legato of another instance in the same runtime folder has another database open and is not waited for (except off Linux). The seam is `upgradeOpener.peers`.

   It stops waiting early when `Pending` turns empty (another new process migrated). Past 30 s it logs which folder still has processes and goes on.
5. `Backup` (`<db>.before-<newest pending migration>`, see [Database](database.md) § Opening without migrating) and then `Migrate`. A failed backup fails the open: Legato does not migrate a database it could not copy.

Only the TUI and `legato serve` listen for IPC and hold the lock. A short-lived CLI command, a hook or a native bridge does neither; the first of them to run on the new binary may be the one that upgrades. Builds older than v0.10.0, which have no `restart` either, are not stopped; nor is an older build of another config file that uses the same data folder, since `restart` is scoped by config path (the upgrade still waits up to 30 s for it, as it has the database open). Two Legatos that each start a new binary at once never both broadcast: the upgrade lock queues the second.

The review tick (`ReviewPassService.Tick`) does nothing while `Store.SchemaStatus` says the database is at a schema newer than the binary knows (`SchemaStatus.Newer`), logging it once (`review_pass_schema.go`): an old process the broadcast missed never moves a review on. Tested by `TestTheReviewTickDoesNothingOnANewerSchema` (`internal/service`), and the order by `TestAnUpgradeAsksTheOthersToExitThenWaitsThenBacksUpThenMigrates` (`cmd/legato`: an old process's last write on its way out is in the backup); an older build by `TestAnUpgradeTellsAnOlderLegatoToRestartAndWaitsForIt`, `TestAnUpgradeWaitsAtMostItsWaitForAnOlderLegato` `TestALegatoOfThisBuildIgnoresTheUpgradesRestart` and `TestASecondUpgradeWaitsBehindTheFirstAndBroadcastsNothing`.

## The desktop app

When `desktop/` changed since the last release that has one (or `-f desktop=always`), the workflow's `desktop-linux` and `desktop-macos` jobs build the desktop app at the release's tag and attach `legato-desktop-x86_64.AppImage`, `legato-desktop-SHA256SUMS`, `legato-desktop-macos-arm64.dmg`, `legato-desktop-macos-arm64.app.tar.gz` and `legato-desktop-macos-SHA256SUMS` to the release (`scripts/desktop-changed.sh` decides). Legato's own updater only takes `legato-*` binaries named for an OS and CPU, so it is unaffected. The AppImage, and Legato.app on a Mac, update themselves from the newest release that carries their build; see [Desktop app](desktop.md) § Releases and updates.

## Android releases

The Android release code is implemented; no official APK is published yet and
no production signing setup has been performed. Cameron's durable private
signer choice is a prerequisite. See [the mobile release runbook](../../mobile/README.md#official-android-releases)
for operator setup, installed-certificate inspection and recovery.

The workflow accepts `android=auto|always|never`, default `auto`:

- `auto`: `scripts/android-release.py decide` paginates all GitHub releases,
  selects the most recently published stable, non-draft release with an
  uploaded, nonempty `legato-android.apk`, and diffs its commit against the
  requested source. No baseline means first publication. Missing tags are
  fetched from `origin`; API/fetch/diff errors fail visibly, never mean skip.
- `always`: build Android regardless of the diff; `never`: skip Android.

The exact `INPUTS` list is `mobile/`, `themes/palettes.json`,
`scripts/mobile-android.sh`, `scripts/android-release.py`,
`.github/workflows/release.yml`: app, packaged palette, launcher, policy and
workflow. Unrelated server/web changes must not trigger APKs; web content is
loaded from the server at runtime.

Gradle and the helper require stable `vMAJOR.MINOR.PATCH` tags without leading
zeros: `versionName = MAJOR.MINOR.PATCH`,
`versionCode = (major + 1) * 1_000_000 + minor * 1_000 + patch`.
Bounds are major <= 2098, minor/patch <= 999. A local build (no
`LEGATO_ANDROID_RELEASE_TAG`) takes the latest stable tag from `git describe`:
`versionName = MAJOR.MINOR.PATCH-dev.N+<commit>[.dirty]`, `versionCode` that
tag's, so it installs over the release and the next release over it
(`0.0.0-dev` and 2 without a tag). Preflight scans all eligible
Android releases and rejects a lower version code than one already published.

The operator owns the `android-release` environment: secrets
`ANDROID_KEYSTORE_BASE64`, `ANDROID_STORE_PASSWORD`, `ANDROID_KEY_ALIAS`,
`ANDROID_KEY_PASSWORD`, and public variable `ANDROID_CERT_SHA256`. The latter
maps to the helper's mandatory `LEGATO_ANDROID_CERT_SHA256` private-certificate
pin; verification rejects the bundled debug certificate. Official tagged
Gradle builds require private signing inputs and do not consult local properties
or fall back to debug signing. Never switch a phone's signer automatically:
uninstalling destroys its servers, pairing and approval keys. Server trust in
`approval_devices.android_app_digests` is an explicit operator decision, not a
side effect of publishing.

The Android job checks out the release tag, tests/builds with JDK 21 and SDK36,
verifies actual package ID/version/single signer, attests provenance and attaches
canonical `legato-android.apk` and `legato-android-SHA256SUMS`. For SDK setup,
`setup-android@v3` is explicitly given
`packages: platform-tools` to avoid its retired `tools` package; platform 36
and Build Tools 36.0.0 are installed in the following step. These APK assets do not
change CLI `SHA256SUMS` or the server updater. CLI publication precedes Android:
partial failures leave the CLI release available. Recover at the same tag by
rerunning **only the failed Android job**, never all jobs (the CLI job computes
another version). `stage` downloads and verifies an existing immutable APK
instead of rebuilding; `publish` regenerates a missing checksum from that APK.
Neither asset is clobbered; conflicting bytes/checksums fail for investigation.
Empty `starter` assets left by failed GitHub uploads are not completed assets.
`stage` rebuilds when the APK is such a placeholder; `publish` rechecks the exact
asset ID/name/state/size and deletes only canonical, zero-byte `starter`
placeholders before retrying. A completed APK is reused when only its checksum
upload failed. Unexpected states, empty `uploaded` assets, changed placeholders
and cleanup errors fail visibly without replacing completed or unrelated assets.

Rerunning a job retains its original workflow revision. A workflow-code fix on
`main` therefore needs a new release after merging; use `android=always` to
force the Android build. Same-tag reruns apply to corrected signing prerequisites
or transient failures, not to adopting a new workflow revision. Never move a
published tag to apply a CI fix.

Android has no in-app updater. Obtainium setup is documented on
[Devices](../../site/src/content/docs/running/devices.md#android-updates-with-obtainium):
GitHub source `https://github.com/cpave3/legato`, link regex
`(^|/)legato-android\.apk$` not inverted, fallback ON, prereleases/drafts OFF,
track-only OFF, explicit Release date sort, release title as version OFF.
Upstream [wiki](https://wiki.obtainium.imranr.dev/sources/) and
[source](https://github.com/ImranR98/Obtainium/blob/main/lib/app_sources/github.dart)
confirm APK-less releases can be skipped with fallback, but the GitHub source
fetches at most 100 releases without pagination. This differs from our helper's
unbounded paginated release scan. Use `android=always` before the older APK
falls outside that window; if already outside, manually use the last
APK-bearing tag until a fresh Android publication restores discovery.

`bash scripts/test-android-apk.sh` uses a disposable key and real Gradle builds
for two versions (use JDK 21 and SDK36); it verifies packaged metadata, signer
and palette without installing or uploading. Production fresh-install,
same-signer upgrade preserving servers/pairing/approval keys, and real Obtainium
skipped-release acceptance remain blocked operator checks, not proven outcomes.

## Upgrade notes

A release that needs the operator to change something they keep (a profile override, a setting) says so on the site's Updates page, § Upgrading to this release, and Legato checks for it where it can: through a `legato doctor` check and a line logged at start, not a silent fallback. Today: an override of the `github` or `github-reviewer` profile needs `lookup.actor` (doctor's `profiles.app`; see [Credentials](credentials.md) § The reviewer App).

## Known limits

- Agents use the `legato` binary too (hooks, `legato mcp serve`, the native bridges). After an update, new calls run the new binary while processes already running keep the old one, and a sandboxed agent keeps the binary its sandbox mounted until it is reloaded. Waiting for a quiet moment keeps the mix short; the protocols between them must still tolerate one version of difference.
- Migrations only go forward. `<binary>.prev` brings back a binary that does not start; the database as it was before the migration is the backup beside it, `<db>.before-<migration>` (§ The upgrade restart), which is put back by hand with every Legato stopped (removing the database's `-wal` and `-shm` files first).
- The TUI's own Attention queue does not list the update; the web UI's does.
