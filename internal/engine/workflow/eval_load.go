package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EvalFolders are the evals/ folders beside workflows folders (as Folders
// lists them, in the same precedence): ~/.legato/evals beside the legacy
// folder, <config>/evals beside the XDG one, <primary_dir>/.legato/evals
// for each repository and .legato/evals in the project. Each keeps its
// workflows folder's ID and label; the XDG folder's ID is "global".
func EvalFolders(workflowFolders []Folder) []Folder {
	out := make([]Folder, 0, len(workflowFolders))
	for _, folder := range workflowFolders {
		folder.Path = filepath.Join(filepath.Dir(folder.Path), "evals")
		out = append(out, folder)
	}
	return out
}

// XDGEvalFolder is the ID of the folder command references may come
// from: the evals folder beside the XDG workflows folder.
const XDGEvalFolder = "global"

// LoadedEval is one eval file as loaded: its definition when it decodes,
// whether it is valid (no error among its diagnostics), its digests, and
// where it is. An invalid eval is listed with its problems and starts no
// trial.
type LoadedEval struct {
	// Name is the eval's name, or its file's name without .eval.yaml when
	// the file does not decode.
	Name   string `json:"name"`
	Path   string `json:"path"`
	Folder string `json:"folder,omitempty"`
	// Eval is nil when the file does not decode.
	Eval        *Eval        `json:"definition,omitempty"`
	Valid       bool         `json:"valid"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// Digest is the eval digest (EvalDigest); ScorerDigests each scorer's
	// (ScorerDigest), by name. Both are set whenever the file decodes.
	Digest        string            `json:"digest,omitempty"`
	ScorerDigests map[string]string `json:"scorer_digests,omitempty"`
	// Shadows are the files of the same name an earlier folder had, which
	// this one replaces, earliest first.
	Shadows []string `json:"shadows,omitempty"`
}

// Errors are its diagnostics of severity error.
func (l LoadedEval) Errors() []Diagnostic { return l.withSeverity(SeverityError) }

// Warnings are its diagnostics of severity warning.
func (l LoadedEval) Warnings() []Diagnostic { return l.withSeverity(SeverityWarning) }

func (l LoadedEval) withSeverity(severity Severity) []Diagnostic {
	var out []Diagnostic
	for _, d := range l.Diagnostics {
		if d.Severity == severity {
			out = append(out, d)
		}
	}
	return out
}

// EvalCheck is a check of a decoded eval that needs what the engine does
// not know (tiers and profiles in the configuration, an agent tool's
// capabilities, the usage rules): its diagnostics, anchored with
// Eval.Diagnostic.
type EvalCheck func(*Eval) []Diagnostic

// EvalLoad is what LoadEvals reads: the eval folders in increasing
// precedence, the workflows they may name, and the checks the caller
// adds. SkillScriptHash, when set, gives a skill_check scorer's script's
// content hash for its digest; without it the digest names the script
// only.
type EvalLoad struct {
	Folders         []Folder
	Workflows       []*Definition
	Checks          []EvalCheck
	SkillScriptHash func(skill, script string) (string, error)
}

// LoadEvals reads every eval file of the folders, a later folder's
// replacing an earlier one's of the same name, checks each against the
// workflows and the evals beside it (at most one rotate eval per subject
// workflow), and returns them by name.
func LoadEvals(load EvalLoad) []LoadedEval {
	byName := map[string]*LoadedEval{}
	for _, folder := range load.Folders {
		if folder.Path == "" {
			continue
		}
		entries, err := os.ReadDir(folder.Path)
		if err != nil {
			if !os.IsNotExist(err) {
				byName[folder.Path] = &LoadedEval{Name: folder.Path, Path: folder.Path, Folder: folder.ID, Diagnostics: []Diagnostic{{Severity: SeverityError, Message: err.Error(), Line: 1, Column: 1, EndLine: 1, EndColumn: 2}}}
			}
			continue
		}
		seen := map[string]string{}
		for _, entry := range entries {
			if entry.IsDir() || !isEvalFile(entry.Name()) {
				continue
			}
			path := filepath.Join(folder.Path, entry.Name())
			loaded := loadEvalFile(load, folder, path)
			if _, twice := seen[loaded.Name]; twice {
				winner := byName[loaded.Name]
				winner.Valid = false
				winner.Diagnostics = append(winner.Diagnostics, Diagnostic{Severity: SeverityError, Message: fmt.Sprintf("eval %q is also defined in %s, in the same folder", loaded.Name, filepath.Base(path)), Path: "name", Line: 1, Column: 1, EndLine: 1, EndColumn: 2})
				continue
			}
			seen[loaded.Name] = path
			if earlier, ok := byName[loaded.Name]; ok {
				loaded.Shadows = append(append([]string{}, earlier.Shadows...), earlier.Path)
			}
			byName[loaded.Name] = &loaded
		}
	}
	out := make([]LoadedEval, 0, len(byName))
	for _, loaded := range byName {
		out = append(out, *loaded)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	checkRotateSubjects(out)
	return out
}

// LoadEvalFile checks one eval file, as LoadEvals would in its folder (a
// file in none of load's folders is checked as if in a folder of its
// own, which is not the XDG one), without the evals beside it.
func LoadEvalFile(load EvalLoad, path string) LoadedEval {
	folder := Folder{Path: filepath.Dir(path)}
	for _, f := range load.Folders {
		if filepath.Clean(f.Path) == filepath.Clean(folder.Path) {
			folder = f
		}
	}
	return loadEvalFile(load, folder, path)
}

// HasEvalFiles says whether any of the folders holds an eval file, or one
// cannot be read (which LoadEvals reports): with neither, LoadEvals finds
// nothing, so a caller need not gather the workflows it checks evals
// against.
func HasEvalFiles(folders []Folder) bool {
	for _, folder := range folders {
		if folder.Path == "" {
			continue
		}
		entries, err := os.ReadDir(folder.Path)
		if err != nil {
			if !os.IsNotExist(err) {
				return true
			}
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() && isEvalFile(entry.Name()) {
				return true
			}
		}
	}
	return false
}

func isEvalFile(name string) bool {
	return strings.HasSuffix(name, EvalSuffix) || strings.HasSuffix(name, ".eval.yml")
}

func evalFileName(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(strings.TrimSuffix(base, EvalSuffix), ".eval.yml")
}

func loadEvalFile(load EvalLoad, folder Folder, path string) LoadedEval {
	loaded := LoadedEval{Name: evalFileName(path), Path: path, Folder: folder.ID}
	data, err := os.ReadFile(path)
	if err != nil {
		loaded.Diagnostics = []Diagnostic{{Severity: SeverityError, Message: err.Error(), Line: 1, Column: 1, EndLine: 1, EndColumn: 2}}
		return loaded
	}
	e, diagnostics := CheckEval(path, data)
	loaded.Diagnostics = diagnostics
	if e == nil {
		return loaded
	}
	loaded.Eval = e
	if e.Name != "" {
		loaded.Name = e.Name
	}
	problems, warnings := e.envProblems(EvalEnv{Workflows: load.Workflows, XDG: folder.ID == XDGEvalFolder, Dir: folder.Path})
	for _, problem := range problems {
		loaded.Diagnostics = append(loaded.Diagnostics, e.Diagnostic(SeverityError, problem.Path, problem.Error()))
	}
	for _, warning := range warnings {
		loaded.Diagnostics = append(loaded.Diagnostics, e.Diagnostic(SeverityWarning, warning.Path, warning.Error()))
	}
	for _, check := range load.Checks {
		loaded.Diagnostics = append(loaded.Diagnostics, check(e)...)
	}
	loaded.ScorerDigests = make(map[string]string, len(e.Scorers))
	for _, s := range e.Scorers {
		loaded.ScorerDigests[s.Name] = ScorerDigest(s, folder.Path, load.SkillScriptHash)
	}
	loaded.Digest = EvalDigest(e, loaded.ScorerDigests)
	loaded.Valid = len(loaded.Errors()) == 0
	if loaded.Diagnostics == nil {
		loaded.Diagnostics = []Diagnostic{}
	}
	return loaded
}

// checkRotateSubjects refuses a second rotate eval of one subject
// workflow: each real run takes one variant, so two could not both rotate
// it. Every such eval gets the error, since neither may win silently.
func checkRotateSubjects(evals []LoadedEval) {
	rotating := map[string][]int{}
	for i, loaded := range evals {
		if e := loaded.Eval; e != nil && e.Mode == EvalModeRotate && e.Subject.Workflow != "" {
			rotating[e.Subject.Workflow] = append(rotating[e.Subject.Workflow], i)
		}
	}
	for workflow, indexes := range rotating {
		if len(indexes) < 2 {
			continue
		}
		for _, i := range indexes {
			var others []string
			for _, j := range indexes {
				if j != i {
					others = append(others, evals[j].Name)
				}
			}
			evals[i].Valid = false
			evals[i].Diagnostics = append(evals[i].Diagnostics, evals[i].Eval.Diagnostic(SeverityError, "mode", fmt.Sprintf("workflow %q is rotated by %s too: at most one rotate eval per workflow", workflow, strings.Join(others, ", "))))
		}
	}
}

// EvalDigest hashes an eval's normalized definition (its JSON, without
// its source) with its scorers' digests, so a change to a scorer's rubric
// or schema changes it too. A trial records it with its snapshot.
func EvalDigest(e *Eval, scorerDigests map[string]string) string {
	normal := *e
	normal.Source = ""
	data, _ := json.Marshal(struct {
		Eval    Eval              `json:"eval"`
		Scorers map[string]string `json:"scorers"`
	}{normal, scorerDigests})
	return digestOf(data)
}

// ScorerDigest hashes a scorer: its normalized JSON, its kind's version
// (ScorerKindVersions), the content of the files it names in dir (a
// schema, a rubric), and for a skill_check its script's content hash
// when scriptHash gives one. Scores are kept per scorer digest, so
// editing one scorer re-keys its scores and no other's.
func ScorerDigest(s Scorer, dir string, scriptHash func(skill, script string) (string, error)) string {
	files := map[string]string{}
	hashFile := func(rel string) {
		if rel == "" {
			return
		}
		if data, err := os.ReadFile(filepath.Join(dir, rel)); err == nil {
			files[rel] = digestOf(data)
		} else {
			files[rel] = "missing"
		}
	}
	if s.Check != nil {
		hashFile(s.Check.Schema)
	}
	hashFile(s.Rubric)
	script := ""
	if s.Kind == ScorerKindSkillCheck && scriptHash != nil {
		if hash, err := scriptHash(s.Skill, s.Script); err == nil {
			script = hash
		} else {
			script = "missing"
		}
	}
	data, _ := json.Marshal(struct {
		Scorer      Scorer            `json:"scorer"`
		KindVersion int               `json:"kind_version"`
		Files       map[string]string `json:"files,omitempty"`
		Script      string            `json:"script,omitempty"`
	}{s, ScorerKindVersions[s.Kind], files, script})
	return digestOf(data)
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
