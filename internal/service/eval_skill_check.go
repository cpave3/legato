package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The skill_check scorer (LEG-929, spec LEG-905 § Scorers): a managed
// skill's check script (v1: clean-ui's scripts/slop-scan.sh) run on the
// files an eval-started trial changed. It reads the trial's kept files
// (EvalArtifacts), never its world, so a re-score gives the same result:
// they are written to a folder of their own, and the script runs from the
// skills folder (never an execution's copy) in a sandbox of its own, as a
// plugin's action runs: that folder and the skill read-only, an empty home
// and /tmp, no network, no broker, no credential, none of the operator's
// environment. It is given the files' paths explicitly.
//
// The script's output says the score: "NO signal was checked" is unknown;
// "== <ID> <title> (<n>) ==" groups are candidates, a fail with their
// count; "no candidates" (or no files of its kind to scan) is a pass; a
// check it could not run, with no candidate, is unknown. A skill that is
// off, missing or in error is unknown, and so is a trial whose changed
// files were not all kept.

const (
	// EvalSkillCheckTimeout bounds one run of a check script, inside the
	// score's own EvalScoreTimeout.
	EvalSkillCheckTimeout = 25 * time.Second
	// skillMount is where a check's sandbox shows the skill's folder.
	skillMount = "/legato/skill"
	// skillCheckFolder starts the name of a check's folder of files, under
	// <data_dir>/eval-scratch.
	skillCheckFolder = "skillcheck-"
)

// The reasons of a skill_check score that is not scored.
const (
	// EvalSkillCheckNotATrial: the run is no eval-started trial, so it has
	// no changed files kept.
	EvalSkillCheckNotATrial = "not_a_trial"
	// EvalSkillCheckAwaitingArtifacts: the trial's artifacts are not kept
	// yet; its run ended and they are kept before its world goes.
	EvalSkillCheckAwaitingArtifacts = "awaiting_trial_artifacts"
	// EvalSkillCheckNoArtifacts: the trial ended with nothing kept.
	EvalSkillCheckNoArtifacts = "no_artifacts_kept"
	// EvalSkillCheckFilesNotKept: some changed files were not kept (over
	// EvalArtifactCap), so the check would see only part of the change.
	EvalSkillCheckFilesNotKept = "changed_files_not_kept"
	// EvalSkillCheckSkill: the skill is off, missing or in error.
	EvalSkillCheckSkill = "skill_unusable"
	// EvalSkillCheckNothingChecked: the script checked no signal.
	EvalSkillCheckNothingChecked = "nothing_checked"
	// EvalSkillCheckScript: the script could not be run, or failed.
	EvalSkillCheckScript = "script_failed"
)

// EvalSkills are the managed skills a check names: SkillService.
type EvalSkills interface {
	List(ctx context.Context) ([]Skill, error)
}

// EvalSkillCheck scores skill_check scorers.
type EvalSkillCheck struct {
	db      *store.Store
	skills  EvalSkills
	sandbox PluginSandbox
	timeout time.Duration
}

// NewEvalSkillCheck makes the skill_check scorer kind. Its scripts run in
// box (a plugin action's sandbox; Base names the host's folders, and its
// DataDir holds the check's folder of files).
func NewEvalSkillCheck(db *store.Store, skills EvalSkills, box PluginSandbox) *EvalSkillCheck {
	return &EvalSkillCheck{db: db, skills: skills, sandbox: box, timeout: EvalSkillCheckTimeout}
}

func unknownScore(reason string) workflowengine.ScoreOutcome {
	return workflowengine.ScoreOutcome{Status: workflowengine.ScoreUnknown, Reason: reason}
}

