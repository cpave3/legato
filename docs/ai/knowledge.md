## Knowledge base

The knowledge base is a folder of Markdown pages that agents and workflows write and read: in v1, an Obsidian vault or a folder in one, outside Legato's data folder. Legato writes the pages and keeps an index of them in the database. It is not Learn's ledger, engram's memory or a task's notes. See [`GLOSSARY.md`](../../GLOSSARY.md) for the words: knowledge base, knowledge root, knowledge page, knowledge driver.

What is built: the settings, the schema, the store calls, the driver seam with the Obsidian driver, and `KnowledgeService` (`Create`, `Read`, `Configured`, `Health`, `RootKey`; LEG-835; `Search`, LEG-838; `Edit` and `Append`, LEG-837; `TaskPages`, LEG-843; `Scan`, LEG-842), the rescan loop (LEG-842; see § The rescan), and the agent tools `knowledge_create`, `knowledge_read` (LEG-836), `knowledge_search` (LEG-838), `knowledge_edit` and `knowledge_append` (LEG-837; see § Agent tools), the page rules every write applies (LEG-840; see § Page rules), a task's pages in its activity (LEG-843; see § A task's pages), links and backlinks (LEG-839; see § Links), and Obsidian Sync run by Legato on a host with no Obsidian app (LEG-848; see § Legato runs Obsidian Sync). Nothing deletes pages, and there are no attachments.

### Settings

Section `knowledge` of Settings (`config.SectionKnowledge`, right after Learn), all `live` and `risky` (they give agents write access to a host folder), each pinnable in `config.yaml`:

| Key | Kind | Group | Meaning |
| --- | --- | --- | --- |
| `knowledge.driver` | enum `""`, `obsidian` | On or off | empty: no knowledge base |
| `knowledge.obsidian.vault` | string | Knowledge base | the vault's folder: absolute or `~/…` (`checkKnowledgeVault`); `~/` is expanded when used |
| `knowledge.obsidian.folder` | string | Knowledge base | a folder inside the vault, relative, with no `..` and no leading `/` (`checkKnowledgeFolder`); empty: the vault |
| `knowledge.obsidian.run_sync` | bool, default off | Obsidian Sync | Legato runs `ob sync --continuous` for the vault (§ Legato runs Obsidian Sync) |

`config.ValidateKnowledgeConfig` (called from `config.Load`) refuses a bad pinned value; the registry's `Check`s refuse one saved in the database. `driver: obsidian` with no vault is configured but unavailable, not off. The web catalog's `knowledge` section lists the groups "Knowledge base" and "Obsidian Sync". The health card (LEG-846; § Health in Settings) sits in the lead group, beside `knowledge.driver`.

### The seam

