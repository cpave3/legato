## Knowledge base

The knowledge base is a folder of Markdown pages that agents and workflows write and read: in v1, an Obsidian vault or a folder in one, outside Legato's data folder. Legato writes the pages and keeps an index of them in the database. It is not Learn's ledger, engram's memory or a task's notes. See [`GLOSSARY.md`](../../GLOSSARY.md) for the words: knowledge base, knowledge root, knowledge page, knowledge driver.

What is built: the settings, the schema, the store calls, the driver seam with the Obsidian driver, and `KnowledgeService` (`Create`, `Read`, `Configured`, `Health`, `RootKey`; LEG-835), and the agent tools `knowledge_create` and `knowledge_read` (LEG-836; see § Agent tools). Nothing deletes pages, and there are no attachments.

### Settings

Section `knowledge` of Settings (`config.SectionKnowledge`, right after Learn), all `live` and `risky` (they give agents write access to a host folder), each pinnable in `config.yaml`:

| Key | Kind | Group | Meaning |
| --- | --- | --- | --- |
| `knowledge.driver` | enum `""`, `obsidian` | On or off | empty: no knowledge base |
| `knowledge.obsidian.vault` | string | Knowledge base | the vault's folder: absolute or `~/…` (`checkKnowledgeVault`); `~/` is expanded when used |
| `knowledge.obsidian.folder` | string | Knowledge base | a folder inside the vault, relative, with no `..` and no leading `/` (`checkKnowledgeFolder`); empty: the vault |

`config.ValidateKnowledgeConfig` (called from `config.Load`) refuses a bad pinned value; the registry's `Check`s refuse one saved in the database. `driver: obsidian` with no vault is configured but unavailable, not off. The web catalog's `knowledge` section lists the group "Knowledge base" only; LEG-848 adds "Obsidian Sync" with its setting, and LEG-846 the health card.

### The seam

`service.KnowledgeDriver` (`internal/service/knowledge_driver.go`) has `Scan`, `Read`, `Create`, `Replace`, `Update` (an append) and `Health`, in the service's own types (`KnowledgeFile`, `KnowledgeChangeKey`, `KnowledgeScan`, `KnowledgeDriverHealth`). Its errors are `*KnowledgeError`, except `ErrKnowledgeUnstable` (the page changed while it was read), which the service retries. The Obsidian driver (`newObsidianDriver`) is a thin adapter of `internal/engine/obsidianvault`'s operations of the same names, with `MaxBytes` 1 MiB, and maps its errors:

| Engine error | Code |
| --- | --- |
| `*RootError` | `knowledge_unavailable` (its detail as the message, its state for `Health`) |
| `ErrNotFound` | `page_not_found` |
| `ErrUnstable` | `ErrKnowledgeUnstable` |
| `*ExistsError` | `page_exists`, with the existing real path and version |
| `*ConflictError` | `version_conflict`, with the version and the page now |
| `*NameError` | its rule: `invalid_path` or `name_too_long` |
| `*AmbiguousError` | `ambiguous_path` |
| `*TooLargeError` | `page_too_large` |

A call makes its driver from the live configuration (`KnowledgeService.root`): `knowledge_off` when the driver is empty; `knowledge_unavailable` with the message `no vault set`, or `the vault overlaps Legato's data folder` when the vault is, holds or lies inside the data folder (links resolved), or the error's text when the configuration cannot be read (`settings.Effective`). The message of `knowledge_unavailable` is the detail, verbatim, and `Health` gives the same text as its detail. The folder setting is cleaned once (`knowledgeFolder`: `./a//b/` is `a/b`), so the driver, the root key and `obsidian://` links name one folder.

`RootKey(ctx)` is the one form of the root: the vault plus the folder, `~/` expanded, absolute and clean, with links resolved on the longest prefix that exists (`resolveExisting`), so it works for a root that does not exist yet; empty with no vault. `knowledge_pages.root` and `knowledge_writes.root` hold it, and the search filter, the rescan, the gone check and the health route use it.

`Configured(ctx)` says whether a driver is set, read from the live configuration on each call: true while the vault cannot be used too, false when the configuration cannot be read. It is what lists the agent tools.

`Health(ctx)` is `KnowledgeHealth{Configured, Driver, Root, State, Detail}`: `off` (not configured); `vault_not_set` (detail `no vault set`); `invalid_folder` for a vault that overlaps the data folder; `error` with `Configured: false` when the configuration cannot be read; else the driver's state (`ok`, `vault_missing`, `invalid_folder`, `root_missing`, `not_readable`, `not_writable`).

### The page

`Create(ctx, actor, CreatePage{Title, Body, Folder, Name, Tags})` writes `Folder/Name.md` under the root. `Name` defaults to `Title`, kept as typed (NFC, no slug), with one `.md` (any case) dropped; neither gives `invalid_input`. `Folder` defaults to `general`; the vault engine makes missing sub-folders and applies the name rules. Tags lose a leading `#`, repeats (folded) are dropped keeping the first spelling, and one that is empty or that `obsidianmd` would not read as a tag is `invalid_input` naming it. No H1 is written; `Title` is only the default name.

The file is the frontmatter block, one blank line, then the body with a final newline added when it lacks one. The frontmatter is written through `obsidianmd.EditFrontmatter`:

```yaml
---
created: 2026-12-05T14:03:00
updated: 2026-12-05T14:03:00
tags:
  - ops
legato:
  created_by:
    instance: <instance ID>
    task: <task ID>
    execution: <execution ID>
    agent_tool: claude-code
    repo: owner/name
  updated_by:
    instance: <the same keys>
---
```

