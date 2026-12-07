package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// The knowledge base (LEG-835): Markdown pages under a knowledge root that
// agents and workflows write and read, through a driver (Obsidian in v1),
// indexed in the database as they are written. See docs/ai/knowledge.md.

// Knowledge error codes.
const (
	KnowledgeOff             = "knowledge_off"
	KnowledgeUnavailable     = "knowledge_unavailable"
	KnowledgePageExists      = "page_exists"
	KnowledgePageNotFound    = "page_not_found"
	KnowledgeAmbiguousPath   = "ambiguous_path"
	KnowledgeInvalidPath     = "invalid_path"
	KnowledgeNameTooLong     = "name_too_long"
	KnowledgeIndexFailed     = "index_failed"
	KnowledgeInvalidInput    = "invalid_input"
	KnowledgeVersionConflict = "version_conflict"
	KnowledgePageTooLarge    = "page_too_large"
)

// KnowledgeError is how every knowledge call fails. Path and Version name
// the page concerned when there is one (the existing page of page_exists);
// Body is the page now, for a version conflict.
type KnowledgeError struct {
	Code    string
	Message string
	Path    string
	Version string
	Body    string
	// state is the health state of a knowledge_unavailable, "" when it
	// has none of its own.
	state string
}

func (e *KnowledgeError) Error() string {
	if e.Path != "" {
		return e.Code + ": " + e.Path + ": " + e.Message
	}
	return e.Code + ": " + e.Message
}

func knowledgeErr(code, message string) *KnowledgeError {
	return &KnowledgeError{Code: code, Message: message}
}

// KnowledgeSettings gives the live configuration; SettingsService is one.
type KnowledgeSettings interface {
	Effective(context.Context) (*config.Config, error)
}

// KnowledgeOptions are what a knowledge service needs besides its store.
type KnowledgeOptions struct {
	// DataDir holds the write lock, and no vault may overlap it.
	DataDir string
	// InstanceID is this Legato's, written in every page's legato block and
	// in every write's row.
	InstanceID string
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Driver makes the driver for a vault and a folder inside it, on each
	// call; nil is the Obsidian driver. Tests pass a slow or failing one.
	Driver func(vault, folder string) KnowledgeDriver
	// DesktopApps lists the Obsidian app's installs, for the vaults they
	// know that the health asks the operator to confirm (LEG-849); nil asks
	// nothing of the host. The runtime passes HostDesktopApps.
	DesktopApps func() ([]obsidianvault.DesktopApp, error)
	// Ob is how ob, npm and node are found and run, for the health route
	// and Install ob; nil is Legato's own PATH.
	Ob *ObsidianHeadless
}

// KnowledgeActor is who writes a page: an agent (Task, Execution,
// AgentTool) or a workflow step (Run set: Run, Step, RelatedTask).
type KnowledgeActor struct {
	Task, Execution, AgentTool string
	Repo                       string
	Run, Step, RelatedTask     string
}

// CreatePage is a page to create. The path is Folder/Name.md: Name defaults
// to Title, and Folder to general.
type CreatePage struct {
	Title, Body, Folder, Name string
	Tags                      []string
}

// WrittenPage is where a write left a page.
type WrittenPage struct {
	Path, Version, URL string
}

// KnowledgePageView is a page as read: Body without the frontmatter, Frontmatter as
// JSON-able values (nil when the block does not parse, with
// FrontmatterError saying why). Links are in line order; Backlinks by the
// linking page's path then line, at most knowledgeBacklinkLimit of
// BacklinksTotal.
type KnowledgePageView struct {
	Path, Version, Title string
	Tags                 []string
	Frontmatter          map[string]any
	FrontmatterError     string
	Body                 string
	Links                []KnowledgeLinkView
	Backlinks            []KnowledgeBacklink
	BacklinksTotal       int
	BacklinksTruncated   bool
}

// KnowledgeHealth is whether the knowledge base can be used now. State is
// the driver's (ok when it can), off, vault_not_set, or error when the
// configuration cannot be read. Vault is the vault setting made absolute
// and Folder the folder setting cleaned ("" for the vault itself).
type KnowledgeHealth struct {
	Configured                  bool
	Driver, Root, State, Detail string
	Vault, Folder               string
}

