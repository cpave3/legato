---
title: How credentials reach agents
description: How Legato lets agents use SSH keys, API keys and GitHub without holding them, under rules you set and approvals you give.
sidebar:
  order: 20
---

Legato holds credentials for your agents, so you never paste a secret into an agent's prompt, environment or files. An agent uses a key through Legato. Your rules decide whether a use goes ahead at once, after you approve it, or never. Legato records every request, decision and use.

To set it up on a machine, follow [Set up credentials on a host](/legato/security/credentials-setup/). This page explains how it works.

## How an agent gets a credential

Each credential reaches agents through one channel. Most channels keep the secret in Legato: the agent can use it, but cannot read it.

| Credential | The agent gets | The agent sees the secret |
| --- | --- | --- |
| An SSH key | An SSH agent socket of its own. Legato signs each login you allow. | No |
| An API key with a proxied profile (`elevenlabs`, `api-key`, `jira`, `confluence`) | A placeholder key and the address of Legato's proxy. Legato puts the real key into each request it allows. | No |
| GitHub, through a GitHub App you create | Short-lived tokens for one repository, given to `git` and `gh`. Pushes go through Legato's proxy. | Read tokens only |
| An Azure app's client secret (profile `azure`) | In Legato's sandbox, an `az` already signed in as the app, after you allow it | Only `az login` gets it |
| Any other secret (profile `secret`) | The value, through `legato credential exec`, after you allow it | Yes |

### SSH keys

Every agent session gets its own SSH agent socket in `SSH_AUTH_SOCK`. It lists only the keys of your `ssh` credentials, and signs a login only for the session it belongs to. The agent runs `ssh` and `git` as usual. When a login needs your approval, `ssh` waits for you.

The socket keeps working when Legato restarts: the new Legato serves it again at the same path, inside the sandbox too. If it cannot, Attention names the agent and tells you to reload it. A sandboxed agent that an older Legato started needs that reload once, after you upgrade to a Legato that keeps the socket through restarts.

Legato names the host by the key the server proves it holds, looked up in your `known_hosts`, so a rule can allow `ssh://deploy@build-box` and nothing else.

### API keys through the proxy

When a session starts, Legato gives it a placeholder key and a base address for each proxied credential, for example `ELEVENLABS_API_KEY` and `ELEVENLABS_BASE_URL`. The agent sends plain requests to Legato's proxy on a loopback port. Legato checks each request against your rules, swaps the placeholder for the real key, and sends the request on to the real service over TLS. A placeholder works only for its credential and only while its session runs. The proxy keeps its port when Legato restarts, so a running agent's base address keeps working.

A tool can use the proxy only when it lets you set its base address.

### GitHub

With a `github` credential, Legato acts as a GitHub App you create:

- `git` fetches with read tokens for the one repository it asks for.
- `git push` goes through Legato's proxy. Legato reads which branches the push changes, checks each against your rules, and pushes with a token it makes for that push and then revokes. The agent never holds a token that can write code.
- `gh` runs through a wrapper that asks Legato for a token for the command: a read token, or a token for pull requests or issues once you allow it. Legato keeps the wrapper first on `PATH` in the agent's zsh and bash, after your own startup files have run, so a `gh` that Homebrew or your profile puts first is not used, and the tools your profile sets up (mise, say) still are. In fish, or an interactive bash, a profile that puts another `gh` first still wins; that `gh` gets "Bad credentials".
- Opening a pull request is decided for the branch it is opened from: a draft (`gh pr create --draft`, or the API with `"draft": true`) is `pr.create-draft`, and one ready for review (`gh pr create` without `--draft`, or the API) is `pr.create`. Under the shipped rules both are allowed once a session on `legato/` branches, and need your signed approval on others. Other pull request commands (`gh pr edit`, `comment`, `review`, ...) are `pr.write` on the repository.
- A push whose new commits change a file under `.github/workflows/` is `git.push-workflows`, not `git.push`. Legato reads each push against its own copy of the repository to tell, and pushes it with a token that may also change workflows. A workflow runs with the repository's secrets once it is pushed, so a grant for ordinary pushes to a branch does not cover it: under the shipped rules it is asked for once a session on `legato/` branches, apart from other pushes, and needs your signed approval on others. The approval lists the workflow files the push changes. When your GitHub App has no **Workflows** permission, Legato refuses the push before asking you, and tells the agent which permission to add and where. If Legato cannot read a push, it goes as an ordinary push, and GitHub refuses a workflow change in it.
- Pushes to the default branch, pushes of tags and branch deletions are refused by default.