`service.KnowledgeDriver` (`internal/service/knowledge_driver.go`) has `Scan`, `Read`, `Create`, `Replace`, `Update` (an append), `Health` and `Resolve` (a path's real spelling, `page_not_found` when nothing is there), in the service's own types (`KnowledgeFile`, `KnowledgeChangeKey`, `KnowledgeScan`, `KnowledgeDriverHealth`). Its errors are `*KnowledgeError`, except `ErrKnowledgeUnstable` (the page changed while it was read), which the service retries. The Obsidian driver (`newObsidianDriver`) is a thin adapter of `internal/engine/obsidianvault`'s operations of the same names, with `MaxBytes` 1 MiB, and maps its errors:

| Engine error | Code |
| --- | --- |
| `*RootError` | `knowledge_unavailable` (its detail as the message, its state for `Health`) |
| `ErrNotFound` | `page_not_found` |
| `ErrUnstable` | `ErrKnowledgeUnstable` |
| `*ExistsError` | `page_exists`, with the existing real path and version |
| `*ConflictError` | `version_conflict`, with the version and the page's body now (without its frontmatter, as `Read` gives it) |
| `*NameError` | its rule: `invalid_path` or `name_too_long` |
| `*AmbiguousError` | `ambiguous_path` |
| `*TooLargeError` | `page_too_large` (the service refuses a write past the limit first, with its own message; see § Page rules) |

A call makes its driver from the live configuration (`KnowledgeService.root`, through `KnowledgeOptions.Driver`, a factory `func(vault, folder string) KnowledgeDriver`, nil for the Obsidian driver; tests pass a slow or failing one): `knowledge_off` when the driver is empty; `knowledge_unavailable` with the message `no vault set`, or `the vault overlaps Legato's data folder` when the vault is, holds or lies inside the data folder (links resolved), or the error's text when the configuration cannot be read (`settings.Effective`). The message of `knowledge_unavailable` is the detail, verbatim, and `Health` gives the same text as its detail. The folder setting is cleaned once (`knowledgeFolder`: `./a//b/` is `a/b`), so the driver, the root key and `obsidian://` links name one folder.

`RootKey(ctx)` is the one form of the root: the vault plus the folder, `~/` expanded, absolute and clean, with links resolved on the longest prefix that exists (`resolveExisting`), so it works for a root that does not exist yet; empty with no vault. `knowledge_pages.root` and `knowledge_writes.root` hold it, and the search filter, the rescan, the gone check and the health route use it.

`Configured(ctx)` says whether a driver is set, read from the live configuration on each call: true while the vault cannot be used too, false when the configuration cannot be read. It is what lists the agent tools.

`Health(ctx)` is `KnowledgeHealth{Configured, Driver, Root, State, Detail, Vault, Folder}`: `off` (not configured); `vault_not_set` (detail `no vault set`); `invalid_folder` for a vault that overlaps the data folder; `error` with `Configured: false` when the configuration cannot be read; else the driver's state (`ok`, `vault_missing`, `invalid_folder`, `root_missing`, `not_readable`, `not_writable`). `Vault` is the vault setting made absolute (`~/` expanded, no links resolved) and `Folder` the folder setting cleaned, `""` for the vault itself; both are `""` with no driver.

### Health in Settings

`GET /api/knowledge/health` (`internal/server/knowledge_health.go`, class read; LEG-846) is `KnowledgeService.HealthReport(ctx)` (`internal/service/knowledge_health.go`): `Health` with the `knowledge_scans` row of its `Root` (`store.KnowledgeScanByRoot`). Every value is probed now or read from the database, so every Legato on the data folder answers the same. The answer: `configured`, `driver`, `vault`, `folder`, `root`, `state` and `detail`, always strings (`""` when unset), then the scan's fields, the only ones that can be `null`: `last_scan_at`, `page_count` and `conflicted` (null until a scan has completed; a row `MarkKnowledgeScanUnavailable` wrote alone has no scan), `unavailable_since` and `error` (null while the root can be read). With no root (`off`, `vault_not_set`, or the configuration unreadable) no scan is read and every scan field is null; a scan that cannot be read is a `500`. `503` on a server with no knowledge service (`Server.SetKnowledge`, which both web servers call with `knowledgeFor`). `sync` is Obsidian Sync's state (§ Legato runs Obsidian Sync). The web card is described in [Web UI](web-ui.md), **Knowledge base health**.

### The page

`Create(ctx, actor, CreatePage{Title, Body, Folder, Name, Tags})` writes `Folder/Name.md` under the root. `Name` defaults to `Title`, kept as typed (NFC, no slug), with one `.md` (any case) dropped; neither gives `invalid_input`. `Folder` defaults to the actor's repository, else `general` (§ Page rules); the vault engine makes missing sub-folders and applies the name rules. Tags lose a leading `#`, repeats (folded) are dropped keeping the first spelling, and one that is empty or that `obsidianmd` would not read as a tag is `invalid_input` naming it. No H1 is written; `Title` is only the default name.

The file is the frontmatter block, one blank line, then the body with a final newline added when it lacks one. The frontmatter is written through `obsidianmd.EditFrontmatter`:

```yaml
---
created: 2026-12-05T14:03:00
updated: 2026-12-05T14:03:00
tags:
  - ops
aliases:
  - 'Why: rollback?'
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

- The keys come in this order: `created`, `updated`, `tags`, `aliases`, `legato`. `created` and `updated` are local time with no offset, plain scalars: Obsidian's own date-and-time form. `tags: []` when there are none. `aliases` is there only when the page has one (§ Page rules).
- `KnowledgeActor` is an agent (`Task`, `Execution`, `AgentTool`, `Repo`) or a workflow step (`Run` set): a step's blocks are `instance`, `run`, `step`, `task` (its `RelatedTask`), `repo`, and `Task` is ignored. Empty keys are left out. `instance` is always `KnowledgeOptions.InstanceID`.
- Later edits and appends set `updated` and `legato.updated_by` only (§ Editing and appending).

The result is `WrittenPage{Path, Version, URL}`: the real path, `sha256:` of the bytes on disk, and `obsidian://open?vault=<the vault folder's base name>&file=<the path from the vault's top, without .md>`, both escaped as JavaScript's `encodeURIComponent` does. The vault name is the base name after `~/` is expanded, with no links resolved; the file path includes the folder setting, cleaned.

`Read(ctx, path)` resolves the path folded (a case or NFD variant finds the page), with or without `.md`, and reads the file itself, never only the index, so a page written outside Legato reads before any scan. It retries a page that is changing 3 times, 50 ms apart, then gives `knowledge_unavailable` "the page is being written; try again". `KnowledgePageView` has the real path, version, title (the file name without `.md`), every tag's display form (frontmatter then inline), `Frontmatter` as JSON-able values (scalars tagged `!!int`, `!!float`, `!!bool`, `!!null` as numbers, booleans and null; any other scalar, timestamps included, as written) and `Body`: the text after the frontmatter without the one blank line a write puts there, so reading and writing back an unchanged page gives the same bytes. A block that does not parse, or whose aliases refer to the value holding them or expand past 10,000 values (`frontmatterJSON`), gives `Frontmatter` nil and `FrontmatterError`, with the body still after the closing delimiter. Read keeps the index in line with what it read (§ The rescan).

### Editing and appending

`knowledge_edit.go` (LEG-837). Both run under the write lock, resolve the path as `Read` does (folded, with or without `.md`; an exact byte-for-byte match wins over a case variant; two real files folding alike with no exact match is `ambiguous_path` naming both), act on the real path and return it.

**`Edit(ctx, actor, EditPage{Path, Version, Body, Tags *[]string, Kind})`** replaces a page's body at the version it was read at.

- An empty `Version` is `invalid_input`; an empty `Body` empties the body. A missing page is `page_not_found` naming the path asked for, and nothing is made.
- It reads the page again under the lock. A version other than `Version` is `version_conflict`, "the page changed since you read it", with the real path, the current version and the current body (as `Read` gives it); the file is left alone. The version is the hash of the whole file, so a change to the frontmatter alone (a property edited in Obsidian) is a conflict too. When the engine's `Replace` finds a change even so (Obsidian saved without Legato's lock), the conflict is the same, from the engine's bytes.
- The new file is the frontmatter, one blank line, then `Body` with a final newline added when it lacks one. Sending back the body `Read` gave leaves the body region byte for byte; the write still happens (new `updated`, an `edit` row, the broadcast): there is no no-op shortcut.
- `Tags` nil leaves the tags alone; given, it replaces the `tags` value in place (a new key goes last), as a block list (`tags: []` for an empty list), with a leading `#` stripped, empty tags dropped, repeats (folded) dropped keeping the first spelling, and a tag `obsidianmd` would not read refused (`invalid_input`). A legacy `tag` key is left as it is (deleting a key needs `obsidianmd` support it lacks).

**`Append(ctx, actor, AppendPage{Path, Text, Marker})`** adds a section at the end through the engine's `Update`, which reads, changes and writes, retrying on a change (3 attempts in all).