// KnowledgeService writes and reads the knowledge base's pages, reading
// the configuration on every call.
type KnowledgeService struct {
	db       *store.Store
	settings KnowledgeSettings
	opts     KnowledgeOptions
	// mu serialises this process's writes; the lock file, every process's.
	mu sync.Mutex
	// states is each root's scan state in this process (rootScanState):
	// its scan lock, what its last scan passed over, and when a search's
	// scan of it was last cut off. statesMu guards the map and partialAt.
	statesMu sync.Mutex
	states   map[string]*rootScanState
	// preScanDeadline bounds a search's scan.
	preScanDeadline time.Duration
	// obMu guards what the health route last found of ob, and when.
	obMu     sync.Mutex
	obCached ObReport
	obAt     time.Time
}

// NewKnowledgeService makes the knowledge service.
func NewKnowledgeService(db *store.Store, settings KnowledgeSettings, opts KnowledgeOptions) *KnowledgeService {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Driver == nil {
		opts.Driver = newObsidianDriver
	}
	if opts.Ob == nil {
		opts.Ob = NewObsidianHeadless(ObOptions{})
	}
	return &KnowledgeService{db: db, settings: settings, opts: opts, preScanDeadline: knowledgePreScanDeadline}
}

// Create writes a new page with Legato's frontmatter, indexes it and
// records the write, after the page rules (knowledge_rules.go). A page of that name (a case or NFD variant included)
// is page_exists with its real path and version.
func (s *KnowledgeService) Create(ctx context.Context, actor KnowledgeActor, in CreatePage) (WrittenPage, error) {
	root, err := s.root(ctx)
	if err != nil {
		return WrittenPage{}, err
	}
	tags, err := pageTags(in.Tags)
	if err != nil {
		return WrittenPage{}, err
	}
	path, name, err := newPagePath(actor, in)
	if err != nil {
		return WrittenPage{}, err
	}
	if err := checkBody(in.Body); err != nil {
		return WrittenPage{}, err
	}
	content, err := composePage(s.opts.Now(), func() []obsidianmd.KV { return s.attribution(actor) }, tags, pageAliases(in, name), in.Body)
	if err != nil {
		return WrittenPage{}, err
	}
	if err := checkPageSize(content); err != nil {
		return WrittenPage{}, err
	}
	unlock, err := s.lockWrites()
	if err != nil {
		return WrittenPage{}, err
	}
	defer unlock()
	file, err := root.driver.Create(path, content)
	if err != nil {
		return WrittenPage{}, err
	}
	file.Bytes = content
	return s.recordWrite(ctx, root, actor, "create", "", file)
}

// Read reads a page from the root (never only from the index), matched
// without regard to case or normalisation, with or without .md. A page
// whose file differs from its row is indexed again before the answer, and
// one that is gone leaves the index (LEG-842), both over the row's key
// from before the read. Its links and backlinks come from the index after
// that (LEG-839).
func (s *KnowledgeService) Read(ctx context.Context, path string) (KnowledgePageView, error) {
	root, err := s.root(ctx)
	if err != nil {
		return KnowledgePageView{}, err
	}
	before, err := s.db.KnowledgePageByKey(ctx, root.key, readPageKey(path))
	if err != nil && !errors.Is(err, store.ErrKnowledgePageNotFound) {
		return KnowledgePageView{}, fmt.Errorf("read the index: %w", err)
	}
	file, err := readSteady(root.driver, path)
	var kerr *KnowledgeError
	if errors.As(err, &kerr) && kerr.Code == KnowledgePageNotFound {
		s.forgetRead(ctx, root, before)
	}
	if err != nil {
		return KnowledgePageView{}, namedAsAsked(err, path)
	}
	s.refreshRead(ctx, root, before, file)
	links, err := s.db.KnowledgeLinksOf(ctx, root.key, obsidianvault.Fold(file.Path), knowledgeBacklinkLimit)
	if err != nil {
		return KnowledgePageView{}, fmt.Errorf("read the page's links: %w", err)
	}
	return withLinks(viewOf(file), links), nil
}