// Score is the skill_check kind (EvalScoring.SetKind).
func (c *EvalSkillCheck) Score(ctx context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
	trial, err := c.db.EvalTrialOfRun(ctx, req.Run.ID)
	if errors.Is(err, store.ErrNotFound) {
		return unknownScore(EvalSkillCheckNotATrial + ": a skill_check checks what an eval-started trial changed")
	}
	if err != nil {
		return unknownScore(EvalSkillCheckNoArtifacts + ": " + err.Error())
	}
	set, _, err := c.db.EvalTrialArtifacts(ctx, trial.ID)
	if err != nil {
		return unknownScore(EvalSkillCheckNoArtifacts + ": " + err.Error())
	}
	switch {
	case set.KeptMs == 0 && trial.WorldDir != "":
		return workflowengine.ScoreOutcome{Status: workflowengine.ScorePending, Reason: EvalSkillCheckAwaitingArtifacts}
	case set.KeptMs == 0:
		return unknownScore(EvalSkillCheckNoArtifacts)
	case set.Reason != "":
		return unknownScore(set.Reason)
	case !set.FilesComplete:
		return unknownScore(fmt.Sprintf("%s: the changed files were over %d MiB, and the check would see only part of them", EvalSkillCheckFilesNotKept, EvalArtifactCap>>20))
	}
	skill, problem := c.skill(ctx, req.Scorer.Skill)
	if problem != "" {
		return unknownScore(EvalSkillCheckSkill + ": " + problem)
	}
	files, err := c.db.EvalTrialArtifactFiles(ctx, trial.ID, store.EvalArtifactFile)
	if err != nil {
		return unknownScore(EvalSkillCheckNoArtifacts + ": " + err.Error())
	}
	var checked []store.EvalTrialArtifactFile
	for _, f := range files {
		if f.Kept && f.Content != nil && f.Status != "deleted" {
			checked = append(checked, f)
		}
	}
	if len(checked) == 0 {
		// A check that checked nothing is no pass (spec LEG-905 story 28).
		return unknownScore(EvalSkillCheckNothingChecked + ": the trial changed no file to check")
	}
	run, err := c.run(ctx, skill, req.Scorer.Script, checked)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return workflowengine.ScoreOutcome{Status: workflowengine.ScoreError, Code: workflowengine.ScoreErrorTimeout, Reason: "the check script ran out of time"}
		}
		return unknownScore(EvalSkillCheckScript + ": " + err.Error())
	}
	return SkillCheckOutcome(run)
}

// skill is the named skill's folder, or why it cannot be used.
func (c *EvalSkillCheck) skill(ctx context.Context, name string) (string, string) {
	if c.skills == nil {
		return "", "this Legato has no skills folder"
	}
	list, err := c.skills.List(ctx)
	if err != nil {
		return "", err.Error()
	}
	for _, s := range list {
		switch {
		case s.Name != name:
			continue
		case !s.OK():
			return "", fmt.Sprintf("skill %q is not usable: %s", name, s.Err)
		case !s.Enabled:
			return "", fmt.Sprintf("skill %q is off", name)
		}
		return HostFS{}.Real(s.Path), ""
	}
	return "", fmt.Sprintf("no skill named %q", name)
}

// run writes the files to a folder of their own and runs the script on
// them in its sandbox.
func (c *EvalSkillCheck) run(ctx context.Context, skillDir, script string, files []store.EvalTrialArtifactFile) (*PluginRun, error) {
	if !safeFixturePath(filepath.ToSlash(script)) {
		return nil, fmt.Errorf("%q is not a path inside the skill", script)
	}
	if info, err := os.Lstat(filepath.Join(skillDir, filepath.FromSlash(script))); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("the skill has no script %s", script)
	}
	if err := c.sandbox.available(); err != nil {
		return nil, err
	}
	base := c.sandbox.Base
	if base.DataDir == "" {
		return nil, errors.New("this Legato has no data folder to write the check's files in")
	}
	id, err := pluginScratchID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base.DataDir, EvalScratchFolder, skillCheckFolder+strings.TrimPrefix(id, pluginScratchPrefix))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("evals: removing a skill check's files: %v", err)
		}
	}()
	paths, err := writeCheckFiles(dir, files)
	if err != nil {
		return nil, err
	}
	in := SandboxPlanInput{
		Home: base.Home, DataDir: base.DataDir, ConfigPath: base.ConfigPath, XDGConfigHome: base.XDGConfigHome, RuntimeDir: base.RuntimeDir, ScratchDir: base.ScratchDir,
		SkillsDir: base.SkillsDir, ManagedHooksDir: base.ManagedHooksDir, PluginsDir: base.PluginsDir,
		AgentState: c.sandbox.agentState(), FS: base.FS,
		ExecutionID: id, WorkDir: dir, ReadOnlyCheckout: true, Action: true,
	}
	scratch, err := makePluginScratch(in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := scratch.Remove(id); err != nil {
			log.Printf("evals: removing a skill check's scratch folder: %v", err)
		}
	}()
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		return nil, err
	}
	plan.Mounts = append(plan.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: skillDir, Dest: skillMount})
	plan.Setenv["HOME"] = in.Home
	argv, err := c.sandbox.Backend.Wrap(plan, append([]string{path.Join(skillMount, filepath.ToSlash(script))}, paths...))
	if err != nil {
		return nil, err
	}
	run, err := runAction(ctx, "skill_check", argv, nil, c.timeout)
	if err != nil {
		return nil, err
	}
	if run.TimedOut {
		return nil, context.DeadlineExceeded
	}
	return run, nil
}