- `Text` empty or white space only is `invalid_input`. A missing page is `page_not_found`, and nothing is created.
- The file is ended with a newline when it lacks one (blank lines already at the end are kept), then comes `\n## <YYYY-MM-DD HH:MM> · <who>\n\n<text>\n`: `<who>` is the actor's task ID, or the run ID for a workflow step; the time is `KnowledgeOptions.Now` in the location it returns. `Text` loses its trailing line breaks before the one final newline. `Marker`, when given (only the `knowledge.write` step, LEG-845, passes one: `<!-- legato:run=<run id> step=<step path> -->`), ends the heading line after a space.
- A page that keeps changing through the engine's attempts is `version_conflict` "the page kept changing while appending; try again", with no body.

**Both** refresh the frontmatter through `obsidianmd.EditFrontmatter` (`refreshFrontmatter`): `updated` (local time, as `Create` writes it) and `legato.updated_by`, which is replaced as a whole block, so an agent's keys and a workflow's never mix (the rest of the `legato` block is written with its aliases copied out, `obsidianmd.Materialize`, so an alias of a value this write replaces keeps what it said and the block never names an anchor that is gone); `legato.created_by`, `created`, and every key the operator added keep their order, comments and written form. A page with no frontmatter (made in Obsidian) gets a block of `updated` and `legato.updated_by` only: Legato did not create it. A page whose block does not parse, is not a mapping or repeats a key is `frontmatter_invalid`, and Legato never rewrites it. A `legato` value that is not a mapping is replaced by one holding `updated_by`.

**Line endings.** A file whose first line ends in CRLF gets the body or section in CRLF; in any other file CRLF in `Body` or `Text` becomes LF, so a file never mixes them. The frontmatter's own line ending is `EditFrontmatter`'s, which keeps the file's.

**Afterwards** the page is indexed and the write recorded in the same transaction (`recordWrite`, which `Create` uses too): a `knowledge_writes` row of kind `edit` (or `EditPage.Kind`: `replace` for `knowledge.write`) or `append`, `hash_before` the version the change was made on and `hash_after` the version written. The tool layer broadcasts `knowledge_changed`.

### Page rules

`knowledge_rules.go` and `knowledge_repo.go` (LEG-840): the rules that keep pages organised and syncable. Checks run in this order, and nothing is written, recorded or indexed when one refuses: `invalid_input` (an empty title and name, a bad tag, an empty version), then the title and name rules (`invalid_path`, `name_too_long`), then `body_has_frontmatter`, then `page_too_large`.

**Names.** The vault engine's rules (`obsidianvault.CheckPageName`, `CheckFolderName`, which `Create` applies again): `invalid_path` for `/ \ : * ? " < > |` or a control character, a segment that starts with `.`, starts or ends with a space or ends with a dot, an empty segment, a leading `/` or `..`; `name_too_long` for a name over 120 runes after NFC, or a segment over 255 bytes (the page's with `.md`). The message names the segment and what is wrong. `Name` is one segment, so a `/` in it is `invalid_path`.

**Safe titles.** With no `Name`, the title is the name. A title holding any of `: ? / \ * " < > |` is `invalid_path` ``title "<title>" has `:`, `?`; give a name that has none``: the characters in the order they appear, each once, in backticks; the title is written as given, a `"` in it unescaped. A title that breaks another rule gets the engine's message followed by `; give a name that has none`.

**Aliases.** When `Name` is given and differs from the title (exactly, after NFC; a difference of case counts), the title, in NFC, goes into `aliases` as a block list (`obsidianmd.List`; yaml.v3 quotes only when YAML needs it, `'Why: rollback?'`). The index fills `knowledge_pages.aliases` and the FTS `aliases` column from it, so search ranks an alias just below a title. Edits and appends never rename a page or change `aliases`: v1 has no renames.

**The default folder.** An empty `Folder` is `<owner>/<name>` of `KnowledgeActor.Repo` when `SafeKnowledgeRepo` holds (exactly two segments, each a folder name the engine would make, so `owner/.github` is refused), else `general`. The tools fill `Repo` from the first source that is safe: the job clone at the working directory, the task's code context, the swarm parent's, then `RepoFromWorkDir(execution.WorkingDir)`. Case is kept as written; the engine resolves `owner/repo` onto an existing `Owner/Repo`, so the first writer's spelling stays. `knowledge.write` (LEG-845) passes the run's related task's code-context repository, read as `owner/name` (`knowledgeRepoOf`).

**The working directory's origin.** `RepoFromWorkDir(dir)` reads git's files and runs no git: it walks up from `dir` to the first `.git`, stopping before `$HOME` (so `~/.git` is never used) and at the file system's root. A `.git` folder's `config` is read; a `.git` file's `gitdir:` (relative to its folder) is followed, to its `commondir` for a linked worktree, else its own `config` (a submodule). Each of git's files is read only when it is a regular file (`regularfile.Open`), at most 1 MiB, so a FIFO an agent put in its checkout cannot hang the call. The first `url` of `[remote "origin"]` is used (section name in any case, subsection exact, quotes and a trailing comment dropped); `insteadOf`, `include.path` and `includeIf` are not applied. `ParseRepoRemote(url)` takes `https://`, `http://`, `ssh://[user@]host[:port]/…` and scp-style `[user@]host:…`, on any host, and gives the last two path segments, without `.git`; credentials never reach the result. `file://`, `git://`, local paths, a path of fewer than two segments, or an owner or name holding `:` or `@` give none, and so `general`.

**Frontmatter in a body.** A create or edit body for which `obsidianmd.HasFrontmatter` holds (a first line that is `---` and a later `---`) is `body_has_frontmatter`, "the body starts with frontmatter (a line --- … ---); remove the first ---, or give tags as the tags argument". A lone `---` at the top, with no later one, is a thematic break and passes. Append text is not checked: a `---` mid-file is never frontmatter.

