package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"gopkg.in/yaml.v3"
)

// Reference snapshots (LEG-913, spec LEG-905 § Scorers): the data an
// eval's scorers compare a run with, read once when the run starts and
// kept by digest, so a scorer sees what was true before the run and a
// re-score sees the same. A reference is a file beside the eval, an engram
// identity's memories with tags, or a command's output (an eval in the XDG
// folder only). A run with no snapshot scores reference.* unknown.

const (
	// EvalReferencesFolder is the folder, under the data folder, that holds
	// the managed copies, each named by its digest.
	EvalReferencesFolder = "eval-references"
	// EvalReferenceMaxBytes bounds what a reference reads: a file, or a
	// command's output.
	EvalReferenceMaxBytes = 4 << 20
	// EvalCommandTimeout bounds a command reference.
	EvalCommandTimeout = 30 * time.Second
	// evalCommandStderr is how much of a failed command's stderr its error
	// keeps.
	evalCommandStderr = 1 << 10
)

// The kinds of reference.
const (
	EvalReferenceFile    = "file"
	EvalReferenceEngram  = "engram"
	EvalReferenceCommand = "command"
)

// EvalReferenceNoSnapshot is why a reference a run has no snapshot of is
// unknown.
const EvalReferenceNoSnapshot = "no_reference_snapshot"

// EvalMemories reads an engram identity's memories (engram.Runner,
// through EngramService.In).
type EvalMemories interface {
	Memories(ctx context.Context, name string) ([]engram.Memory, error)
}

// EvalCommand is a command reference to run: in the eval's folder, with
// Env added to the host's environment, within Timeout and MaxBytes of
// output (EvalCommandTimeout and EvalReferenceMaxBytes when zero).
type EvalCommand struct {
	Command  string
	Dir      string
	Env      []string
	Timeout  time.Duration
	MaxBytes int
}

// EvalReferenceOptions are what references are taken with.
type EvalReferenceOptions struct {
	// Evals are the evals as loaded now (EvalService.List).
	Evals func(context.Context) []workflowengine.LoadedEval
	// DataDir is the data folder, under which the copies are kept.
	DataDir string
	// Memories is engram's client, or an error when engram is off.
	Memories func(context.Context) (EvalMemories, error)
	// Command runs a command reference; RunEvalCommand when nil.
	Command func(context.Context, EvalCommand) ([]byte, error)
	Now     func() time.Time
}

// EvalReferences takes and reads reference snapshots.
type EvalReferences struct {
	db   *store.Store
	opts EvalReferenceOptions
}