// Configured says whether this instance has a knowledge base, read from the
// live configuration on each call: a driver is set, whether or not its
// vault can be used now. A configuration that cannot be read has none.
func (s *KnowledgeService) Configured(ctx context.Context) bool {
	if _, ok := boundKnowledgeRoot(ctx); ok {
		return true
	}
	cfg, err := s.settings.Effective(ctx)
	return err == nil && cfg.Knowledge.Driver != ""
}

// Health says whether the knowledge base can be used now, and if not, why.
// Its detail is the message knowledge_unavailable gives for the same cause.
func (s *KnowledgeService) Health(ctx context.Context) KnowledgeHealth {
	if dir, ok := boundKnowledgeRoot(ctx); ok {
		return s.trialHealth(ctx, dir)
	}
	cfg, err := s.settings.Effective(ctx)
	if err != nil {
		return KnowledgeHealth{State: "error", Detail: err.Error()}
	}
	k := cfg.Knowledge
	if k.Driver == "" {
		return KnowledgeHealth{State: "off"}
	}
	h := KnowledgeHealth{
		Configured: true, Driver: k.Driver, Root: knowledgeRootKey(k),
		Vault: knowledgeVaultPath(k.Obsidian.Vault), Folder: knowledgeFolder(k.Obsidian.Folder),
	}
	root, err := s.rootFor(k)
	var kerr *KnowledgeError
	switch {
	case errors.As(err, &kerr) && kerr.state != "":
		h.State, h.Detail = kerr.state, kerr.Message
	case err != nil:
		h.State, h.Detail = "error", err.Error()
	default:
		dh := root.driver.Health()
		h.State, h.Detail = dh.State, dh.Detail
	}
	return h
}

// Attempts and pause of a read that finds the page changing.
const (
	unstableAttempts = 3
	unstablePause    = 50 * time.Millisecond
)

// readSteady reads a page, trying again while it is being written.
func readSteady(driver KnowledgeDriver, path string) (KnowledgeFile, error) {
	var err error
	for attempt := range unstableAttempts {
		if attempt > 0 {
			time.Sleep(unstablePause)
		}
		var file KnowledgeFile
		file, err = driver.Read(path)
		if !errors.Is(err, ErrKnowledgeUnstable) {
			return file, err
		}
	}
	return KnowledgeFile{}, knowledgeErr(KnowledgeUnavailable, err.Error())
}

// writeRecord is a write's row, its attribution taken from the actor.
func (s *KnowledgeService) writeRecord(actor KnowledgeActor, kind, before, after string) store.KnowledgeWrite {
	w := store.KnowledgeWrite{
		Kind: kind, HashBefore: before, HashAfter: after, InstanceID: s.opts.InstanceID,
		Repo: actor.Repo, WrittenAt: s.opts.Now(),
	}
	if actor.Run != "" {
		w.RunID, w.StepID, w.TaskID = actor.Run, actor.Step, actor.RelatedTask
		return w
	}
	w.TaskID, w.ExecutionID, w.AgentTool = actor.Task, actor.Execution, actor.AgentTool
	return w
}

// attribution is the actor's created_by or updated_by block, in its order,
// with empty keys left out.
func (s *KnowledgeService) attribution(actor KnowledgeActor) []obsidianmd.KV {
	pairs := [][2]string{{"instance", s.opts.InstanceID}}
	if actor.Run != "" {
		pairs = append(pairs, [2]string{"run", actor.Run}, [2]string{"step", actor.Step}, [2]string{"task", actor.RelatedTask})
	} else {
		pairs = append(pairs, [2]string{"task", actor.Task}, [2]string{"execution", actor.Execution}, [2]string{"agent_tool", actor.AgentTool})
	}
	pairs = append(pairs, [2]string{"repo", actor.Repo})
	var kv []obsidianmd.KV
	for _, p := range pairs {
		if p[1] != "" {
			kv = append(kv, obsidianmd.KV{Key: p[0], Value: obsidianmd.Str(p[1])})
		}
	}
	return kv
}