**Size.** The whole file after a create, edit or append, frontmatter included, is at most 1 MiB (1,048,576 bytes; `knowledgeMaxBytes`); past it the write is `page_too_large`, "page would be <n> bytes; the limit is 1048576", checked on the bytes about to be written (inside the engine's `Update` for an append), so the file, `knowledge_writes` and the index stay as they were. A page already over the limit on disk is the engine's `*TooLargeError` when read.

### Locks and indexing

Each write holds this service's mutex and `<data_dir>/knowledge-write.lock`, a blocking `flock` shared by every Legato process on the data folder and never inside the vault (`lockWrites`). While it holds them, the write indexes the page it wrote through `indexPage` (`knowledge_index.go`), which the rescan (LEG-842) extends rather than copies: it parses the bytes with `obsidianmd.Parse` and writes the page row, its tags, its links, its search row and, for Legato's own writes, the `knowledge_writes` row, in one transaction (`store.UpsertKnowledgePage`) that also resolves again the links to the page's name (§ Links). When the file was written and that transaction fails, the call is `index_failed` naming the path and the version written, with the message "the page was written (version <v>); do not repeat the write", so an agent never appends twice; the cause goes to the log, the file stays, and the rescan indexes it later.

Two Legatos creating the same page at once: the lock orders them, and the second finds the page and gets `page_exists`. A create over a row whose file was deleted outside Legato keeps the row's `id` and `first_seen_at`, so links to it stay pointed at it.

### Search

`KnowledgeService.Search(ctx, SearchQuery{Query, Folder, Tags, Limit})` (`knowledge_search.go`, LEG-838) reads the index only, through `store.SearchKnowledge` (`KnowledgeSearch`, `KnowledgeHit`), so a page Legato just wrote is found by the next search with no scan.

- **Before searching**, `Health`: state `off` is `knowledge_off`, any other state but `ok` is `knowledge_unavailable` with the health's detail. The root searched is the health's `Root` (`RootKey`); only that root's rows are searched. Then the pre-scan (§ The rescan) when the last scan is stale.
- **The query.** Each typed word with a letter or digit is kept (`#`, `!!`, `…`, `&` are dropped) and the rest go through `sessionSearch` (`session_history.go`): each word a quoted prefix phrase, `"`, `*` and control characters removed, so FTS5 syntax (`AND`, `NEAR`, `title:`, parentheses) is read as words and never errors. `AND` is then a word like any other. The table's `porter unicode61 remove_diacritics 2` tokenizer and `prefix='2 3'` give stems ("rolling back" finds "rolled back"), prefixes ("roll" finds "rollback", two letters match) and no accents ("cafe" finds "café"); "rollback" does not find "rolled back", since nothing splits compounds. `C++` is `c` as a prefix, and matches every word starting with c.
- **Filters** are SQL on `knowledge_pages` and `knowledge_tags`, never FTS syntax. `Folder` has `/` trimmed from both ends (`/` alone is no filter), is refused `invalid_path` for a `.` or `..` segment or a backslash, and is folded (`obsidianvault.Fold`); it matches `path_key LIKE <folder>/%`, whole segments at any depth (`projects` finds `projects/a/b.md`, not `projects2/x.md`). Each tag has its leading `#` and trailing `/` trimmed and is folded, an empty one dropped; it matches `tag_key = t OR tag_key LIKE t/%`, so `inbox` finds `inbox/to-read` and not `inboxes`; every tag given must match. Both `LIKE`s escape `\`, `%` and `_` (`likeUnder`, `ESCAPE '\'`).
- **Ranking**: `bm25(knowledge_fts, 10.0, 6.0, 4.0, 3.0, 2.0, 1.0)` (title, aliases, tags, headings, path, body), ties by `path` in byte order. BM25 promises no strict order by column; with one hit each and like lengths, title ranks above aliases, aliases above tags, and tags above headings, path and body.
- **No words to match** (empty, `-`, `()`): the filters alone list pages, newest `changed_at` first, then `path`; with no filter either, the result is empty, never an error.
- **Limit**: 10 when 0 or less, at most 50.
- **Each result** (`SearchResult`): `path`, `title` (the file name without `.md`), `tags` (displayed forms, in `knowledge_tags` order), `snippet`, `updated` (`changed_at`, RFC 3339 UTC), `version`, `conflicted` (`conflict_of` is set: an Obsidian Sync conflicted copy, § The rescan). The snippet is `snippet(knowledge_fts, 5, …, '…', 12)` with control characters `\x02`/`\x03` as markers, turned into `**` only when present, so a page's own bold is never taken for a match; when the body did not match, it is the body's first 200 runes (ends trimmed, `…` when cut), read from the search row. White space at its ends is trimmed.

### The rescan

`knowledge_scan.go` and `cmd/legato/knowledge_scan_runtime.go` (LEG-842): pages Obsidian Sync brings in, or that the operator writes in Obsidian, reach the index in whichever Legato process serves them. "Sync" here is Obsidian Sync, not Legato's ticket sync.

**`Scan(ctx) (ScanStats, error)`**, callable from any process; a mutex (`scanMu`) lets one scan run at a time in a process. In order:

1. Read the settings. No driver is `knowledge_off`; no vault, or a vault that overlaps the data folder, is `knowledge_unavailable`; rows are untouched.
2. **Health first.** A vault or folder that is missing or unreadable keeps every row of every root, writes `unavailable_since` (kept from the first failure) and `error` on the `knowledge_scans` row of the current `RootKey`, and is `knowledge_unavailable`. So a folder setting changed to a folder that does not exist yet is "missing", not a root change; the old root's pages leave search anyway, since search filters on the current root key. The same happens when the vault engine's walk finds the root gone (`*RootError`), or a page read finds it gone. A root Legato can read but not write (`not_writable`) is still scanned, so pages Obsidian Sync brings in are indexed; search still refuses it (above).
3. **Only with the root available**, delete every other root's pages, with their tags, links and search rows, and their `knowledge_scans` rows (`store.DeleteKnowledgePagesOutsideRoot`). `knowledge_writes` rows are never deleted: the table has no foreign key to the pages.
4. **Diff.** The driver's `Scan` with the rows' stored change keys (`store.KnowledgePageKeys`); the Obsidian driver leaves out a key that does not parse (`obsidianvault.ParseChangeKey`), so that page comes back as new. Any field of the key that differs is a change, so a file rewritten with an older modification time is caught. Each new or changed page is read once and indexed with `UpsertKnowledgePageIf(page, prevKey)`, where `prevKey` is the stored key of the row with the same folded path when the scan began ("" for none; a row stored with "" counts as none): a row a write refreshed meanwhile no longer matches and is left alone. A page that is being written (`ErrKnowledgeUnstable`), has gone or has grown past the cap since the walk is left for the next pass. Gone pages lose their rows with `store.DeleteKnowledgePageIf(id, prevKey)`, the same compare-and-set; a gone path whose folded form a new page holds (a rename in case only) keeps its row, which the new page took over. A known page that became a link or grew past 1 MiB is gone (the engine reports it in both `Gone` and `Skipped`); a folder skipped as unreadable keeps its pages' rows. Dot-entries are never walked.
5. **Record.** `store.RecordKnowledgeScan`: `last_scan_at`, `page_count` (conflicted copies included) and `conflicted`, counted from the rows, with `unavailable_since` and `error` cleared. A scan cut off by its context checks it between pages (the stat walk is not interrupted), keeps what it indexed and records nothing.

Skipped paths (links, pages over 1 MiB, unreadable folders) are never indexed and are logged in one line (the count and up to 5 paths) only when the set differs from the previous scan's in this process. Every tick is the same diff: "a full scan" at start or after a root change is that diff against an empty index.

**Conflicted copies.** Obsidian Sync names one `<original name> (Conflicted copy <device> <YYYYMMDDHHMM>).md`, in the original's folder. `indexedPage` matches `^(.+) \(Conflicted copy .+ \d{12}\)\.md$` on the file name (`conflictOf`) for every page indexed, by a write, a read or a scan: the copy is its own row at its own path with `conflict_of` the original's path relative to the root, with no leading slash (`Notes/Plan.md`, or `Plan.md` at the top), whether or not the original exists. Search flags it `conflicted`; `knowledge_scans.conflicted` counts it.

**Who scans.**

- **The loop.** `startKnowledgeScan(cfg, db)`, started next to `startTokenUsageCapture` by `legato serve` and the TUI, over the process's one `KnowledgeService` (`knowledgeFor`), so the loop and every search share its scan mutex. `runKnowledgeScan` is the take-over pattern of `token_usage_runtime.go`: it tries `<data_dir>/knowledge.lock` (`claimDataDirLock`) every minute (`knowledgeScanClaimRetry`); the holder scans at once and every 30 seconds (`knowledgeScanEvery`), reading the settings on each tick, so a root changed from another process is scanned within 30 seconds. With no driver set it does and logs nothing. `knowledge_unavailable` is logged when it starts and when it ends, not on each tick; any other error is logged on each tick, and the loop goes on. Nothing else runs it.
- **Read.** `Read` reads the row by the folded path asked (with `.md`) before it reads the file. A file whose change key differs from the row's, or with no row, is indexed with `UpsertKnowledgePageIf` over the key read before; a page that is not there (`page_not_found`, a link at the path included) has its row deleted with `DeleteKnowledgePageIf` over that key, so a write in between wins either way. Indexing failures are logged and the read still answers. Allowed in any process, without `knowledge.lock`.
- **Search's pre-scan** (`preScan`). When the root's `knowledge_scans.last_scan_at` is more than 10 seconds old (`knowledgeScanFresh`, by `KnowledgeOptions.Now`), `Search` scans first, in its own process, for at most 2 seconds (`knowledgePreScanDeadline`). It does not wait: a scan already running in the process (`TryLock`) means no pre-scan. At the deadline it answers from the index as it stands, with no error; what the scan indexed stays, and for the next 10 seconds (`lastPartialScanAt`, in memory) searches skip the pre-scan while the loop catches up. A pre-scan's `knowledge_off` or `knowledge_unavailable` is the search's error; any other failure is logged and the search answers from the index.

### Links

A page's links (LEG-839; `internal/service/knowledge_links.go`, `internal/engine/store/knowledge_links.go`) are the `Links` `obsidianmd.Parse` gives: wikilinks, embeds, internal Markdown links and wikilinks in frontmatter string values (kind `frontmatter`); links in code or `%%` comments, external links, attachments and same-page links are never links. Every indexing path writes them with the page, in `Parse`'s order, in the page's transaction: Legato's writes (`indexPage`), the rescan and the read-time re-index (`indexIf`). A row keeps `kind`, `raw`, `link_path` (`Link.Path`: percent-decoded, no subpath, no `.md` added), `subpath` (`Heading`, `^block`), `display`, `line` (1-based from the top of the file) and `base_key`, the folded name of the page it names without `.md` (`linkBaseKey`), which is what `knowledge_pages.base_key` holds for that page.

**Resolution** (`knowledgeRoot.resolver`, a `store.KnowledgeResolver` the store calls in its transaction, asking the index through `store.KnowledgeLookup`: `PageAt(pathKey)`, `PagesNamed(baseKey)`, both limited to the current root). A link resolves to a page, never a heading. Its path is cleaned first (`parseLinkPath`): a trailing `/` dropped, then `path.Clean` (a backslash is part of a name), then classified, then `.md` added unless it ends in `.md` (any case; `[[Note.v2]]` is `Note.v2.md`). Every comparison is on folded paths (`obsidianvault.Fold`). The steps, the first that finds a page winning:

1. **From the vault root**: the path from the vault; when it lands under the knowledge root, the page row at that folded path.
2. **Relative**: the path joined to the source page's folder (in the vault); `../` may climb; again a page row under the knowledge root.
3. **By suffix**: the pages named `base_key` whose folded path is the link's or ends with `/` and it (`[[sub/Note]]` matches `…/sub/Note.md`). One wins; of several, the one in exactly the source page's folder, else the shortest stored path in runes; a tie is unresolved.

Which steps a link tries: a bare name (no `/` after cleaning, so `sub/../Note` is `Note`) only step 3; a link with a `/` steps 1, 2, 3; a leading `/` only step 1; a leading `./`, or a path still starting with `../` after cleaning, only step 2. In steps 1 and 2 a path that lands in the vault but outside the knowledge root is looked at with one plain, case-sensitive `os.Root` stat of the vault (`outsideRootTaken`): when nothing is there the next step runs; anything else (a regular file, a folder, a refused stat, an escape through a link) leaves the link unresolved and stops, so it never falls through to a page of the same name inside the root. A path that climbs out of the vault finds nothing there.

**Re-resolution.** When a page is indexed (`upsertKnowledgePage`) the store resolves its own links and every link of its root whose `base_key` is the page's, resolved or not; when a page is removed (`DeleteKnowledgePageIf`, the scan's and the read's), every link of its root with the removed page's `base_key`, after the delete has unresolved those that pointed at it (`resolveKnowledgeLinks`). Both run in the same transaction and change only link rows (`target_page_id`), never other pages' rows. So a created target resolves earlier links with no write to their pages, a new page in the source's folder wins a tie, and a second page of that name can make a link ambiguous. A root change deletes the old root's pages and their links (§ The rescan); candidates are only the current root's.

**What a read gives.** `Read` reads the page's links and backlinks from the index after its read-time re-index (`store.KnowledgeLinksOf`): `Links` in line order, then row id, each `KnowledgeLinkView{kind, raw, target (link_path), subpath, display, line, path (relative to the knowledge root, nil when unresolved), resolved}`; `Backlinks`, one per linking occurrence, `{path (the source page), line, raw}`, sorted by the source's stored path (byte order) then line, at most 200 (`knowledgeBacklinkLimit`); `BacklinksTotal`, and `BacklinksTruncated` when it is more. A page's link to itself is among its backlinks. A failure to read the links fails the read.

**Backfill.** Pages indexed before links have none: migration `20261207T014736_knowledge_links_backfill.sql` sets every `change_key` to `''`, so the next scan sees every page as changed and indexes it again, links and all. That re-index is quiet: it sends no event, Attention item or notice.

**Known limits.**

- Obsidian does not document its resolution order, so Legato's rule may resolve a link differently from the app (most likely for ambiguous names).
- Whether a path lies under the knowledge root is decided on folded paths, but the stat outside the root is case-sensitive: on a case-insensitive file system (macOS) a link may find a file outside the root the rule would not, or the other way round.
- Nothing resolves links again when a file outside the knowledge root appears or goes, since scans index only the root: such a link changes when its source page is next indexed.

### Agent tools

`knowledge_create`, `knowledge_read`, `knowledge_search`, `knowledge_edit` and `knowledge_append` (`internal/cli/mcp_knowledge.go`, `MCPOptions.Knowledge`, the interface `cli.MCPKnowledge`) are an agent's way in; [Agent tools](agent-mcp.md) has their inputs and results.

- **Wiring.** `cmd/legato/knowledge_runtime.go` (`knowledgeFor`) makes one `KnowledgeService` per process and store, over the process's `SettingsService` (`settingsFor`), with the data folder and this Legato's instance ID, read once there (`service.InstanceID`; on failure "" and a log line). The host broker (`hostBrokerDeps`, for sandboxed agents' `mcp.list` and `mcp.call`) and the unsandboxed `legato mcp serve` both pass it.
- **Listing.** `mcpTools.all()` offers all five after `add_task_note` while `Configured` holds, asked on each listing; blind sessions never get them, and `MCPToolNames` names all five always. The host lists them for every `mcp.list`, so a knowledge base saved while Legato runs serves agents started after it. An agent's tool list is fixed when its MCP server starts (the sandbox relay lists once; the unsandboxed server builds its tools once), so an agent started earlier needs a restart. With none configured a call through the broker is `unknown_tool`; configured but unreachable, the tools are listed and a call is `knowledge_unavailable`.
- **Guidance** (LEG-841). `cli.KnowledgeGuidance` tells an agent to search with `knowledge_search` and read before it starts, to write up what is worth keeping with `knowledge_create`, `knowledge_edit` or `knowledge_append`, and never to put secrets in a page. It goes wherever the tools do and nowhere else: `MCPServerOptions` adds it to the server's instructions when `mcpTools.knowledgeOffered` holds (configured and not blind, the condition the listing uses), and a spawn adds it to the launch prompt of Codex with MCP tools and of a legacy Chimera with `--mcp-config` (`service.KnowledgePromptAdapter`), through `AgentServiceOptions.KnowledgeGuidance` (`knowledgeGuidance` here, over `cli.KnowledgeGuidanceFor`), read at each spawn, so saving `knowledge.driver` reaches the next agent. It is set on the agent services of the TUI, `legato serve`, `commandAgentService` and the swarm CLI. Never a blind spawn; never a page's content. An agent started before a knowledge base was configured gets neither the tools nor the guidance until it is restarted ([Agent tools](agent-mcp.md) § How an agent learns that the tools exist).
- **Attribution.** The actor comes from the caller's session, never its input: `Task` and `Execution` from its broker token (`BrokerCaller`, or `MCPOptions.TaskID` and `ExecutionID` unsandboxed), the caller's own task even for a swarm worker; `AgentTool` from `executions.agent_kind`, else the running agent session's `AgentKind`; `Repo` from the live job clone at the execution's working directory (`JobCloneByPath`), else the task's code-context repository, else the swarm parent's, else the origin remote of the execution's working directory (`service.RepoFromWorkDir`, § Page rules); a repository `service.SafeKnowledgeRepo` refuses is passed over for the next source. `Run`, `Step` and `RelatedTask` stay empty: a workflow's agent writes as itself.
- **Refusals.** `<code>: <message>`, then `path: …` and `version: …` for the facts the error carries (`page_not_found` names the path asked for). A `version_conflict` with a body then has a blank line, `Current body:` and the body (`knowledgeRefusal`; `KnowledgeError.Error()` stays short). A refusal is text only: `mcpserver` gives an error no Data. An input given empty is `invalid_input` with a `field:` line; an absent one is the schema's own error. Any other error is `internal_error: <err>`.
- **Change broadcast.** A create, edit or append that succeeds sends IPC `knowledge_changed` with the caller's task; `handleIPCMessage` (and serve's forward list) publish `events.EventKnowledgeChanged` (`KnowledgeChangedPayload{TaskID}`), and the web server's `StartKnowledgeEvents` sends WebSocket `knowledge_changed` with `task_id`, for the task's activity (LEG-843).

### A task's pages

`KnowledgeService.TaskPages(ctx, taskID)` (`internal/service/knowledge_activity.go`; LEG-843) lists the pages a task wrote, from `store.ListKnowledgeWritesByTask` (`internal/engine/store/knowledge_writes.go`: `task_id`, newest `written_at` first, then newest `id`), so a workflow step's write counts for its run's related task. With no driver set it is `nil, nil`, and with no writes `nil`, before the vault is looked at; then `Health(ctx)` must be `ok`, else `knowledge_unavailable` for the whole list. Writes are grouped by `(root, path)` in the order the newest of each was made, each entry `KnowledgePageActivity{path, url, gone, writes}` and each write `{kind, at (RFC 3339 UTC), agent_tool, execution_id, run_id, step_id}`. A record whose `root` is not `RootKey()` now (a plain string comparison) is gone with an empty `url`; one under the current root is gone when the driver's `Resolve` is `page_not_found` or `knowledge_unavailable` (an ambiguous path counts as present), and keeps its `url` (`pageURL` of the recorded path). Where a page went is never looked for.

The board service takes it as `TaskKnowledgeReader` (`SetKnowledge`; `TaskKnowledgeHolder`), wired by `wireTaskKnowledge` (`cmd/legato/task_knowledge_runtime.go`) for `legato serve` and the TUI's web server, and adds it to `TaskActivity.Knowledge` (`knowledge`, omitted when empty). Its error is logged and leaves the section out; the rest of the activity never fails for it. The web UI's Knowledge tab is in [Web UI](web-ui.md) § Task activity.

### Legato runs Obsidian Sync

LEG-848. For a host with no Obsidian app (a headless server), the switch `knowledge.obsidian.run_sync` has Legato run Obsidian Headless's `ob sync --continuous --path <vault>`. Legato never runs `ob login` or `ob sync-setup` and never stores the Obsidian password or token: the operator runs those once, on the host. "Sync" in this section is Obsidian Sync.

**ob's behaviour** (obsidian-headless 0.0.14, read from its shipped code for LEG-817, not a documented interface; `internal/engine/obsidiansync`'s package comment): at start, exit 3 is no sync set up for the path, 2 not logged in (or the vault key missing), 1 with "Another sync instance is already running for this vault." another ob holding the folder, 1 otherwise any other failure. A failing login does not exit: ob prints lines with "Failed to authenticate", backing off up to 5 minutes. A healthy, idle ob prints "Fully synced" about every 30 seconds. Which stream carries which line is not documented, so both are read line by line.