// NewEvalReferences makes the reference snapshots' owner.
func NewEvalReferences(db *store.Store, opts EvalReferenceOptions) *EvalReferences {
	if opts.Command == nil {
		opts.Command = RunEvalCommand
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &EvalReferences{db: db, opts: opts}
}

// RunStarted snapshots the references of every valid live eval that
// covers the run's workflow (WorkflowRunStartedListener).
func (r *EvalReferences) RunStarted(ctx context.Context, run store.WorkflowRun) {
	if r == nil || r.opts.Evals == nil {
		return
	}
	for _, loaded := range r.opts.Evals(ctx) {
		if loaded.Valid && loaded.Eval != nil && loaded.Eval.Kind == workflowengine.EvalLive &&
			loaded.Eval.Subject.Workflow == run.WorkflowName && len(loaded.Eval.References) > 0 {
			r.Snapshot(ctx, loaded, run)
		}
	}
}

// Snapshot takes each reference of an eval for a run, once: one the run
// has already is kept. A shadow or pure trial calls it when the trial is
// made (LEG-919, LEG-927). A reference that cannot be taken is kept with
// its error, so its scores say why they are unknown. It returns the run's
// snapshots of the eval.
func (r *EvalReferences) Snapshot(ctx context.Context, loaded workflowengine.LoadedEval, run store.WorkflowRun) []store.EvalReferenceSnapshot {
	had, err := r.db.EvalReferenceSnapshots(ctx, loaded.Name, run.ID)
	if err != nil {
		log.Printf("evals: the reference snapshots of %s for run %s: %v", loaded.Name, run.ID, err)
		return nil
	}
	taken := map[string]bool{}
	for _, snap := range had {
		taken[snap.ReferenceName] = true
	}
	for _, name := range slices.Sorted(maps.Keys(loaded.Eval.References)) {
		if taken[name] {
			continue
		}
		snap := r.take(ctx, loaded, name, run)
		if _, err := r.db.PutEvalReferenceSnapshot(ctx, snap); err != nil {
			log.Printf("evals: keeping reference %s of %s for run %s: %v", name, loaded.Name, run.ID, err)
		}
	}
	out, err := r.db.EvalReferenceSnapshots(ctx, loaded.Name, run.ID)
	if err != nil {
		log.Printf("evals: the reference snapshots of %s for run %s: %v", loaded.Name, run.ID, err)
	}
	return out
}

// take reads one reference and keeps its copy.
func (r *EvalReferences) take(ctx context.Context, loaded workflowengine.LoadedEval, name string, run store.WorkflowRun) store.EvalReferenceSnapshot {
	ref := loaded.Eval.References[name]
	snap := store.EvalReferenceSnapshot{EvalName: loaded.Name, RunID: run.ID, ReferenceName: name, TakenMs: r.opts.Now().UnixMilli()}
	var value any
	var err error
	switch {
	case ref.File != "":
		snap.Kind, snap.Source = EvalReferenceFile, ref.File
		value, err = readReferenceFile(filepath.Dir(loaded.Path), ref.File)
	case ref.Engram != "":
		snap.Kind, snap.Source = EvalReferenceEngram, ref.Engram
		if len(ref.Tags) > 0 {
			snap.Source += " [" + strings.Join(ref.Tags, ", ") + "]"
		}
		value, err = r.memories(ctx, ref)
	case ref.Command != "":
		snap.Kind, snap.Source = EvalReferenceCommand, ref.Command
		value, err = r.command(ctx, loaded, name, ref, run)
	default:
		err = errors.New("the reference gives no file, engram or command")
	}
	if err != nil {
		snap.Error = err.Error()
		return snap
	}
	data, err := json.Marshal(value)
	if err != nil {
		snap.Error = "the reference is not data: " + err.Error()
		return snap
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	copyPath := filepath.Join(EvalReferencesFolder, digest+".json")
	if err := writeReferenceCopy(filepath.Join(r.opts.DataDir, copyPath), data); err != nil {
		snap.Error = "keeping the copy: " + err.Error()
		return snap
	}
	snap.Digest, snap.CopyPath, snap.SizeBytes = "sha256:"+digest, copyPath, int64(len(data))
	return snap
}

// readReferenceFile reads a file beside the eval, never outside its
// folder: YAML for .yaml and .yml, JSON when it is JSON, else its text.
func readReferenceFile(dir, name string) (any, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, EvalReferenceMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > EvalReferenceMaxBytes {
		return nil, fmt.Errorf("%s is over %d bytes", name, EvalReferenceMaxBytes)
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml":
		var value any
		if err := yaml.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("%s is not YAML: %w", name, err)
		}
		return yamlAsJSON(value)
	}
	return dataOrText(data), nil
}

// yamlAsJSON is a decoded YAML value as JSON reads it.
func yamlAsJSON(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out any
	return out, json.Unmarshal(data, &out)
}

// dataOrText is JSON as its value, anything else as its text.
func dataOrText(data []byte) any {
	var value any
	if json.Unmarshal(data, &value) == nil {
		return value
	}
	return string(data)
}

// memories are an engram identity's memories that carry every tag the
// reference lists, each with its body as data when the body is JSON.
func (r *EvalReferences) memories(ctx context.Context, ref workflowengine.Reference) (any, error) {
	if r.opts.Memories == nil {
		return nil, ErrEngramsOff
	}
	client, err := r.opts.Memories(ctx)
	if err != nil {
		return nil, err
	}
	memories, err := client.Memories(ctx, ref.Engram)
	if err != nil {
		return nil, fmt.Errorf("engram %s: %w", ref.Engram, err)
	}
	out := []any{}
	for _, m := range memories {
		if !hasEveryTag(m.Tags, ref.Tags) {
			continue
		}
		item := map[string]any{"id": m.ID, "kind": m.Kind, "scope": m.Scope, "source": m.Source,
			"created": m.Created.UTC().Format(time.RFC3339), "tags": stringsAsAny(m.Tags), "body": m.Body}
		var data any
		if json.Unmarshal([]byte(m.Body), &data) == nil {
			if _, isObject := data.(map[string]any); isObject {
				item["data"] = data
			} else if _, isList := data.([]any); isList {
				item["data"] = data
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func hasEveryTag(have, want []string) bool {
	for _, tag := range want {
		if !slices.Contains(have, tag) {
			return false
		}
	}
	return true
}

func stringsAsAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

// command runs a command reference of an eval in the XDG folder.
func (r *EvalReferences) command(ctx context.Context, loaded workflowengine.LoadedEval, name string, ref workflowengine.Reference, run store.WorkflowRun) (any, error) {
	if loaded.Folder != workflowengine.XDGEvalFolder {
		return nil, errors.New("a command reference only runs from an eval in the XDG evals folder")
	}
	out, err := r.opts.Command(ctx, EvalCommand{Command: ref.Command, Dir: filepath.Dir(loaded.Path), Env: []string{
		"LEGATO_EVAL=" + loaded.Name, "LEGATO_EVAL_REFERENCE=" + name, "LEGATO_RUN_ID=" + run.ID,
		"LEGATO_WORKFLOW=" + run.WorkflowName, "LEGATO_RUN_STARTED_AT=" + r.opts.Now().UTC().Format(time.RFC3339),
	}})
	if err != nil {
		return nil, err
	}
	return dataOrText(out), nil
}

// RunEvalCommand runs a command reference with sh -c, bounded in time and
// output; its stderr only says why it failed.
func RunEvalCommand(ctx context.Context, c EvalCommand) ([]byte, error) {
	if c.Timeout <= 0 {
		c.Timeout = EvalCommandTimeout
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = EvalReferenceMaxBytes
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", c.Command)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Stdin = nil
	// A child the shell left behind holding the pipes is cut off.
	cmd.WaitDelay = time.Second
	stdout := &cappedBuffer{max: c.MaxBytes}
	stderr := &cappedBuffer{max: evalCommandStderr, quiet: true}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("the command took over %s", c.Timeout)
	case stdout.over:
		return nil, fmt.Errorf("the command wrote over %d bytes", c.MaxBytes)
	case err != nil:
		if text := strings.TrimSpace(stderr.buf.String()); text != "" {
			return nil, fmt.Errorf("the command failed: %v: %s", err, text)
		}
		return nil, fmt.Errorf("the command failed: %v", err)
	}
	return stdout.buf.Bytes(), nil
}

// cappedBuffer keeps at most max bytes; past that it notes it is over and
// (unless quiet) refuses more, which stops the command's writes.
type cappedBuffer struct {
	buf   bytes.Buffer
	max   int
	over  bool
	quiet bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.max - b.buf.Len()
	if len(p) > room {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		if b.quiet {
			return len(p), nil
		}
		return 0, errors.New("output over its bound")
	}
	return b.buf.Write(p)
}

// writeReferenceCopy writes a copy by its digest: one already there is
// the same bytes.
func writeReferenceCopy(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".ref-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// evalReferenceRead is what a run's scorers read of an eval's references:
// the snapshots' values by name, why one is unknown or unreadable, and
// each snapshot's digest for the evidence.
type evalReferenceRead struct {
	values     map[string]any
	unknown    map[string]string
	unreadable map[string]string
	digests    map[string]string
}

// read reads an eval's snapshots for a run. Without an owner of
// references, every reference is unknown.
func (r *EvalReferences) read(ctx context.Context, loaded workflowengine.LoadedEval, runID string) (evalReferenceRead, error) {
	out := evalReferenceRead{values: map[string]any{}, unknown: map[string]string{}, unreadable: map[string]string{}, digests: map[string]string{}}
	if loaded.Eval == nil {
		return out, nil
	}
	snaps := map[string]store.EvalReferenceSnapshot{}
	if r != nil {
		list, err := r.db.EvalReferenceSnapshots(ctx, loaded.Name, runID)
		if err != nil {
			return out, err
		}
		for _, snap := range list {
			snaps[snap.ReferenceName] = snap
		}
	}
	for name := range loaded.Eval.References {
		path := "reference." + name
		snap, ok := snaps[name]
		switch {
		case !ok:
			out.unknown[path] = EvalReferenceNoSnapshot
		case snap.Error != "":
			out.unknown[path] = EvalReferenceNoSnapshot + " (the take failed: " + snap.Error + ")"
		default:
			value, err := r.readCopy(snap)
			if err != nil {
				out.unreadable[path] = err.Error()
				continue
			}
			out.values[name], out.digests[name] = value, snap.Digest
		}
	}
	return out, nil
}

// readCopy reads a snapshot's copy, checked against its digest.
func (r *EvalReferences) readCopy(snap store.EvalReferenceSnapshot) (any, error) {
	if filepath.IsAbs(snap.CopyPath) || strings.Contains(snap.CopyPath, "..") {
		return nil, fmt.Errorf("the copy's path %q is not under the data folder", snap.CopyPath)
	}
	data, err := os.ReadFile(filepath.Join(r.opts.DataDir, snap.CopyPath))
	if err != nil {
		return nil, fmt.Errorf("the snapshot's copy cannot be read: %w", err)
	}
	sum := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(sum[:]) != snap.Digest {
		return nil, errors.New("the snapshot's copy does not match its digest")
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("the snapshot's copy is not JSON: %w", err)
	}
	return value, nil
}