// writeCheckFiles writes the kept files under dir, never outside it, and
// returns their paths there.
func writeCheckFiles(dir string, files []store.EvalTrialArtifactFile) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var paths []string
	for _, f := range files {
		rel := filepath.FromSlash(f.Path)
		if !safeFixturePath(f.Path) {
			return nil, fmt.Errorf("kept file %q is not a path inside the checkout", f.Path)
		}
		if parent := filepath.Dir(rel); parent != "." {
			if err := root.MkdirAll(parent, 0o700); err != nil {
				return nil, err
			}
		}
		if err := root.WriteFile(rel, f.Content, 0o600); err != nil {
			return nil, err
		}
		paths = append(paths, filepath.Join(dir, rel))
	}
	return paths, nil
}

var (
	candidateGroup = regexp.MustCompile(`(?m)^== (\S+) .*\((\d+)\) ==\s*$`)
)

// SkillCheckOutcome reads a check script's run: the slop scan's contract
// (see EvalSkillCheck).
func SkillCheckOutcome(run *PluginRun) workflowengine.ScoreOutcome {
	out := run.Stdout
	if run.ExitCode != 0 {
		return unknownScore(fmt.Sprintf("%s: the script exited %d: %s", EvalSkillCheckScript, run.ExitCode, lastLines(run.Stderr+run.Stdout)))
	}
	if strings.Contains(out, "NO signal was checked") {
		return unknownScore(EvalSkillCheckNothingChecked + ": " + lastLines(out))
	}
	notRun := strings.Contains(out, "NOT run")
	count := 0
	var groups []string
	for _, m := range candidateGroup.FindAllStringSubmatch(out, -1) {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		count += n
		groups = append(groups, fmt.Sprintf("%s (%d)", m[1], n))
	}
	pass, value := false, 0.0
	switch {
	case count > 0:
		reason := fmt.Sprintf("%d candidate(s): %s", count, strings.Join(groups, ", "))
		if notRun {
			reason += "; some checks could not run"
		}
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreScored, Pass: &pass, Value: &value, Reason: reason}
	case notRun:
		return unknownScore(EvalSkillCheckNothingChecked + ": some checks could not run and none found a candidate: " + lastLines(out))
	case strings.Contains(out, "no UI files to scan"):
		// None of the files was one the script checks: it checked nothing.
		return unknownScore(EvalSkillCheckNothingChecked + ": " + lastLines(out))
	case strings.Contains(out, "no candidates"):
		pass, value = true, 1
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreScored, Pass: &pass, Value: &value, Reason: "no candidates"}
	}
	return unknownScore(EvalSkillCheckScript + ": its output said neither candidates nor none: " + lastLines(out))
}

// lastLines is the end of a script's output, for a reason.
func lastLines(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-3):], " / ")
}

// SkillScriptHash is a skill_check script's content hash, for its scorer's
// digest (EvalServiceOptions.SkillScriptHash): a changed script re-keys its
// scores. skillsDir is the skills folder; the script is read from it, never
// through a link out of the skill.
func SkillScriptHash(skillsDir string) func(skill, script string) (string, error) {
	return func(skill, script string) (string, error) {
		if skillsDir == "" || !safeFixturePath(skill) || strings.Contains(skill, "/") || !safeFixturePath(filepath.ToSlash(script)) {
			return "", fmt.Errorf("no script %s in skill %s", script, skill)
		}
		root, err := os.OpenRoot(HostFS{}.Real(filepath.Join(skillsDir, skill)))
		if err != nil {
			return "", err
		}
		defer root.Close()
		data, err := root.ReadFile(filepath.FromSlash(script))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		return "sha256:" + hex.EncodeToString(sum[:]), nil
	}
}