- `created` and `updated` are local time with no offset, plain scalars: Obsidian's own date-and-time form. `tags: []` when there are none.
- `KnowledgeActor` is an agent (`Task`, `Execution`, `AgentTool`, `Repo`) or a workflow step (`Run` set): a step's blocks are `instance`, `run`, `step`, `task` (its `RelatedTask`), `repo`, and `Task` is ignored. Empty keys are left out. `instance` is always `KnowledgeOptions.InstanceID`.
- Later edits (LEG-837) set `updated` and `legato.updated_by` only, never top-level keys of Legato's.

The result is `WrittenPage{Path, Version, URL}`: the real path, `sha256:` of the bytes on disk, and `obsidian://open?vault=<the vault folder's base name>&file=<the path from the vault's top, without .md>`, both escaped as JavaScript's `encodeURIComponent` does. The vault name is the base name after `~/` is expanded, with no links resolved; the file path includes the folder setting, cleaned.

`Read(ctx, path)` resolves the path folded (a case or NFD variant finds the page), with or without `.md`, and reads the file itself, never only the index, so a page written outside Legato reads before any scan. It retries a page that is changing 3 times, 50 ms apart, then gives `knowledge_unavailable` "the page is being written; try again". `KnowledgePageView` has the real path, version, title (the file name without `.md`), every tag's display form (frontmatter then inline), `Frontmatter` as JSON-able values (scalars tagged `!!int`, `!!float`, `!!bool`, `!!null` as numbers, booleans and null; any other scalar, timestamps included, as written) and `Body`: the text after the frontmatter without the one blank line a write puts there, so reading and writing back an unchanged page gives the same bytes. A block that does not parse, or whose aliases refer to the value holding them or expand past 10,000 values (`frontmatterJSON`), gives `Frontmatter` nil and `FrontmatterError`, with the body still after the closing delimiter. Read does not index (LEG-842 adds that).

### Locks and indexing

Each write holds this service's mutex and `<data_dir>/knowledge-write.lock`, a blocking `flock` shared by every Legato process on the data folder and never inside the vault (`lockWrites`). While it holds them, the write indexes the page it wrote through `indexPage` (`knowledge_index.go`), which LEG-839 (links) and LEG-842 (the rescan) extend rather than copy: it parses the bytes with `obsidianmd.Parse` and writes the page row, its tags, its search row and, for Legato's own writes, the `knowledge_writes` row, in one transaction (`store.UpsertKnowledgePage`). When the file was written and that transaction fails, the call is `index_failed` naming the path, and the file stays; the rescan indexes it later.

Two Legatos creating the same page at once: the lock orders them, and the second finds the page and gets `page_exists`. A create over a row whose file was deleted outside Legato keeps the row's `id` and `first_seen_at`, so links to it stay pointed at it.

### Agent tools

`knowledge_create` and `knowledge_read` (`internal/cli/mcp_knowledge.go`, `MCPOptions.Knowledge`, the interface `cli.MCPKnowledge`) are an agent's way in; [Agent tools](agent-mcp.md) has their inputs and results.

- **Wiring.** `cmd/legato/knowledge_runtime.go` (`knowledgeFor`) makes one `KnowledgeService` per process and store, over the process's `SettingsService` (`settingsFor`), with the data folder and this Legato's instance ID, read once there (`service.InstanceID`; on failure "" and a log line). The host broker (`hostBrokerDeps`, for sandboxed agents' `mcp.list` and `mcp.call`) and the unsandboxed `legato mcp serve` both pass it.
- **Listing.** `mcpTools.all()` offers both after `add_task_note` while `Configured` holds, asked on each listing; blind sessions never get them. The host lists them for every `mcp.list`, so a knowledge base saved while Legato runs serves agents started after it. An agent's tool list is fixed when its MCP server starts (the sandbox relay lists once; the unsandboxed server builds its tools once), so an agent started earlier needs a restart. With none configured a call through the broker is `unknown_tool`; configured but unreachable, the tools are listed and a call is `knowledge_unavailable`.
- **Attribution.** The actor comes from the caller's session, never its input: `Task` and `Execution` from its broker token (`BrokerCaller`, or `MCPOptions.TaskID` and `ExecutionID` unsandboxed), the caller's own task even for a swarm worker; `AgentTool` from `executions.agent_kind`, else the running agent session's `AgentKind`; `Repo` from the live job clone at the execution's working directory (`JobCloneByPath`), else the task's code-context repository, else the swarm parent's. `Run`, `Step` and `RelatedTask` stay empty: a workflow's agent writes as itself.
- **Refusals.** `<code>: <message>`, then `path: …` and `version: …` for the facts the error carries (`page_not_found` names the path asked for; `KnowledgeError.Body` is printed only for `version_conflict`). An input given empty is `invalid_input` with a `field:` line; an absent one is the schema's own error. Any other error is `internal_error: <err>`.
- **Change broadcast.** A create that succeeds sends IPC `knowledge_changed` with the caller's task; `handleIPCMessage` (and serve's forward list) publish `events.EventKnowledgeChanged` (`KnowledgeChangedPayload{TaskID}`), and the web server's `StartKnowledgeEvents` sends WebSocket `knowledge_changed` with `task_id`, for the task's activity (LEG-843).

### Schema

One migration, `20261205T125047_knowledge.sql`, holds every table the knowledge base needs; a gap found later is a migration of its own. See [Database](database.md) § Knowledge base.

### Errors

`*KnowledgeError{Code, Message, Path, Version, Body}` (`page_not_found` from `Read` carries the path asked for): `knowledge_off`, `knowledge_unavailable`, `page_exists`, `page_not_found`, `ambiguous_path`, `invalid_path`, `name_too_long`, `invalid_input`, `index_failed`, `version_conflict`, `page_too_large`. LEG-837 and LEG-840 add more.
