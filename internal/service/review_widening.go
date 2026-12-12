package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The built-in Widening modules (LEG-1082): config-fingerprint and
// base-moved. No built-in preset holds them yet; a preset names them. Both
// are deterministic: what they compare is read when the pass starts
// (wideningInput) and recorded with it.

// builtinWideningModules are registered with the built-in review modules
// (BuiltinReviewModules), outside legato-v1.
var builtinWideningModules = []ReviewModule{
	{Stage: ReviewWideningStage, Name: "config-fingerprint", Version: 1, Deterministic: true, Impl: configFingerprintWidening{}},
	{Stage: ReviewWideningStage, Name: "base-moved", Version: 1, Deterministic: true, Impl: baseMovedWidening{}},
}

// ReviewConfigFingerprint is what a pass's reviewer ran with, recorded with
// the pass (review_loop_passes.config_fingerprint): the review preset's
// digest, the resolved reviewer settings, and the reviewer skill with a
// hash of its folder's files ("" when the skill is not on this machine,
// "unreadable" when its files could not be read).
type ReviewConfigFingerprint struct {
	PresetDigest string `json:"preset_digest"`
	Agent        string `json:"agent"`
	Model        string `json:"model,omitempty"`
	Tier         string `json:"tier,omitempty"`
	Account      string `json:"account,omitempty"`
	Skill        string `json:"skill,omitempty"`
	SkillHash    string `json:"skill_hash,omitempty"`
}

// skillUnreadable is the skill hash of a skill whose files could not be
// read.
const skillUnreadable = "unreadable"

// configFingerprint is a starting pass's fingerprint under preset, with
// its settings (newPassSettings).
func (s *ReviewPassService) configFingerprint(ctx context.Context, preset ResolvedReviewPreset, settings ReviewPassSettings) ReviewConfigFingerprint {
	fp := ReviewConfigFingerprint{PresetDigest: preset.Digest(), Agent: settings.Agent, Model: settings.Model,
		Tier: settings.Tier, Account: settings.Account, Skill: settings.Skill}
	if settings.Skill == "" || s.opts.SkillHash == nil {
		return fp
	}
	hash, err := s.opts.SkillHash(ctx, settings)
	if err != nil {
		// codeeval-ignore lost-errors/log-and-continue: the pass goes on; a skill it could not read is recorded as unreadable, which widens the next pass that reads it
		log.Printf("review passes: hashing the skill %s: %v", settings.Skill, err)
		hash = skillUnreadable
	}
	fp.SkillHash = hash
	return fp
}

// encodeConfigFingerprint is a fingerprint as the pass records it.
func encodeConfigFingerprint(fp ReviewConfigFingerprint) (*string, error) {
	raw, err := json.Marshal(fp)
	if err != nil {
		return nil, err
	}
	out := string(raw)
	return &out, nil
}

// passConfigFingerprint is the fingerprint a pass recorded; nil when it
// recorded none (a pass from before) or it does not decode.
func passConfigFingerprint(p store.HandoffReviewPass) *ReviewConfigFingerprint {
	if p.ConfigFingerprint == nil {
		return nil
	}
	var fp ReviewConfigFingerprint
	// codeeval-ignore lost-errors/fallback: a fingerprint that does not decode is one there is not, which config-fingerprint widens on
	if json.Unmarshal([]byte(*p.ConfigFingerprint), &fp) != nil {
		return nil
	}
	return &fp
}

// wideningInput is what the Widening modules are given as a pass starts:
// with a baseline, its pins (with each layer's base branch) and its
// fingerprint.
func (s *ReviewPassService) wideningInput(ctx context.Context, in ReviewStageInput, baseline ReviewBaseline, fp ReviewConfigFingerprint) (ReviewWideningInput, error) {
	out := ReviewWideningInput{ReviewStageInput: in, Baseline: baseline, Fingerprint: fp}
	if baseline.Pass == 0 {
		return out, nil
	}
	base, err := s.db.GetHandoffReviewPass(ctx, in.Loop.TaskID, baseline.Pass)
	if err != nil {
		return out, fmt.Errorf("reading pass %d: %w", baseline.Pass, err)
	}
	out.BaselineFingerprint = passConfigFingerprint(*base)
	if out.BaselineLayers, err = s.db.ListHandoffReviewPRs(ctx, in.Loop.TaskID, baseline.Pass); err != nil {
		return out, fmt.Errorf("reading pass %d's pull requests: %w", baseline.Pass, err)
	}
	return out, nil
}