**The engine.** `internal/engine/obsidiansync` knows nothing of Legato: `Start(path, vault)` runs ob in its own process group (`Setpgid`) from a goroutine locked to its OS thread until ob exits, since Linux sends the parent-death signal (`Pdeathsig: SIGTERM`) when the starting **thread** ends; `Process.Events` gives each line of both streams, then the `Exit` (code or signal) last; `Process.Stop(grace)` sends SIGTERM to the group and SIGKILL when `grace` fires. `ReadCommandLine` (Linux `/proc/<pid>/cmdline`, elsewhere `ps -o command= -p <pid>`), `CommandLine.Syncs(vault)` (the last arguments exactly `sync --continuous --path <vault>` after a program whose base name is `ob`, which covers `node /…/ob`; on macOS's one line, the suffix ` sync --continuous --path <vault>` after a word whose base name is `ob`, a vault with spaces accepted as ambiguous), `Alive` (a zombie counts as ended) and `StopPID` stop an ob an earlier Legato left. `obsidiansynctest` is a fake ob: a test binary run as `<binary> sync --continuous --path <vault>`, driven by files in `<vault>/.fake-ob` (its script, its starts, lines to print).

**The supervisor** (`service.KnowledgeSync`, `internal/service/knowledge_sync.go`; `KnowledgeSyncOptions` with the seams `Command` (default `exec.LookPath("ob")`), `Now`, `After` and `CommandLine`). Only the process holding `<data_dir>/knowledge-sync.lock` (not the rescan's `knowledge.lock`) runs it: `startKnowledgeSync` in `cmd/legato/knowledge_sync_runtime.go`, for `legato serve` and the TUI, tries to take the lock each minute. Every 5 seconds (`KnowledgeSyncTick`) it reads the switch, `knowledge.obsidian.vault` and `retry_requested_at`, so turning the switch off stops ob within seconds, a changed vault restarts ob on it, and Try again acts within one tick. The vault is used as typed with only a leading `~/` expanded, no links resolved: it must match what `ob sync-setup` recorded. Stopping is SIGTERM to ob's group, then SIGKILL after 10 seconds. Before a start, and before a stop with the switch off forgets the PID, an ob at the recorded `pid` whose command line `Syncs` the configured vault is Legato's own orphan (macOS has no parent-death signal) and is stopped the same way; any other process there is left alone. A state the supervisor could not write (`KnowledgeSyncStore`, which `*store.Store` is) is written again at the next tick, so health and Attention catch up once the database does. When the holder shuts down it stops ob and writes `stopped`, detail "Legato stopped".

**States** (`knowledge_sync.state` with `detail` and `since`; `pid` set only while ob runs):

| State | When | Leaves it |
| --- | --- | --- |
| `running` | ob is up, with no "Fully synced" in the last 90 seconds | |
| `synced` | a "Fully synced" within 90 seconds (`last_synced_at`) | |
| `restarting` | any other exit: "ob exited (exit code 1); trying again in 5s"; the wait doubles from 5 seconds to 5 minutes, and is 5 seconds again after ob ran 10 minutes | at the end of the wait, or at once on Try again |
| `not_logged_in` | exit 2; "run ob login on this host" | Try again, or the switch off and on |
| `not_set_up` | exit 3; "run ob sync-setup --path <vault> on this host" | likewise |
| `another_sync` | exit 1 after "Another sync instance" (LEG-849 adds its own checks) | likewise |
| `auth_failing` | a "Failed to authenticate" line sets `auth_failing_since`, which only a "Fully synced" or Try again clears and which carries over restarts (after a restart the state is `running` until the next such line). After 5 minutes Legato stops ob, also when it runs out while ob waits to restart, and writes `auth_failing` with no PID and detail "stopped after 5 minutes of failed sign-in" | after the stop: Try again |
| `not_installed` | `ob` is not on Legato's PATH: "ob is not on Legato's PATH; install obsidian-headless@0.0.14" (LEG-850 adds the install offer) | Try again |
| `stopped` | the switch is off ("turned off in Settings"), no vault set, the vault folder missing or not a folder, or Legato stopped | the switch on and a usable vault |

`since` is when the current state began. Moving between `running` and `synced` keeps it; the auth stop moves it although the state stays `auth_failing`, so its alert is a new revision.

**Try again.** `POST /api/knowledge/sync/retry` (class change, `KnowledgeService.RetrySync`) sets `retry_requested_at`; any process can serve it. The holder acts on its next tick when the request is later than `since` and the state waits for it (`KnowledgeSyncWaitsForRetry`) or is `restarting` (the rest of the wait is skipped); a Try again from `auth_failing` clears `auth_failing_since`, so its 5-minute clock starts afresh. In any other state the request is cleared and ignored, so a healthy ob is never restarted. The write that acts clears `retry_requested_at` only while it still holds the request it read (`store.PutKnowledgeSync`'s `consumed`), so a request made meanwhile is kept, and a takeover by another process neither loses one nor runs it twice.

**Health and Attention.** `GET /api/knowledge/health` adds `sync`: `enabled` (the switch), `state` (`stopped` before any process has written the row), `detail`, `since`, `last_synced_at`, and `retry_offered` (`KnowledgeSyncWaitsForRetry`), read from the row so every process reports the same. The `knowledge` Attention producer raises one alert while `retry_offered` is true; see [Attention](attention.md). Settings › Knowledge's health card shows the state, the command to run where there is one, and **Try again**; the switch is the registry's, in the group Obsidian Sync.

### Workflow steps

`knowledge.read` and `knowledge.search` (LEG-844) read through the same `Read` and `Search`, given the process's service by `buildWorkflowService` (`workflowRuntimeOptions.Knowledge`, the `KnowledgeReader` interface). `knowledge.write` (LEG-845) writes through `Create`, `Edit` (with `EditPage.Kind` `replace`, recorded as that kind in `knowledge_writes`; `Kind` empty is `edit`) and `Append` (with its `Marker`), and gives a page's link with `URLFor(ctx, path)` (`pageURL` under the root as configured now, `""` without one). A retried step finds its own write on the page, from `legato.created_by` or `updated_by` and the body, or from its marker, and then writes nothing. See [Workflows](workflows.md) § Knowledge steps.

### Limits

"Sync" in this section is **Obsidian Sync**, the operator's vault sync service, never Legato's ticket sync. The site page `using/knowledge` § Limits says the same to the operator.

**Obsidian Sync's behaviour.** From [Obsidian's help](https://obsidian.md/help/sync) (conflicts on its [troubleshooting page](https://obsidian.md/help/sync/troubleshoot), sizes on [its plans page](https://obsidian.md/help/sync/plans)) and the research for the spec (LEG-802), not from Legato's code:

- **The same new page on two machines.** A page created locally at a path whose remote page Sync downloads within a couple of minutes is replaced by the remote one, with no merge. The local text can be recovered with Obsidian's File recovery.
- **Concurrent edits.** Sync merges concurrent edits of one Markdown page (diff-match-patch), which can duplicate text. With Sync's conflict resolution set to "Create conflict file" (per device, Obsidian 1.9.7 and later), the original keeps the remote version and the local changes go to `<name> (Conflicted copy <device> <YYYYMMDDHHMM>).md`.
- **Size.** Sync Standard does not sync files over 5 MB; Sync Plus allows up to 200 MB.

**Legato's own behaviour:**

- A conflicted copy is indexed as its own row with `conflict_of` set, flagged `conflicted` in `knowledge_search` results (the tool's text says "conflicted copy"), and counted in `knowledge_scans.conflicted`, which Settings › Knowledge shows (§ The rescan).
- A page written through Legato (the agent tools, and any workflow step that writes) is refused with `page_too_large` past 1 MiB (`knowledgeMaxBytes`, § Page rules). Pages the operator writes in Obsidian are not capped by Legato; one over 1 MiB is skipped by the scan and is `page_too_large` when read.
- Each Legato instance configures the vault on its own (the `knowledge.*` settings) and indexes its own copy. Nothing about the knowledge base travels with a handoff, and a worker with no knowledge base configured lists no knowledge tools (§ Agent tools, **Listing**).
- Detecting a Snap Obsidian (`obsidianvault.DesktopApps`) rests on Obsidian's shipped code and has not been confirmed on a real install. The Flatpak forms were confirmed on the operator's install (LEG-847).

### Schema

One migration, `20261205T125047_knowledge.sql`, holds every table the knowledge base needs; a gap found later is a migration of its own. See [Database](database.md) § Knowledge base.

### Errors

`*KnowledgeError{Code, Message, Path, Version, Body}` (`page_not_found` from `Read` carries the path asked for): `knowledge_off`, `knowledge_unavailable`, `page_exists`, `page_not_found`, `ambiguous_path`, `invalid_path`, `name_too_long`, `invalid_input`, `index_failed`, `version_conflict`, `page_too_large`, `frontmatter_invalid`, `body_has_frontmatter`.
