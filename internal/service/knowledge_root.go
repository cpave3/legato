package service

import (
	"context"
	"path"
	"path/filepath"

	"github.com/cpave3/legato/config"
)

// knowledgeRoot is the knowledge base as one call sees it, read from the
// live configuration.
type knowledgeRoot struct {
	driver KnowledgeDriver
	// key is RootKey: the root's absolute path, links resolved.
	key string
	// vaultName is the vault folder's base name, for obsidian:// links.
	vaultName string
	// folder is the root's folder inside the vault, cleaned, "" for the
	// vault.
	folder string
	// vault is the vault's absolute path, links not resolved: links that
	// land outside the root are looked for there.
	vault string
	// trial says the root is an eval trial's (LEG-926), bound by the
	// caller: a scan of it keeps every other root's rows.
	trial bool
}

// knowledge_unavailable when no driver can be made: its message, and the
// health state that goes with it.
var (
	errKnowledgeNoVault = &KnowledgeError{
		Code: KnowledgeUnavailable, Message: "no vault set", state: "vault_not_set",
	}
	errKnowledgeOverlaps = &KnowledgeError{
		Code: KnowledgeUnavailable, Message: "the vault overlaps Legato's data folder", state: "invalid_folder",
	}
)

// RootKey is the one form of "the root" the index keeps: the vault plus the
// folder, ~/ expanded, absolute and cleaned, with links resolved on the
// longest prefix that exists. It works for a path that does not exist, and
// is "" when no vault is set or the configuration cannot be read.
func (s *KnowledgeService) RootKey(ctx context.Context) string {
	if dir, ok := boundKnowledgeRoot(ctx); ok {
		return trialRootKey(dir)
	}
	cfg, err := s.settings.Effective(ctx)
	if err != nil {
		return ""
	}
	return knowledgeRootKey(cfg.Knowledge)
}

func knowledgeRootKey(k config.KnowledgeConfig) string {
	vault := knowledgeVaultPath(k.Obsidian.Vault)
	if vault == "" {
		return ""
	}
	return resolveExisting(filepath.Join(vault, filepath.FromSlash(knowledgeFolder(k.Obsidian.Folder))))
}

// root reads the configuration and makes the driver for one call, or says
// why there is none.
func (s *KnowledgeService) root(ctx context.Context) (knowledgeRoot, error) {
	if dir, ok := boundKnowledgeRoot(ctx); ok {
		return s.trialRoot(ctx, dir)
	}
	cfg, err := s.settings.Effective(ctx)
	if err != nil {
		return knowledgeRoot{}, knowledgeErr(KnowledgeUnavailable, err.Error())
	}
	return s.rootFor(cfg.Knowledge)
}

// rootFor makes the driver for a knowledge configuration, or says why
// there is none.
func (s *KnowledgeService) rootFor(k config.KnowledgeConfig) (knowledgeRoot, error) {
	if k.Driver == "" {
		return knowledgeRoot{}, knowledgeErr(KnowledgeOff, "no knowledge base is set")
	}
	vault := knowledgeVaultPath(k.Obsidian.Vault)
	if vault == "" {
		return knowledgeRoot{}, errKnowledgeNoVault
	}
	if s.overlapsDataDir(vault) {
		return knowledgeRoot{}, errKnowledgeOverlaps
	}
	folder := knowledgeFolder(k.Obsidian.Folder)
	return knowledgeRoot{
		driver:    s.opts.Driver(vault, folder),
		key:       knowledgeRootKey(k),
		vaultName: filepath.Base(vault),
		folder:    folder,
		vault:     vault,
	}, nil
}

// knowledgeFolder cleans the folder setting ("./a//b/" is "a/b"), so the
// driver, the root key and obsidian:// links all name one folder; "" and
// "." are the vault itself.
func knowledgeFolder(folder string) string {
	clean := path.Clean(filepath.ToSlash(folder))
	if clean == "." {
		return ""
	}
	return clean
}

// overlapsDataDir says the vault is, holds or lies inside Legato's data
// folder, links resolved.
func (s *KnowledgeService) overlapsDataDir(vault string) bool {
	if s.opts.DataDir == "" {
		return false
	}
	a, b := resolveExisting(vault), resolveExisting(s.opts.DataDir)
	return within(a, b) || within(b, a)
}

// knowledgeVaultPath expands a leading ~/ and makes the path absolute and
// clean, with no links resolved; "" stays "".
func knowledgeVaultPath(path string) string {
	if path == "" {
		return ""
	}
	path = expandHome(path)
	// codeeval-ignore lost-errors/error-to-success: Abs fails only when the working directory is gone; the vault setting is absolute or ~/ by its check, so the path is used as given.
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

// resolveExisting resolves links on the longest prefix of path that exists
// and puts the rest back as written.
func resolveExisting(path string) string {
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}
