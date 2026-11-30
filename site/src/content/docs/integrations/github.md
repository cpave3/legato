---
title: GitHub and pull requests
description: See each task's pull request, with its CI, reviews and comments, on the board.
sidebar:
  order: 20
---

Legato finds the GitHub pull requests for each task and shows their state on the card: whether CI passes, whether the review approved it or asked for changes, and how many comments it has. It works for local tasks and Jira tasks alike. Pull request tracking only reads from GitHub. It never comments, approves, merges or pushes. (A Legato that runs [review passes](/legato/using/review-passes/) does post reviews, as a GitHub App of its own; and a review loop run with `ready: true` marks its approved draft pull requests ready for review, as your GitHub App, from Legato itself: see [Reviewing pull requests: review-loop](/legato/using/workflows/#reviewing-pull-requests-review-loop).)

## Set it up

Legato needs a GitHub token that can read your repositories. The easiest way is the GitHub CLI:

```bash
gh auth login
gh auth status
```

With the default settings, Legato runs `gh auth token` once at start and keeps the token in memory. It never writes the token anywhere.

```yaml
github:
  auth: auto        # auto, gh or token
  # token: ${LEGATO_GITHUB_TOKEN}
  poll_interval_seconds: 600
  resolved_poll_interval_seconds: 600
```

| Setting | What it does | Default |
| --- | --- | --- |
| `github.auth` | `auto` uses `github.token` when it is set and `gh auth token` when it is not. `gh` always uses the GitHub CLI. `token` always uses `github.token`. | `auto` |
| `github.token` | A token to use instead of the GitHub CLI's. Required with `auth: token`. | none |
| `github.poll_interval_seconds` | Seconds between searches for the pull request of tasks that have none yet. | `600` |
| `github.resolved_poll_interval_seconds` | Seconds between refreshes of pull requests Legato already found. | `600` |

To check that your token can see a private repository, run `gh repo view OWNER/REPO`.

:::note
Your token may be allowed to write. Legato still only reads: it refuses to send any GitHub request that is not a read, before the request leaves your machine.
:::

## How Legato finds a pull request

A task can have several pull requests: one for each branch of a stack, such as the stack an agent builds with [Staccato](/legato/integrations/staccato/) in a job clone. Legato keeps a list of the task's branches, in stack order from the bottom, and finds the pull request of each.

To find a task's pull requests, Legato first needs to know the task's repository, and if it can, its branch and commit. Legato calls this the task's code context. It learns it from, in this order of trust:

1. What you set by hand (`p`, `legato task link`, `legato task github context`). Legato never overwrites it.
2. The task's [Yggdrasil worktree](/legato/integrations/yggdrasil/).
3. The directory you start the task's agent in.
4. Your `repositories` list, when exactly one repository there names the task's Jira project or workspace.
5. A branch whose name holds the task's key, once Legato knows the repository.

Your `repositories` list ties repositories to Jira projects and workspaces:

```yaml
repositories:
  - name: legato
    repo: cpave3/legato
    primary_dir: /home/me/Projects/legato
    base_branch: main
    jira_projects: [LEG]
    workspaces: [Legato]
```

A task's branches come from:

- the branch of its code context;
- the Staccato stack Legato recorded for each of the task's job clones, in stack order;
- the branches a worker reports for a task you [handed off](/legato/using/handoff/#pull-requests-while-away), in stack order. Legato looks for a new branch's pull request at once, without waiting for the next poll;
- the branches the task's agent pushes under `legato/` and those it opens a pull request from, through Legato's [GitHub credential](/legato/security/credential-broker/): with `gh pr create`, `gh api`, or the REST API. Legato looks for the pull request at once, so a card, an Attention item or a [review loop](/legato/using/review-passes/) started a moment after the agent opens it already sees it;
- the branch the task's agent has checked out. While the agent runs, when it moves its checkout to another branch the task follows it on the next poll or push, and keeps the old branch. A directory or job clone left by an agent that ended is not followed, since another task's agent may use it next. Legato never moves a repository or branch you linked yourself.

On each poll, Legato fetches each repository's recent pull requests once. It gives each of the task's branches the pull request whose head is that branch in that repository. When none of the task's branches has a pull request, Legato looks for one by:

1. The task's exact head commit.
2. A branch that contains the task's key or ticket key.

When several branches contain the key and their pull requests form one stack, each based on the branch of the one before, Legato takes them all, in stack order. Otherwise it links none and says the match is ambiguous. Legato never links by title, or by a default branch. A task with no repository and no branches is left alone.

Legato fetches only the 100 newest pull requests of a repository, so it does not find a pull request older than those.

## Link a pull request yourself

On the board, press `p`, type the repository as `owner/repo` and the PR number, and press `enter`. Legato shows the PR's title, branch and state. Press `y` to link it. A pull request you link stays linked until you rediscover it.

From a shell, link a branch to a task:

```bash
legato task link <task-id> --branch feature/login --repo owner/repo
```

`--branch` defaults to the current Git branch, and `--sha` records the head commit. To remove the link and the code context, run `legato task unlink <task-id>`. Hooks such as [Staccato's](/legato/integrations/staccato/) use these commands.

To set a task's repository and branch without linking:

```bash
legato task github context <task-id> --repo owner/repo --branch feature/task
```

## Refresh and rediscover

| Action | Board key | Command |
| --- | --- | --- |
| Fetch the task's linked PRs again | `ctrl+r` | `legato task github refresh <task-id>` |
| Forget the task's PRs and match every branch again, keeping the code context | `ctrl+p` | `legato task github rediscover <task-id>` |
| Sync Jira and GitHub now | `r` | |

The web UI's task detail has the same refresh and rediscover buttons, and shows the task's repository and branch.

## What the card shows

A card with a pull request says where it stands on GitHub, how many comments it has, and when Legato read that (`as of 2 min ago`). Every page says the same: the board, the task panel, Shipping, Attention, a run's page, the TUI and the Reeve. It is GitHub's word for the pull request's newest commit:

- **Ready to merge**: GitHub would let you merge it now. Its checks are done and pass (or fail on its base branch too), it has the reviews its base branch requires, it has no conflicts and is not a draft.
- **Draft**, **Conflicts**, **Changes requested**, **Behind its base**.
- **CI failing: web**, with the checks that fail. A check that fails on the base branch too is only noted (**Also failing on main: docs**).
- **Checks running (E2E)**, with the checks that have not finished.
- **Check cancelled: go**: a required check was cancelled. Re-run it.
- **Blocked: needs a required review**, or **Blocked by branch protection** when GitHub does not say why.
- **New commits: not read yet**: an agent pushed, and Legato has not read the new commit's checks.
- **Merged**, or **Closed, not merged**.

When several hold, all are listed, worst first. Legato reads a pull request whose checks run about once a minute, and a refresh on any page refreshes it on all of them.

A card with several pull requests lists each by number with its own state, in stack order from the bottom: `#11 ✗ CI failing: go · #12 Draft`. Legato works the order out from each pull request's base branch, so the bottom of a stack comes first even when it was found last, and merged layers stay at the bottom. In the web UI each has a line of its own on the card, with where it stands, and the task panel and task detail list them all with links.

The task detail view shows the repository and branch, and says when Legato found no match, found more than one, or could not reach GitHub. `legato task show <task-id> --format json` lists the task's branches under `tracked_branches` and its pull requests under `pull_requests`, both in stack order.

Each pull request that is not a draft and is still open appears in [Attention](/legato/using/attention/) under **Merge blockers** when something stands in its way until someone acts: CI fails, it needs a required review, a reviewer asked for changes, it conflicts with its base or is behind it, a required check was cancelled, or branch protection blocks it. A stack with two such pull requests has two items.

## Agents and GitHub

The token on this page is Legato's own, for reading pull requests. Your agents' GitHub access, for cloning, pushing and opening pull requests, is separate. See [Setting up credentials](/legato/security/credentials-setup/).