// configFingerprintWidening is the config-fingerprint module: a pass is
// reviewed in full when what its reviewer runs with is not what its
// baseline pass's ran with (the preset, the reviewer's tool, model, tier
// or account, the skill or its files), or the baseline pass recorded none.
type configFingerprintWidening struct{}

func (configFingerprintWidening) Widen(_ context.Context, in ReviewWideningInput) (ReviewWidening, error) {
	since := in.Baseline.Pass
	if since == 0 {
		return ReviewWidening{}, nil
	}
	was := in.BaselineFingerprint
	if was == nil {
		return ReviewWidening{Full: true, Reason: fmt.Sprintf("pass %d recorded no configuration fingerprint to compare with", since)}, nil
	}
	now := in.Fingerprint
	var reasons []string
	if now.PresetDigest != was.PresetDigest {
		reasons = append(reasons, fmt.Sprintf("the review preset changed since pass %d", since))
	}
	for _, f := range []struct{ what, was, now string }{
		{"tool", was.Agent, now.Agent}, {"model", was.Model, now.Model}, {"tier", was.Tier, now.Tier}, {"account", was.Account, now.Account},
	} {
		if f.was != f.now {
			reasons = append(reasons, fmt.Sprintf("the reviewer's %s changed since pass %d (%s to %s)", f.what, since, settingOrNone(f.was), settingOrNone(f.now)))
		}
	}
	switch {
	case now.Skill != was.Skill:
		reasons = append(reasons, fmt.Sprintf("the reviewer's skill changed since pass %d (%s to %s)", since, settingOrNone(was.Skill), settingOrNone(now.Skill)))
	case now.SkillHash != was.SkillHash:
		reasons = append(reasons, fmt.Sprintf("the skill %s changed since pass %d", now.Skill, since))
	}
	return ReviewWidening{Full: len(reasons) > 0, Reason: strings.Join(reasons, "; ")}, nil
}

// settingOrNone is a reviewer setting as a reason names it.
func settingOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// baseMovedWidening is the base-moved module: a pass is reviewed in full
// when a layer's base branch is not the one its baseline pass pinned (the
// pull request was retargeted). A merge-base that moved does not widen:
// the rebase carry and the range-diffs cover that. A layer the baseline did
// not pin is new in full already.
type baseMovedWidening struct{}

func (baseMovedWidening) Widen(_ context.Context, in ReviewWideningInput) (ReviewWidening, error) {
	if in.Baseline.Pass == 0 {
		return ReviewWidening{}, nil
	}
	bases := map[int]string{}
	for _, pr := range in.BaselineLayers {
		bases[pr.Number] = pr.Base
	}
	var reasons []string
	for _, pr := range in.Layers {
		if was, ok := bases[pr.Number]; ok && was != pr.Base {
			reasons = append(reasons, fmt.Sprintf("#%d was retargeted from %s to %s since pass %d", pr.Number, was, pr.Base, in.Baseline.Pass))
		}
	}
	return ReviewWidening{Full: len(reasons) > 0, Reason: strings.Join(reasons, "; ")}, nil
}

// ReviewSkillHash hashes a reviewer skill's folder (ReviewPassOptions
// .SkillHash): the agent tools' own under home first, as AgentSkills finds
// them, then Legato's skills folder managed. A skill in neither is "".
// The hash covers each file's path and content and each link's target,
// read through an os.Root: a link is not followed.
func ReviewSkillHash(home, managed string) func(ctx context.Context, settings ReviewPassSettings) (string, error) {
	return func(_ context.Context, settings ReviewPassSettings) (string, error) {
		name := settings.Skill
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return "", fmt.Errorf("%q is not a skill's name", name)
		}
		var dirs []string
		if home != "" {
			for _, dir := range agentSkillDirs {
				dirs = append(dirs, filepath.Join(home, dir, name))
			}
		}
		if managed != "" {
			dirs = append(dirs, filepath.Join(managed, name))
		}
		for _, dir := range dirs {
			if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
				return hashSkillFolder(dir)
			}
		}
		return "", nil
	}
}

// hashSkillFolder is "sha256:<hex>" over a folder's files and links, in
// the order fs.WalkDir gives them.
func hashSkillFolder(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	h := sha256.New()
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := root.Readlink(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "link %q %q\n", path, target)
		case d.Type().IsRegular():
			sum, err := hashRootFile(root, path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "file %q %s\n", path, sum)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func hashRootFile(root *os.Root, path string) (string, error) {
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
