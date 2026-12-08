package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// A trial's knowledge root (LEG-926): a folder of Legato's own that an eval
// trial reads and writes instead of the operator's vault. Every knowledge
// call (read, search, write, health, scan) resolves its root from the
// caller: one bound with WithKnowledgeRoot uses that root, any other the
// configured vault. The index keeps each root's rows apart, and a scan of
// either keeps the other's (store.DropOtherOperatorRoots). See
// docs/ai/knowledge.md § Roots.

type knowledgeRootBinding struct{}

// WithKnowledgeRoot binds the knowledge calls made with ctx to a trial's
// root, the folder AddTrialRoot made. A root that no trial added, or one
// removed, is knowledge_unavailable: a binding never reaches the vault.
func WithKnowledgeRoot(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, knowledgeRootBinding{}, dir)
}

// KnowledgeRootBound is the trial root ctx is bound to, and whether it is.
func KnowledgeRootBound(ctx context.Context) (string, bool) {
	return boundKnowledgeRoot(ctx)
}

func boundKnowledgeRoot(ctx context.Context) (string, bool) {
	dir, ok := ctx.Value(knowledgeRootBinding{}).(string)
	return dir, ok && dir != ""
}

// trialRootKey is a trial root's key: absolute, clean, links resolved.
func trialRootKey(dir string) string {
	return resolveExisting(knowledgeVaultPath(dir))
}

// errKnowledgeNoTrialRoot: a binding to a root no trial has now.
var errKnowledgeNoTrialRoot = &KnowledgeError{
	Code: KnowledgeUnavailable, Message: "this knowledge root is no trial's, or the trial's world was removed", state: "root_missing",
}

// trialRoot is the driver of a bound root, which must be a trial's.
func (s *KnowledgeService) trialRoot(ctx context.Context, dir string) (knowledgeRoot, error) {
	key := trialRootKey(dir)
	rec, err := s.db.KnowledgeRootByPath(ctx, key)
	switch {
	case errors.Is(err, store.ErrKnowledgeRootNotFound):
		return knowledgeRoot{}, errKnowledgeNoTrialRoot
	case err != nil:
		return knowledgeRoot{}, knowledgeErr(KnowledgeUnavailable, err.Error())
	case rec.Kind != store.KnowledgeRootTrial:
		return knowledgeRoot{}, errKnowledgeNoTrialRoot
	}
	vault := knowledgeVaultPath(dir)
	return knowledgeRoot{driver: s.opts.Driver(vault, ""), key: key, vaultName: filepath.Base(vault), vault: vault, trial: true}, nil
}

// trialHealth is a bound root's health: always configured, with the
// Obsidian driver over the folder.
func (s *KnowledgeService) trialHealth(ctx context.Context, dir string) KnowledgeHealth {
	h := KnowledgeHealth{Configured: true, Driver: config.KnowledgeDriverObsidian, Root: trialRootKey(dir), Vault: knowledgeVaultPath(dir)}
	root, err := s.trialRoot(ctx, dir)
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

// AddTrialRoot makes an eval trial's knowledge root at dir (an empty
// folder, made when missing) and records it as the trial's, so scans of
// the operator's vault keep its rows. It returns the root's key; bind
// calls to it with WithKnowledgeRoot.
func (s *KnowledgeService) AddTrialRoot(ctx context.Context, trial, dir string) (string, error) {
	if trial == "" || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("a trial's knowledge root needs the trial and an absolute folder")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("make the trial's knowledge root: %w", err)
	}
	key := trialRootKey(dir)
	if rec, err := s.db.KnowledgeRootByPath(ctx, key); err == nil && rec.Kind != store.KnowledgeRootTrial {
		return "", fmt.Errorf("%s is the operator's knowledge root, not a trial's", key)
	}
	if err := s.db.AddKnowledgeRoot(ctx, store.KnowledgeRoot{Root: key, Kind: store.KnowledgeRootTrial, Trial: trial}); err != nil {
		return "", fmt.Errorf("record the trial's knowledge root: %w", err)
	}
	return key, nil
}

// RemoveTrialRoot drops a trial root's rows and record, then its folder.
// Write records are kept. A root that is the operator's is refused.
func (s *KnowledgeService) RemoveTrialRoot(ctx context.Context, dir string) error {
	key := trialRootKey(dir)
	rec, err := s.db.KnowledgeRootByPath(ctx, key)
	switch {
	case errors.Is(err, store.ErrKnowledgeRootNotFound):
	case err != nil:
		return err
	case rec.Kind != store.KnowledgeRootTrial:
		return fmt.Errorf("%s is the operator's knowledge root, not a trial's", key)
	}
	lock := s.scanLock(key)
	lock.Lock()
	defer lock.Unlock()
	if err := s.db.RemoveKnowledgeRoot(ctx, key); err != nil {
		return fmt.Errorf("drop the trial root's rows: %w", err)
	}
	s.forgetRootState(key)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove the trial's knowledge root: %w", err)
	}
	return nil
}