### Pull requests: drafts or ready

The [`pull_requests` rules](/legato/reference/configuration/#pull-requests) say, by repository or pattern, how agents open pull requests. Set them in Settings › Repositories › Pull requests. The broker follows them:

- `draft`: a pull request that is not a draft (`pr.create`) is refused at once, without asking you, with a reason that names the setting and says to use `gh pr create --draft`. Drafts are decided as usual.
- `ready` or `agent`: nothing more is refused. A [handed-off task](#handed-off-tasks) may also open pull requests that are not drafts from its own branches without asking.
- No rule: as before.

Your credential's rules still come first: a rule that refuses `pr.create` refuses it whatever the mode, and a credential with its own `policy` needs a rule for `pr.create` before a ready pull request can be opened at all.

### The reviewer App

Review passes post as a second GitHub App, the reviewer, so that its approval counts toward branch protection. Its credential uses the `github-reviewer` profile, which is Legato's own: no agent is ever given it, whatever it asks, and Legato uses it only on its own side, with a token made for each post and revoked after it. See [Setting up credentials](/legato/security/credentials-setup/).

### Azure

With an `azure` credential, `az` in a sandboxed agent signs itself in as an app you register in Microsoft Entra. Give the app only the roles the agent needs, such as Reader:

```yaml
credentials:
  - name: azure-reader
    secret: legato://azure-reader-secret     # the app's client secret
    profile: azure
    settings:
      client_id: b4c42806-dfd5-4a59-b6d3-6ae1c96d2166   # the app (client) ID
      tenant_id: 7948632d-756d-40b1-8af2-1b9ca8b344b1   # the tenant (directory) ID
```

In Legato's sandbox, `az` is Legato's wrapper. The first `az` command that needs an account signs in as the app, with `az login --service-principal`, and then runs. The client secret goes to that `az login` alone. The account is kept in the sandbox's own `~/.azure`, which goes when the agent ends, so the next agent signs in again. `az login`, `az logout`, `az version` and help run as they are.

The sign-in is a `read` of the credential, so your rules apply. By default you are asked once per agent session. While you decide, `az` waits up to a minute. Then it stops with a message that tells the agent to run the command again after you approve.

Outside the sandbox nothing changes: `az` is your own, with your own `~/.azure`, in your shell and in an agent that runs unsandboxed. Legato does not sign that `az` in, because it would replace your own login. If you configure several `azure` credentials, the sandbox's `az` signs in with the first.

### Jira

With a `jira` credential, agents can search and read your Jira Cloud site through Legato's proxy. Use it when an agent must judge whether a ticket already exists before it raises one. If you have [set up the Jira integration](/legato/integrations/jira/), the credential needs only its token:

```yaml
credentials:
  - name: jira
    profile: jira
    secret: legato://jira-api-token     # the token the Jira integration already uses
```

The credential signs in to `jira.base_url` as `jira.email`. To use another site or account, set `settings.upstream` and `settings.username` on the credential. You can also add the credential in the `credentials` settings list instead of `config.yaml`, and change it there while Legato runs (see [Changing a credential](#changing-a-credential)).

The agent gets `JIRA_BASE_URL`, `JIRA_EMAIL` and `JIRA_API_TOKEN`, after the credential's name in capitals. `JIRA_API_TOKEN` is a placeholder, not your token. The agent sends it as the password of HTTP Basic, for example `curl -u "$JIRA_EMAIL:$JIRA_API_TOKEN" "$JIRA_BASE_URL/rest/api/3/search/jql?jql=project%3DAG"`. Legato signs each request it allows with the real token.

| Operation | What it covers | Default rule |
| --- | --- | --- |
| `search` | JQL search, the issue picker | `auto` |
| `read` | An issue with its comments and transitions, and any other `GET` (projects, issue types, fields) | `auto` |
| `comment` | Adding a comment to an issue | `request` |
| `create` | Creating issues. The agent must name the project by key, so a rule can name `example.atlassian.net/project/AG`, after your site's host. | `request` |
| `transition` | Moving an issue to another status | `request` |
| `write` | Anything else that changes Jira. A write to an issue (an edit, a delete, a worklog) is named as a read of it is, `example.atlassian.net/issue/AG-12`, so one rule can name `example.atlassian.net/issue/**` for both. | `request` |

A rule you wrote against the path of an issue write (`example.atlassian.net/rest/api/3/issue/**`) no longer matches it: name `example.atlassian.net/issue/**` instead.

To let agents read and never write, replace the default rules:

```yaml
    policy:
      - { operation: [search, read], approve: auto }
      - { operation: [comment, create, transition, write], approve: deny }
```

Only Jira Cloud with an email and API token is supported. Jira Data Center tokens and OAuth apps are not.

A shadow run's agent (see [Evals](/legato/using/evals/#shadow-agents)) reads Jira only when the rule for `search` or `read` is `auto`, as the default rules are. Under a rule that asks, Legato refuses the read without asking you, and the run says so. Whether to change that rule is your call.

### Confluence

With a `confluence` credential, agents can read and search your Confluence Cloud pages through Legato's proxy, for example to read a spec page before they raise a Jira ticket from it. It is a credential of its own, so Confluence and Jira keep separate rules. Atlassian Cloud serves Confluence on your Jira site, to the same account and token, so with the [Jira integration](/legato/integrations/jira/) set up it needs only the token:

```yaml
credentials:
  - name: confluence
    profile: confluence
    secret: legato://jira-api-token     # the token the Jira integration already uses
```

As with `jira`, the credential signs in to `jira.base_url` as `jira.email` unless you set `settings.upstream` and `settings.username`. The token must be a classic API token, which has no scopes, or a scoped one that includes Confluence's read scopes. A token scoped to Jira alone gets `401` from Confluence.

The agent gets `CONFLUENCE_BASE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_API_TOKEN`, after the credential's name in capitals; `CONFLUENCE_API_TOKEN` is a placeholder. A page's link names its ID (`/wiki/spaces/AGENTX/pages/941359136/...`), and the agent reads it with `curl -u "$CONFLUENCE_EMAIL:$CONFLUENCE_API_TOKEN" "$CONFLUENCE_BASE_URL/wiki/api/v2/pages/941359136?body-format=storage"`.

| Operation | What it covers | Default rule |
| --- | --- | --- |
| `search` | CQL search (`/wiki/rest/api/search`, `/wiki/rest/api/content/search`) | `auto` |
| `read` | A page with its children, labels and versions, and any other `GET` of the REST API (spaces, content) | `auto` |
| `write` | Anything else: a change to Confluence, or a request outside its REST API | `request` |

To let agents read and never write, replace the default rules:

```yaml
    policy:
      - { operation: [search, read], approve: auto }
      - { operation: [write], approve: deny }
```

### Secrets handed over

For a credential with the `secret` profile, the agent runs one command with the value in an environment variable:

```bash
legato credential exec openai --env OPENAI_API_KEY -- ./script.sh
```

The value never passes through the agent's own output. `legato credential get <name>` prints it. Both check the use against your rules first, and wait for you when they need to. Neither gives the value of a credential that agents use through the proxy or the SSH agent (`elevenlabs`, `api-key`, `jira`, `confluence`, `github`, `ssh`), whatever your rules allow: that would let the agent go around the proxy's checks.

## Asking for access

An agent can ask for a scope ahead of time with Legato's `request_access` tool, or with `legato credential request`. More often it simply uses the channel: an SSH login, a request to the proxy, a push. Legato then checks the use against the rules.

Agents are told about each credential and how to use it when they start. They are told to wait for your decision, and never to look for another way in.

## Rules

Each credential has rules. A rule names an operation, a resource (a pattern, where `**` matches across `/`) and how to decide:

| `approve` | You are asked | The grant lasts |
| --- | --- | --- |
| `auto` | never | until the agent ends |
| `session` | once | until the agent ends |
| `window` | once | the rule's `window`, such as `30m` |
| `request` | for each use | one use |
| `deny` | never; the use is refused | — |

When several rules match, the most specific one decides. A use that no rule matches is refused. Each profile comes with sensible default rules, and `policy` replaces them:

```yaml
credentials:
  - name: elevenlabs
    secret: legato://elevenlabs-key
    profile: elevenlabs
    policy:
      - { operation: tts.speak, approve: auto, limit: { characters: 20000/day } }
      - { operation: tts.speak, approve: window, window: 1h }   # past the limit
```

A `limit` counts requests, bytes or characters per minute, hour, day or week. When a use would pass the limit, the next matching rule decides instead: above, speech is automatic up to 20,000 characters a day, then needs your approval once an hour. Counts survive a restart.

See the [configuration reference](/legato/reference/configuration/) for every credential setting.

### Agents of eval trials

An agent that an [eval](/legato/using/evals/) starts (a shadow run's, or a pure trial's) never asks you. It can use a credential only to read (operations such as `read`, `search`, `git.read` and `api.read`), and only where the rule is `auto`. Everything else is refused at once: a write or a push whatever its rule, an SSH login, and a read whose rule would ask. Each refusal is in the audit log and in the run's trace, and none shows in Attention.

The same goes for what such an agent asks of Legato itself: a Legato command or tool it may not use (a message to another agent, a post for you, a block on a card) is refused at once and recorded in the audit log under the credential `legato`.

## Grants

When you allow a use, you choose how far it goes. The approval offers the rule's mode and every stricter one: a `session` rule offers **For this session**, **For 30 minutes** and **Once**.

A grant covers what you approved, for that one agent session. It ends when its time runs out, after its one use, when the agent ends, or when you revoke it. The **Standing grants** list on the web UI's Audit page shows what agents may still do without asking, with **Revoke** on each.

### The scope of a grant

For a credential an agent uses through the proxy (`jira`, `confluence`, `api-key`, `elevenlabs`), you also choose what the grant covers:

- **This request** (the default): the resource the agent asked for, such as one Jira issue. The next issue asks again.
- **Any write** (it names the operation asked for): every resource the rule covers. That is the rule's `resource` pattern, such as `example.atlassian.net/issue/**`, or any resource of the credential when the rule names none. The agent's later writes go through without asking until the grant ends, and each is in the audit log as a use under that approval.

In the web UI the scope is a choice above the buttons. Elsewhere (the terminal, the desktop app, the phone) the wider grants are options of their own: **For this session, any write** and **For 30 minutes, any write**. **Once** has no wider form.

The wider scope never reaches past the rule you approved under:

- It covers the operation asked for only. A wide `write` grant still asks for the first `comment`.
- A rule that says `deny` still refuses.
- A more specific rule that asks more often (`request` under a `session` grant), or that needs a signed approval the grant did not have, still asks.
- A rule that asks each time (`approve: request`) offers no wider scope, since its grants last one use. The shipped `jira` and `confluence` rules ask each time for writes, so set `session` or `window` on the rule to be offered it:

  ```yaml
      policy:
        - { operation: [search, read], approve: auto }
        - { operation: [comment, create, transition, write], approve: window, window: 30m }
  ```

When you allow the wider scope, the same agent's other waiting requests that it covers are settled with it: they leave your list and go through. **Standing grants** shows such a grant as "any resource" or "any resource within" its pattern, and the audit log's grant row records the pattern, that the scope was wide, and what the agent had asked for.

GitHub grants have no wider scope: a push is approved branch by branch.

### Handed-off tasks

Handing a task off to a worker to make a change counts as your approval to push its work. When the worker starts the task's agent, it grants that session, for its GitHub credential that lists the repository:

- pushes to `legato/<task id>` and to `legato/<task id>-<a few words>`, where the task ID is the one on your main instance, and to the branch the work starts from when you [hand off a pushed branch](/legato/using/handoff/#start-from-a-pushed-branch);
- opening draft pull requests from those branches;
- when the repository's [pull request mode](#pull-requests-drafts-or-ready) on the worker is `ready` or `agent`, opening pull requests that are not drafts from those branches too.

Nothing wider. Merging, the default branch, tags and other branches are refused or ask, as for any agent, and so are pull requests that are not drafts unless the mode allows them. A handoff to find something out is granted nothing. The grant shows in **Standing grants** on the worker, recorded in the audit log as decided by the handoff, and you can revoke it there. Your rules still come first: a rule that refuses a use refuses it whatever is granted, and a credential with its own `policy` needs a rule for `pr.create-draft` before drafts can be opened at all.

The agent is told its branches are named after your main's task ID, not the worker's, that these pushes and pull requests are already allowed, and whether to open its pull requests as drafts or ready for review.

## The 60-second wait

A use that needs you waits up to 60 seconds for your decision. Decide in that time, and the use goes ahead as if nothing happened.

After 60 seconds the agent is told the request is pending, and carries on with other work or stops its turn. The approval stays open. When you decide, Legato sends the agent a message, `[legato approvals] … approved …`, and the agent tries again.

A `git push` cannot wait. Legato refuses it at once, asks you, and tells the agent to push again after your decision.

## Where you approve

An approval reaches you wherever you are:

- **Web UI**: the approval tray, at the bottom right of every page. A browser notification appears when the Legato tab is not in front.
- **Attention**: each approval is an item, with its options as actions.
- **TUI**: the key bar says how many approvals wait. Press `!` to open them: `y` allows with the first option, `1` to `9` with that option, `n` denies.
- **Phone**: with ntfy set up, each approval sends a notification that opens the Legato app on it. See [Notifications](/legato/integrations/notifications/).

The first decision counts. To deny, you can add a note that the agent reads.

## Signed approvals

Some decisions should need you in person, not just someone who has the web token. A signed approval can be allowed only with a signature from a device you enrolled:

- **A phone** running the Legato app keeps a key in its secure hardware and unlocks it with your fingerprint or PIN for each signature.
- **A security key in the [desktop app](/legato/running/desktop-app/)**, enrolled on every server the app has paired with. You touch the key to sign. On a Mac, Touch ID can be the key: you sign with your fingerprint. An [immurok](/legato/running/desktop-app/#an-immurok) can be the key too, and counts as a touch.
- **A passkey** on a computer, made in Settings › Security in the web UI. It needs a secure page: `localhost`, or HTTPS at a host name. A security key such as a YubiKey can sign with a touch alone; your browser or password manager may still ask for a PIN or fingerprint. Each decision records which it was: a touch, or a verification. An approval that needs a verification (a host command run as root, for one) refuses a touch alone. The audit log records which it was for every decision. The audit log also records every command, file edit and service action the [Reeve](/legato/using/reeve/) ran on the machine, with who approved it.

A rule asks for a signature with `signed: true`. Once you enroll any device, rules with `approve: request` ask for one by default. Adding or removing a device always needs one. Denying never does.

The TUI and Attention cannot allow a signed approval; they tell you to use your phone or passkey. The first device you enroll is accepted at once, and each later one needs a signature from an enrolled device. If you lose your phone, run `legato device reset` on the machine Legato runs on to remove every device.

## Changing a credential

A credential you add, change or remove in **Settings › Credentials** (or the Reeve does) takes effect without a restart. After each save, Settings says which of these it did:

- **It applies now, for running agents too.** A change to a credential's rules, its `secret`, or its `settings`. The next request any agent makes is decided with it. When a rule no longer gives a standing grant (you changed it to `deny`, or from `session` to `request`, or it now needs a signed approval the grant did not have), the grant ends at once and leaves **Standing grants**; a grant the new rules still give stays. A handoff's branch grant stays unless a rule now denies it.
- **Removed: it applies now.** No agent can use the credential any more, running ones included, and its grants end.
- **New agents get it now; running agents get it when they are resumed or reloaded.** A new credential. Its variables are given to an agent when it starts.
- **It applies when Legato restarts.** A changed `profile`, which changes how agents get the credential; until the restart it works as before and is marked **Restart to apply**. Further changes to that credential wait for the same restart. The first credential of a kind Legato does not yet serve (the first one through the proxy, or the first SSH key) also waits for a restart, and no agent is given it until then.

A change that is not valid, such as an unknown profile, is refused when you save it, and the credential keeps working as it was. Each change is in the audit log, with who made it; never the secret.

An edit of the `credentials` in `config.yaml` applies the same way, a couple of seconds after you save the file. See [When a change takes effect](/legato/reference/configuration/#when-a-change-takes-effect).

## The audit log

Legato records each request, grant, denial, use, refusal and revocation, with the time, the agent, the task, the credential, the operation and the resource. It never records a secret. Each row holds a hash of the row before it, so a changed or missing row shows.

- In the web UI, open **Audit** in the side rail (**More › Audit** on a phone).
- In a terminal:

  ```bash
  legato audit                 # newest first
  legato audit --credential github --limit 20
  legato audit verify          # check the chain of hashes
  ```

## Where secrets are stored

A credential's `secret` names where its value lives:

| Reference | Store |
| --- | --- |
| `legato://name` | Legato's own store, sealed with a master key. Add a value with `legato secret add <name>`. |
| `op://vault/item/field` | 1Password, read as a service account |
| `systemd-creds://name` | An encrypted credential of a systemd unit |
| `keychain://service/account` | The macOS Keychain |
| `env://NAME` | An environment variable of the Legato process |
| `file:///path` | A file that other users cannot read |

Legato reads a value when it is used, and never caches or logs it.

## What it does not stop

:::caution
Without the sandbox, an agent runs as you. It can read what you can read: Legato's configuration, the 1Password token file, `~/.ssh`, and your own `gh` login. It can undo the session's settings and push with your own keys.
:::

The broker makes the approved way the one agents use and are told to use, and it records every use. It does not make the other ways impossible. To take them away, run agents in Legato's [sandbox](/legato/security/sandbox/), which hides your credentials and Legato's own files from them.

The broker also does not filter the network. An agent can reach any service that needs no credential.
