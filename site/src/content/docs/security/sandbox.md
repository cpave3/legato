---
title: Sandbox
description: Run agents inside a sandbox (bubblewrap on Linux, Seatbelt on macOS), so they see their work and their tools but not your credentials or Legato's files.
sidebar:
  order: 30
---

Legato can start each agent inside a sandbox: on Linux one made with [bubblewrap](https://github.com/containers/bubblewrap), on macOS one made with Seatbelt, the system's own (see [On macOS](#on-macos)). Inside, the agent sees its work, its agent tool, your toolchains and Legato's sockets for it. It does not see your SSH keys, your logins, your password stores, or Legato's database and configuration.

Use it when agents should not be able to reach your credentials, for example when you let them run without permission prompts. Together with the [credential broker](/legato/security/credential-broker/), it makes the approved way to use a key the only way.

:::note
The sandbox keeps secrets from agents. It does not filter the network, and it does not hide the agent tool's own login to its model, which the tool needs.
:::

## Claude Code's native decisions

Legato keeps Claude Code's native decision key in its host process and private database, outside the sandbox. The child inside the sandbox relays commands but never receives that key. The bridge address in the agent's environment and lockfile cannot authorize native decisions or read the conversation stream. Only event reports and permission waits are keyless; even attaching a viewer needs authentication because it changes terminal fallback.

Your panel answers go through Legato with the key. Claude Code's actual terminal dialog can still decide locally; if no viewer is attached or the bridge is unavailable, the request stays with that dialog. Agent reports remain untrusted and can be fabricated. Refused native access creates a durable, high-urgency Attention incident, not proof of who sent it. Repeated refusals in the same run and bridge generation do not undo your dismissal.

Start a new agent session to use this boundary. Legato does not restart existing agents automatically or accept an unprotected compatibility bridge. Scratch verification with Claude Code 2.1.332 is still pending.

This is Claude-first: Chimera's process-environment secret leak and Codex's app-server token remain known upstream gaps, not fixed by this change. An agent outside the sandbox runs as your OS user and can read private host state; a private key is not isolation from it.

## Turn it on

1. On Linux, install bubblewrap, which needs a system that allows unprivileged user namespaces (most do). On macOS there is nothing to install, but Claude Code needs a token: see [On macOS](#on-macos).

   ```bash
   sudo dnf install bubblewrap    # Fedora
   sudo apt install bubblewrap    # Debian, Ubuntu
   ```

2. Turn the sandbox on in `config.yaml`:

   ```yaml
   agents:
     sandbox:
       enabled: true
   ```

3. Restart Legato.

From then on every agent Legato starts runs inside the sandbox. If `bwrap` is missing on Linux, or the sandbox cannot be built, the spawn fails with the reason. Legato never falls back to starting the agent outside.

## What an agent sees

| Inside the sandbox | Access |
| --- | --- |
| The system: `/usr`, `/etc`, `/opt` | read-only |
| The working directory, and a worktree's main `.git` | read and write. An agent that may only look (a find-out delegation) gets them read-only; a reviewer gets them beneath a throwaway layer: it can build and run tests, and what it writes is gone when it ends. That layer is on disk, and needs bubblewrap 0.10 or later; with an older one the reviewer's checkout is read-only |
| The agent tool's own state, such as `~/.claude`, `~/.codex` or `~/.chimera`, so sessions resume inside and out | read and write |
| Chimera's `~/.chimera/mods` and `~/.chimera/hooks` (the rest of its state stays writable); linked mod targets outside forbidden paths | read-only |
| Legato's installed mods in `<data_dir>/claude-mod` and `<data_dir>/chimera-mod` | read-only |
| The session's own copy of the [skills](/legato/agent-tools/skills/) that are on, and of its [managed hooks](/legato/agent-tools/managed-hooks/) | read-only |
| The resources its managed hooks name, such as the CodeEval binary. Only the hook is told where they are; the agent is not | read-only |
| The agent tool's installation | read-only |
| Your toolchains, such as `~/.local/bin`, mise (its data and configuration folders, also where `MISE_DATA_DIR`, `MISE_CONFIG_DIR` or the XDG variables put them), asdf, `~/go/bin`, Rust, Bun and CodeEval (`~/.local/share/codeeval`), with their command folders on `PATH` (see [PATH inside the sandbox](#path-inside-the-sandbox)) | read-only |
| Package and build caches for Go, npm, pnpm, Yarn, Bun, pip, uv, Cargo, Gradle, Maven, NuGet and others | read and write |
| A home folder | an empty folder of the session's own, on disk, with only the entries above in it |
| `/tmp` | a folder of the session's own, on disk |
| Legato's sockets for the session: the SSH agent socket, the `gh` wrapper and the host broker | read-only |
| The `legato` binary | read-only |
| For an agent started as an [engram](/legato/agent-tools/engrams/): the engram binary, first on `PATH`, and engram's store, so the agent's own engram notes and memories are written | binary read-only, store read and write |
| Your `known_hosts` and the system's ssh configuration | read-only |

Chimera's server-secret bootstrap is consumed outside the sandbox before the tool starts and is hidden from the agent.

Legato creates Chimera's `~/.chimera/mods` and `~/.chimera/hooks` directories when missing, even with `default_mounts: false`, so they are read-only from the first launch. If either directory is itself a symlink (including a broken one), the spawn fails: replace that symlink with a real directory. Individual mod entries inside `mods` may still be symlinks; their allowed targets are read-only. Protecting only a directory symlink's target would let an agent replace the symlink through Chimera's writable state folder.

Symlinks anywhere inside Chimera's global `hooks` folder, including event directories and scripts, also refuse the spawn with an error naming the link. Copy the hook into a real file or directory instead: a read-only link alone cannot protect executable code reached through a writable checkout.

Agents never see:

- Legato's configuration, database and data folder, and `~/.config/legato`.
- Legato's skills folder (`~/.legato/skills`, or `skills.dir`): an agent gets a read-only copy of the skills that are on.
- Legato's managed-hooks folder (`~/.legato/managed-hooks`, or `managed_hooks.dir`), also when a wider mount holds it: an agent's [managed hooks](/legato/agent-tools/managed-hooks/) run from a read-only copy, so an agent cannot change the hooks later agents get.
- `~/.ssh`, `~/.gnupg`, `~/.1password`, `~/.config/op`, `~/.config/gh`, `~/.gitconfig`, git credential stores and `~/.netrc`.
- `~/.aws`, `~/.azure`, `~/.kube`, `~/.docker`, and the Docker and Podman sockets (with [Docker in the sandbox](#docker-in-the-sandbox) on, an agent gets a filtered socket of its own instead).
- Package registry logins: `~/.npmrc`, `~/.pypirc`, `~/.yarnrc`, Gradle's `gradle.properties`, Maven's `settings.xml`, Composer's `auth.json`.
- Password stores and keyrings, the session bus, and your runtime folder.
- Obsidian Headless's login and vault keys: `~/.config/obsidian-headless` (or `$XDG_CONFIG_HOME/obsidian-headless`) and `~/.obsidian-headless`. Legato reads `XDG_CONFIG_HOME` from its own environment, so if the shell where you run `ob login` sets a different one, or a relative one, that folder is not covered.

The environment loses the variables secrets come from, such as `GITHUB_TOKEN`, `OP_SERVICE_ACCOUNT_TOKEN`, `OBSIDIAN_AUTH_TOKEN`, cloud and registry tokens, and `DOCKER_HOST`. A variable of that name that Legato sets for the agent itself is kept: a credential named `jira` gives the agent a `JIRA_API_TOKEN` placeholder, which works only through Legato's proxy, while your own `JIRA_API_TOKEN` is still removed. It gains your git name and email address, since `~/.gitconfig` is not there. It also gains `DOTNET_CLI_TELEMETRY_OPTOUT=1` and `DOTNET_NOLOGO=1`, and `NUGET_PACKAGES` set to your NuGet cache when it is mounted. `~/.dotnet` is the agent's own, in its writable home folder; yours is not mounted.

### PATH inside the sandbox

An agent's `PATH` starts as its pane's shell has it, and a login shell's profile often rebuilds it from scratch, without folders only Legato's own process had, such as mise's shims. So Legato adds back each of your toolchains' command folders that the sandbox shows and `PATH` lacks, in this order: `~/.local/bin`, `~/go/bin`, `~/.cargo/bin`, mise's shims (`$MISE_DATA_DIR/shims`, by default `~/.local/share/mise/shims`), asdf's shims (`~/.asdf/shims`), `~/.bun/bin`, `~/.deno/bin` and `~/.volta/bin`. A folder that does not exist, or that the sandbox does not show (with `default_mounts: false`), is left out.

- The folders go on when the agent starts, after Legato's `gh` wrapper, and again in every shell the agent's tool starts, through the same startup files that keep the wrapper first. A folder your `PATH` already has keeps its place, so your own order stands.
- The list is in `LEGATO_TOOLCHAIN_PATH` inside the sandbox.
- When mise's folders are shown, `MISE_DATA_DIR` and `MISE_CONFIG_DIR` name them, so a shim finds its tools and your global `config.toml` whatever the session's XDG variables say.

A workflow's [`command.run`](/legato/using/workflows/#running-a-command-commandrun) step gets the same folders, first on its `PATH`.

The sandbox shares the host's network and your user. It has its own process, IPC and hostname namespaces, and everything in it ends when the agent's pane closes.

An agent may work in a job clone inside Legato's data folder when that clone belongs to its task, including a task that joined the clone for a stacked branch. Workflow agents about that task, such as learning curators, can use it too. This works whether the clone was recorded through `/home` or `/var/home`; the rest of Legato's state stays hidden. An unrelated task cannot use the clone. A workflow step with `scratch: true` works in a scratch folder of its own in the data folder too: the sandbox shows the agent that one folder, and never another step's.

## How agents still get their work done

- **Legato commands.** Commands an agent runs, such as `legato task note` or `legato credential exec`, and Legato's own tools and hooks reach the host Legato through a socket called the host broker. The host runs them for the agent's own task, and nothing else.
- **SSH.** `~/.ssh` stays hidden, so the agent has no keys of its own. A login works when an `ssh` credential covers the host: Legato's SSH agent signs it.
- **GitHub.** With a `github` credential, `git` fetches with read tokens even when the repository's `origin` is an ssh address, and pushes go through Legato's proxy. `gh` is always Legato's wrapper inside the sandbox.
- **Azure.** With an `azure` credential, `az` inside the sandbox is Legato's wrapper: it signs in as the credential's app before the first command that needs an account, once you allow it. See [Azure](/legato/security/credential-broker/#azure).
- **Packages.** A package already in a shared cache installs as it does outside. One that is not needs a registry that works without your login. A .NET restore uses the shared NuGet cache even when a build moves `DOTNET_CLI_HOME`.

## Add folders

Give every sandbox more paths with `agents.sandbox.mounts`. A path is absolute or starts with `~/`, and access is `read` (the default) or `write`:

```yaml
agents:
  sandbox:
    enabled: true
    mounts:
      - { path: ~/Documents/specs }
      - { path: ~/scratch, access: write }
```

Legato refuses a mount inside a path it hides, such as `~/.ssh`.

To give one agent a folder, use a [resource](/legato/agent-tools/resources/) instead. To give every agent that works in one repository a folder, use [resources for a repository](/legato/agent-tools/resources/#resources-for-a-repository). A sandbox's mounts are fixed when it starts, so adding a resource to a running sandboxed agent restarts it, resuming its conversation. The web UI asks first.

To leave out your toolchains and caches:

```yaml
agents:
  sandbox:
    default_mounts: false
```

## Linux workloads

You can give one repository access to selected Flatpak deployments, one AMD render node, or a shared workload gate. All three are off by default. Each applies to new sandboxed sessions, including their clone setup commands. The operator sets them in `config.yaml`. No repository file can request them.

:::caution
These grants trust the code run in the checkout. A render node lets any process there use the GPU and compete for memory. Coordination is cooperative. Keep this off for untrusted projects. Verify the application versions, hardware and play detection before relying on the gate.
:::

For example, this is the shape of a Realmfall setup. Replace the PCI address, deployment sources and branches with the ones on your machine. Follow the [workstation checklist](https://github.com/cpave3/legato/blob/main/docs/agents/linux-workloads.md) before enabling it.

```yaml
agents:
  sandbox:
    enabled: true
    workloads:
      - repo: cpave3/realmfall
        checkout: /home/cameron/Projects/realmfall
        gate: realmfall
        amd_pci: "0000:03:00.0"
        flatpaks:
          - user/app/org.godotengine.Godot/x86_64/stable
          - system/app/org.blender.Blender/x86_64/stable
          - user/runtime/org.freedesktop.Sdk/x86_64/26.08
          - system/runtime/org.freedesktop.Platform/x86_64/26.08
          - system/runtime/org.freedesktop.Platform.GL.default/x86_64/26.08
```

The repository selects job clones recorded by Legato. The optional `checkout` also authorizes an existing folder for manual sessions. Start the agent in that exact directory. Legato resolves links and uses the operator's path binding independently of Git remotes. Keep the path and its parents under your control. Read-only, blind and evaluation agents get no grants.

- **Flatpak** uses the active versions of the listed deployments read-only. Include the runtime and extensions. Run `flatpak run APP [arguments]` inside the agent. Its working directory and absolute test paths are available to the app. Its default state lives in the execution's private temporary folder. The launcher requests an isolated network and no desktop bus. A host command service is never involved.
- **GPU** gives the agent `LEGATO_RENDER_NODE` and `LEGATO_GPU_SYSFS`. Start a private compositor inside the sandbox. Legato clears the inherited display and supplies no desktop, input or audio sockets.
- **Gate** requires the operator's status service. Use `"$LEGATO_GATE" status` and wrap foreground jobs with commands such as `"$LEGATO_GATE" run --engine --suite shared -- ./run-test`. Connect all host and agent runners to the same gate. Treat a failed status check as a stop signal. Direct Flatpak launches check play state but do not reserve slots.

If a required mount is missing the agent cannot start. A stricter inner sandbox may also block namespace creation or the status socket. Keep the outer Legato sandbox in place. See the [configuration reference](/legato/reference/configuration/) for the fields.

## Scratch space

Each agent's `/tmp`, its home folder and a reviewer's throwaway layer are folders on disk, not in memory: `<data_dir>/sandbox/<execution>/`, readable only by you. A build cache an agent puts in `/tmp` uses disk space, not the memory the build needs. Legato removes the folder when the agent ends, however it ends, and sweeps the folders of agents that ended while it was not running. Folders of agents that are still running are never touched, and no agent sees another's.

To keep scratch elsewhere, on a bigger disk say:

```yaml
agents:
  sandbox:
    scratch_dir: /mnt/big/legato-scratch
```

Nothing limits how much an agent writes there, so a runaway agent can fill that disk.

## Docker in the sandbox

The sandbox hides your Docker and Podman sockets. A Docker socket is root on your machine when the daemon runs as root: any container could mount `~/.ssh`, which would undo the sandbox. To let sandboxed agents run containers anyway, such as a project's development stack with `docker compose`, turn on Legato's filtered Docker socket:

```yaml
agents:
  sandbox:
    enabled: true
    docker:
      enabled: true
      cap_add: [SYS_PTRACE]   # capabilities containers may add; none by default
      publish: loopback       # published ports bind 127.0.0.1 (the default), or any
```

Restart Legato. Each sandboxed agent then gets a Docker socket of its own, with `DOCKER_HOST` set to it. Legato passes what the agent asks to your Docker daemon (your `DOCKER_HOST`, else your Docker context, else `/var/run/docker.sock`; `agents.sandbox.docker.host` names another), but only what keeps within the agent's sandbox:

- **Its own things.** Every container, network and volume the agent makes is labelled with its run (`legato.execution`). `docker ps`, `docker network ls`, `docker volume ls`, events and prunes show it only its own. Inspecting, starting, stopping, removing, `exec`, logs, `cp` and joining a network work only on its own. Two agents can run stacks side by side without seeing each other's, as long as their compose project names and published ports differ.
- **Only what its sandbox sees.** A bind mount (`-v`, `--mount type=bind`, a volume that binds a folder, `--volumes-from`) may name only a path the agent's sandbox shows, with no more access: something it sees read-only is mounted read-only, and anything hidden is refused, `~/.ssh` and the Docker socket among them. Links are resolved on the host first, so a link in the worktree to `~/.ssh` is refused too. The sandbox's `/tmp` and home are its own scratch folders, so a container mounting them gets those. Folders given as [resources](/legato/agent-tools/resources/), including [resources for a repository](/legato/agent-tools/resources/#resources-for-a-repository), can be mounted into the agent's containers at the same access.
- **Nothing that is root on your machine.** Refused: `--privileged`, devices and GPUs, `--cap-add` beyond `cap_add`, the host's network, PID, IPC, UTS, user or cgroup namespace, another agent's container's namespace, security options that turn off seccomp, AppArmor or SELinux, a cgroup parent, sysctls that are not per container, other runtimes, and `systempaths=unconfined`. A build on the host network is refused, unless you [allow the host network](#the-host-network-for-one-agent) for that agent. Swarm, services, secrets, configs and nodes are refused, and so is installing, enabling or changing a plugin; the agent sees no plugins.
- **Shared images.** Pulling, building and listing images work as usual. An agent may remove only images it built.
- **Ports.** Published ports bind `127.0.0.1` unless `publish` is `any`. Agents share your network, so they reach their own services there.

A refusal reads like any Docker error and starts with `legato:`, so the agent sees why:

```text
docker: Error response from daemon: legato: privileged containers are not allowed: they are root on the host
```

Something the agent cannot see is not refused: it is missing, in Docker's own words, whether it never existed, was removed, or belongs to another agent or to you. Tools that check whether a container exists behave as they do outside the sandbox, and `docker inspect` of a name that is nowhere ends in `No such object`:

```text
Error response from daemon: No such container: dev-cosmos-1
```

One thing still tells an agent that a hidden name is taken: making a container, network or volume with a name that another agent's or yours already has fails with Docker's name-conflict error, which may give the other container's ID, and a container that names a volume of someone else's is refused. The agent can do nothing with either. Give each agent's stack its own compose project name and the names do not meet.

When the agent ends, however it ends, Legato removes its containers, networks and volumes. Reloading an agent starts a new run, so its containers go too; start the stack again after a reload. Things left by an agent that ended while Legato was not running are removed when Legato next checks its agents. Another Legato's containers are never touched.

Agents run without the sandbox, and your own shells, are unchanged: they use Docker exactly as before, with nothing filtered.

### The host network for one agent

Some stacks need a container on the host's network, such as a headless browser that must open a server listening only on `127.0.0.1`. You can allow that for one agent. It is off for every agent unless you turn it on, and it does not carry over to other agents.

- **Web UI**: tick **Allow the host network for its containers** in the spawn dialog (shown when Docker in the sandbox is on). It is unticked each time.
- **TUI**: press `ctrl+n` in the spawn overlay.
- **API**: send `"docker_host_network": true` to `POST /api/agents/spawn` or `POST /api/tasks/{id}/agent`.
- **A running agent**: in the web UI, choose **Reload with host network** (or **Reload without host network**) in the agent's **More actions** menu or its right-click menu in the sidebar, or send `{"docker_host_network": true}` (or `false`) to `POST /api/agents/{task_id}/restart`. Legato reloads the agent in a new run, resuming its conversation, and tells it. The agent's containers are removed with the old run, so turning the option off leaves no container on the host network. The agent starts its stack again.

The choice stays with the agent when you reload it or resume it after Legato restarts. Such an agent is marked **host network** in the web UI, and with `⇄` beside its ID and **host network** over its terminal in the TUI. Legato's log has a line for each container or build the agent starts on the host network.

It is refused, not silently ignored, for an agent outside the sandbox, when Docker in the sandbox is off, and for [the Reeve](/legato/using/reeve/), swarm agents and workflow agents. The web UI does not offer **Reload with host network** for a workflow's agent, and a reload that asks for it is refused before the agent stops. For the Reeve, starting an agent with it, or changing it for a running agent, is a risky change.

### The host network for a repository's agents

When every agent in one repository needs it, name the repository instead of ticking it each time:

```yaml
agents:
  sandbox:
    docker:
      enabled: true
      host_network_repos:
        - autopilot-dev/autopilot
```

Each agent that works in that repository then starts with the host network for its containers: an agent in a fresh clone of it, in any checkout or worktree whose `origin` is that repository, or on a card whose code context names it. Workflow agents get it too, which they cannot ask for one by one, and so do unattended agents and agents Legato starts in a named slot. Agents in any other repository do not. The repository is found as for [repository resources](/legato/agent-tools/resources/), and written as `owner/name` or as a Git remote address. Restart Legato after changing the list. For the Reeve, changing it is a risky change, as changing a clone hook is.

It is a default, not a request: where it cannot apply, the agent starts without it instead of being refused. The Reeve, swarm agents, blind and read-only agents, eval trials, agents outside the sandbox, and every agent while Docker in the sandbox is off never get it from the list. The agent is marked **host network** as above, and **Reload without host network** takes it away from that run; the next reload or restart of the agent gives it back while the repository is listed.

**What it weakens.** The sandbox already shares your network, so the agent's own processes reach your loopback services: Legato's web API, its credential proxy, other agents' published ports, and anything else listening on `127.0.0.1`. A container on the host network reaches the same services, because it is no longer on a network of its own. With `publish: loopback`, ports a host-network container listens on are not published. They are open on every address the container binds, as they would be for a program the agent runs itself.

What it adds is the container's own root user, inside your network. With a rootful daemon (Docker as root), that root user could read the traffic on your machine, including Legato's token on loopback. It could also take ports below 1024, or change your interfaces, routes and firewall. Legato blocks these:

- It drops `NET_RAW` and `NET_BIND_SERVICE` from every host-network container.
- It refuses `--cap-add NET_ADMIN`, `NET_RAW` or `NET_BIND_SERVICE` on one, even when `cap_add` lists it.
- It refuses `net.*` sysctls on one, because they would change your machine's network settings, not the container's.

A repository in `host_network_repos` weakens this for every agent that works in it, workflow agents included, and so for anything those agents are asked to do: a ticket, a pull request or a page they read could lead one to start such a container. Name only repositories whose stack needs it, and prefer a rootless daemon for them.

With a rootless daemon (rootless Docker, or Podman as your user), the container's root user is only your user, and its capabilities do not apply to your network. Dropping them changes nothing there. On either kind of daemon, everything else stays refused, and so do the host's PID, IPC, UTS, user and cgroup namespaces.

:::tip
Run Docker rootless if you can. The filtered socket is the wall, but if anything ever got past it, a rootless daemon gives away only your user, not root. Point `agents.sandbox.docker.host` at the rootless socket (`unix:///run/user/1000/docker.sock`); Podman's socket works too.
:::

Private registries need a login, and `~/.docker` stays hidden, so agents can pull only public images for now.

## Clone hooks run outside the sandbox

A [clone hook](/legato/integrations/yggdrasil/#clone-hooks) is a script you set for a repository in Settings › Repositories › Fresh clones. **It runs on this machine, as you, outside the sandbox**, so it can reach your secrets and put files such as `.env.local` into a fresh clone before the agent starts.

Legato keeps that path narrow:

- Only you set a hook, in Legato's settings. A file in the repository never names one, so a branch cannot choose what runs. For the Reeve, changing a hook is risky.
- The hook never runs in the clone. It runs in an empty folder of its own, and Legato copies the files it writes there into the clone. A link a branch committed is replaced, not written through, and Legato refuses any file that git would commit.
- What the hook prints can hold a secret. It is kept only for you, in Agent info and on the Remote page; never in a note, Legato's log or anything the agent reads.
- An agent cannot run a hook. It asks you, and you run it again from Agent info or with `legato clone hook`.

Do not run the repository's own scripts (`./dev init`, `npm install`) from a hook: a branch can change them. Put those in the repository's `.legato.toml`, which runs in the sandbox.

## Run one agent outside

You can start one agent without the sandbox:

- **Web UI**: tick **Run without sandbox** in the spawn dialog. It is unticked each time.
- **TUI**: press `ctrl+u` in the spawn overlay.
- **API**: send `"sandbox": false` to `POST /api/agents/spawn` or `POST /api/tasks/{id}/agent`.

Such an agent is marked unsandboxed, in the web UI and in the TUI's agents view. Swarm and workflow agents always run in the sandbox, and so does [the Reeve](/legato/using/reeve/), which cannot be started or moved out of it. The Reeve gets its own folder, `~/.local/state/legato/reeve`, read-write. Its engram's store is inside that folder, and its sandbox has the engram binary first on `PATH`, read-only, as for any agent started as an engram.

To move a running agent, press `U` in the TUI's agents view, or in the web UI choose **Reload without sandbox** (or **Reload in sandbox**) in the agent's **More actions** menu or its right-click menu in the sidebar. Legato restarts it on the other side of the sandbox, resuming its conversation. **Reload agent** keeps whichever side the agent is on. Legato tells the agent that the sandbox was added or removed, and the web UI shows that as a message from Legato.

## Blind agents

A goldfish critic of the [refine workflow](/legato/using/workflows/#refining-an-artifact-refine) runs **blind**: it sees the artifact it is given and nothing else. Legato enforces that, so it never depends on the agent following its prompt:

- It runs only in the sandbox; with the sandbox off, it is refused.
- Its working folder holds the artifact alone. It gets no resources, `agents.sandbox.mounts`, pasted images, skills, managed hooks or credentials.
- Of its agent tool's own state it sees only the login and settings, without your MCP servers, so it cannot read your other conversations or reach your other tools. This holds for Claude Code and Codex. Chimera runs blind too, but still sees its own state folders, where its other conversations are: Legato cannot hide them yet. It still gets none of your skills, commands or agents.
- It sees a repository only when the workflow gives it one, read-only.
- Legato's tools offer it nothing but showing what it made, and it can run no `legato` command but completing its step. Other agents never see it as a peer.

## On macOS

On a Mac, Legato builds the sandbox with Seatbelt (`sandbox-exec`), which comes with macOS. `agents.sandbox.backend` is `auto`, which means `bwrap` on Linux and `seatbelt` on macOS. The agent sees and is refused the same things as on Linux, and some work differently:

- **Claude Code needs a token.** The sandbox keeps agents out of your Keychain, which is where Claude Code keeps its login on a Mac. Give sandboxed Claude Code agents a long-lived token instead:

  ```bash
  claude setup-token                    # prints a token
  legato secret add claude-token        # paste it
  ```

  ```yaml
  agents:
    sandbox:
      enabled: true
      claude_token: legato://claude-token
  ```

  Without it, starting a Claude Code agent in the sandbox fails and says so. An `ANTHROPIC_API_KEY` in the agent's environment works too. Codex keeps its login in a file and needs nothing. `legato doctor` checks both.
- **The home is a scratch folder.** `HOME` is the agent's own scratch home, which holds links to what it may see (`~/.claude`, `~/.codex`, your toolchains). Your real home is refused, whatever its path. `TMPDIR` is the agent's own; `/tmp` is read-only. Claude Code keeps its shell's working files under `/tmp` whatever `TMPDIR` says, so Legato also points `CLAUDE_CODE_TMPDIR` at the agent's own folder.
- **Throwaway checkouts are APFS clones.** A reviewer's throwaway checkout is a copy-on-write clone of the checkout, made in an instant, which it may change; your checkout stays read-only.
- **Claude Code's and Codex's own sandboxes are off inside.** Seatbelt sandboxes cannot be nested, so Legato starts them with their own sandbox turned off. Legato's is the one that holds.

Limits on macOS:

- An agent can see the other processes on your Mac, with their arguments and environment. Do not keep secrets in a command line or in another program's environment.
- `ps` does not work inside.
- Folders outside your home, such as `/opt/homebrew` and `/Applications`, are readable, as they are on Linux.
- Legato's `gh` and `ssh` wrappers come first on `PATH`; a program run by its full path, such as `/opt/homebrew/bin/gh`, is the real one, which has no login inside.

## Limits

- What two sandboxes share is what both are given from your machine. Claude Code agents on the same account share its configuration and sessions, except a [blind agent](#blind-agents). A named Claude account gets only its selected state; other configured accounts and the default login are hidden, including through parent-directory mounts. Codex agents share `~/.codex`, with each other's sessions in it.
- A global hook of your agent tool that runs a program outside the mounts fails on every tool call. Add its folder with `agents.sandbox.mounts`, or remove the hook.
- Inside Legato's sandbox, Legato drops Chimera's own `--sandbox` flags. Chimera's sandbox is a container, and the container socket it needs would undo Legato's. This is so even with [Docker in the sandbox](#docker-in-the-sandbox) on.
- With Docker in the sandbox, BuildKit's own settings for a build sent over its session (`docker buildx`, `compose build`) are applied by the Docker daemon, not by Legato. The daemon refuses insecure builds unless you allow them in its configuration; do not.
- An agent that is running does not see a new SSH socket until it is reloaded, for example after another Legato on the machine takes over serving the credential channels.
- bubblewrap runs on Linux only; on macOS Legato uses Seatbelt (see [On macOS](#on-macos)).

For how the sandbox is built, see [`docs/ai/sandbox.md`](https://github.com/cpave3/legato/blob/main/docs/ai/sandbox.md).
