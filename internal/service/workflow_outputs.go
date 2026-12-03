package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

const maxWorkflowOutputBytes = 10 << 20

type WorkflowOutputRequest struct {
	// StepID is the step instance's path.
	RunID, StepID, AttemptID, TaskID, WorkingDir string
	Declared                                     map[string]workflowengine.Output
	Values, Artifacts                            map[string]string
}

type WorkflowOutputCollector struct {
	store   *store.Store
	dataDir string
}

func NewWorkflowOutputCollector(s *store.Store, dataDir string) *WorkflowOutputCollector {
	return &WorkflowOutputCollector{store: s, dataDir: dataDir}
}

func (c *WorkflowOutputCollector) Collect(ctx context.Context, req WorkflowOutputRequest) (map[string]any, error) {
	// Validate all arguments before any file or database side effect.
	result, err := validateWorkflowOutputs(req)
	if err != nil {
		return nil, err
	}
	collected := make([]*store.WorkflowArtifact, 0)
	for key, spec := range req.Declared {
		if spec.Type != "file" {
			continue
		}
		artifact, err := c.collectFile(ctx, req, key, spec, req.Artifacts[key])
		if err != nil {
			removeManagedFiles(collected)
			_ = c.store.DeleteWorkflowArtifactsByAttempt(ctx, req.AttemptID)
			return nil, fmt.Errorf("artifact %q: %w", key, err)
		}
		collected = append(collected, artifact)
		result[key] = artifactOutput(artifact)
	}
	return result, nil
}

// validateWorkflowOutputs checks a completion's arguments against the
// step's declared outputs, and returns the values that are not files.
func validateWorkflowOutputs(req WorkflowOutputRequest) (map[string]any, error) {
	result := make(map[string]any, len(req.Declared))
	for key, spec := range req.Declared {
		if spec.Type == "file" {
			if err := validateWorkflowFile(req, key, spec); err != nil {
				return nil, err
			}
			continue
		}
		raw, ok := req.Values[key]
		if !ok {
			return nil, fmt.Errorf("output %q is required", key)
		}
		value, err := parseWorkflowOutput(spec.Type, raw)
		if err != nil {
			return nil, fmt.Errorf("output %q: %w", key, err)
		}
		result[key] = value
	}
	for key := range req.Values {
		if _, ok := req.Declared[key]; !ok {
			return nil, fmt.Errorf("output %q is not declared", key)
		}
	}
	for key := range req.Artifacts {
		if _, ok := req.Declared[key]; !ok {
			return nil, fmt.Errorf("artifact %q is not declared", key)
		}
	}
	return result, nil
}

func validateWorkflowFile(req WorkflowOutputRequest, key string, spec workflowengine.Output) error {
	relative, ok := req.Artifacts[key]
	if !ok {
		return fmt.Errorf("artifact output %q is required", key)
	}
	if filepath.Clean(relative) != filepath.Clean(spec.Path) {
		return fmt.Errorf("artifact output %q must use declared path %q", key, spec.Path)
	}
	if err := validateWorkflowArtifactPath(req.WorkingDir, relative); err != nil {
		return fmt.Errorf("artifact %q: %w", key, err)
	}
	return nil
}

func artifactOutput(artifact *store.WorkflowArtifact) map[string]any {
	return map[string]any{"artifact_id": artifact.ID, "path": artifact.ManagedPath, "media_type": artifact.MediaType, "digest": artifact.Digest}
}

func removeManagedFiles(artifacts []*store.WorkflowArtifact) {
	for _, artifact := range artifacts {
		_ = os.Remove(artifact.ManagedPath)
	}
}

// Changed says whether a file output has different content, or another
// path, than the attempt's collected copy. A file that cannot be read now
// is unchanged: its copy is kept.
func (c *WorkflowOutputCollector) Changed(ctx context.Context, req WorkflowOutputRequest) (bool, error) {
	for key, spec := range req.Declared {
		if spec.Type != "file" {
			continue
		}
		existing, err := c.store.GetWorkflowArtifactByAttemptOutput(ctx, req.AttemptID, key)
		if err == store.ErrNotFound {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		relative := req.Artifacts[key]
		if validateWorkflowArtifactPath(req.WorkingDir, relative) != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(req.WorkingDir, relative))
		if err != nil {
			continue
		}
		if existing.OriginalPath != relative || existing.Digest != digestBytes(data) {
			return true, nil
		}
	}
	return false, nil
}

// CollectAgain collects an attempt's outputs in place of those collected
// before: a step completed again, or whose files changed, while it was
// held. The old files go only once the new ones have replaced them, so a
// refused completion leaves what was accepted before.
func (c *WorkflowOutputCollector) CollectAgain(ctx context.Context, req WorkflowOutputRequest) (map[string]any, error) {
	result, err := validateWorkflowOutputs(req)
	if err != nil {
		return nil, err
	}
	var copied []*store.WorkflowArtifact
	for key, spec := range req.Declared {
		if spec.Type != "file" {
			continue
		}
		file, err := readWorkflowFile(req.WorkingDir, req.Artifacts[key])
		var artifact *store.WorkflowArtifact
		if err == nil {
			artifact, err = c.keepFile(req, key, spec, req.Artifacts[key], file)
		}
		if err != nil {
			removeManagedFiles(copied)
			return nil, fmt.Errorf("artifact %q: %w", key, err)
		}
		copied = append(copied, artifact)
		result[key] = artifactOutput(artifact)
	}
	replaced, err := c.store.ReplaceWorkflowArtifacts(ctx, req.AttemptID, copied)
	if err != nil {
		removeManagedFiles(copied)
		return nil, err
	}
	removeManagedFiles(replaced)
	return result, nil
}

func parseWorkflowOutput(valueType, raw string) (any, error) {
	switch valueType {
	case "string":
		return raw, nil
	case "integer":
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("must be an integer")
		}
		return value, nil
	case "boolean":
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("must be a boolean")
		}
		return value, nil
	case "json":
		if len(raw) > maxWorkflowOutputBytes {
			return nil, fmt.Errorf("JSON exceeds size limit")
		}
		var value any
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		if workflowJSONDepth(value) > 32 {
			return nil, fmt.Errorf("JSON exceeds depth limit")
		}
		return value, nil
	default:
		return nil, fmt.Errorf("unsupported type %q", valueType)
	}
}

func workflowJSONDepth(value any) int {
	max := 0
	switch value := value.(type) {
	case map[string]any:
		for _, child := range value {
			if depth := workflowJSONDepth(child); depth > max {
				max = depth
			}
		}
	case []any:
		for _, child := range value {
			if depth := workflowJSONDepth(child); depth > max {
				max = depth
			}
		}
	default:
		return 1
	}
	return max + 1
}

func validateWorkflowArtifactPath(workingDir, relative string) error {
	if filepath.IsAbs(relative) || filepath.Clean(relative) != relative || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path must stay within the working directory")
	}
	root, err := filepath.EvalSymlinks(workingDir)
	if err != nil {
		return err
	}
	source, err := filepath.EvalSymlinks(filepath.Join(root, relative))
	if err != nil {
		return err
	}
	pathRel, err := filepath.Rel(root, source)
	if err != nil || pathRel == ".." || strings.HasPrefix(pathRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path escapes the working directory")
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("path is not a regular file")
	}
	if info.Size() > maxWorkflowOutputBytes {
		return fmt.Errorf("file exceeds size limit")
	}
	return nil
}

// workflowFile is a file output as it is in the working directory.
type workflowFile struct {
	data              []byte
	digest, extension string
}

func readWorkflowFile(workingDir, relative string) (*workflowFile, error) {
	if filepath.IsAbs(relative) || filepath.Clean(relative) != relative || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("path must stay within the working directory")
	}
	root, err := filepath.EvalSymlinks(workingDir)
	if err != nil {
		return nil, err
	}
	source, err := filepath.EvalSymlinks(filepath.Join(root, relative))
	if err != nil {
		return nil, err
	}
	pathRel, err := filepath.Rel(root, source)
	if err != nil || pathRel == ".." || strings.HasPrefix(pathRel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("path escapes the working directory")
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("path is not a regular file")
	}
	if info.Size() > maxWorkflowOutputBytes {
		return nil, fmt.Errorf("file exceeds size limit")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return nil, err
	}
	return &workflowFile{data: data, digest: digestBytes(data), extension: filepath.Ext(source)}, nil
}

func (c *WorkflowOutputCollector) collectFile(ctx context.Context, req WorkflowOutputRequest, key string, spec workflowengine.Output, relative string) (*store.WorkflowArtifact, error) {
	file, err := readWorkflowFile(req.WorkingDir, relative)
	if err != nil {
		return nil, err
	}
	if existing, existingErr := c.store.GetWorkflowArtifactByAttemptOutput(ctx, req.AttemptID, key); existingErr == nil {
		if existing.Digest != file.digest || existing.OriginalPath != relative {
			return nil, fmt.Errorf("artifact output %q was already collected with different content", key)
		}
		return existing, nil
	} else if existingErr != store.ErrNotFound {
		return nil, existingErr
	}
	artifact, err := c.keepFile(req, key, spec, relative, file)
	if err != nil {
		return nil, err
	}
	if err := c.store.InsertWorkflowArtifact(ctx, *artifact); err != nil {
		_ = os.Remove(artifact.ManagedPath)
		return nil, err
	}
	return artifact, nil
}

// keepFile copies a file output into managed storage, recording nothing.
func (c *WorkflowOutputCollector) keepFile(req WorkflowOutputRequest, key string, spec workflowengine.Output, relative string, file *workflowFile) (*store.WorkflowArtifact, error) {
	artifactID := workflowID("wfa-")
	destination := filepath.Join(c.dataDir, "workflows", req.RunID, req.StepID, req.AttemptID, artifactID+file.extension)
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".artifact-*")
	if err != nil {
		return nil, err
	}
	if _, err = io.Copy(tmp, strings.NewReader(string(file.data))); err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), destination)
	} else {
		_ = os.Remove(tmp.Name())
	}
	if err != nil {
		return nil, err
	}
	mediaType := workflowArtifactMediaType(spec.MediaType, relative)
	_, stepID := workflowengine.SplitStepPath(req.StepID)
	return &store.WorkflowArtifact{ID: artifactID, RunID: req.RunID, Path: req.StepID, StepID: stepID, AttemptID: req.AttemptID, TaskID: req.TaskID, OutputKey: key, ManagedPath: destination, OriginalPath: relative, MediaType: mediaType, SizeBytes: int64(len(file.data)), Digest: file.digest}, nil
}

func workflowArtifactMediaType(declared, path string) string {
	if declared != "" {
		return declared
	}
	extension := strings.ToLower(filepath.Ext(path))
	if extension == ".md" || extension == ".markdown" {
		return "text/markdown"
	}
	inferred := mime.TypeByExtension(extension)
	if inferred == "" {
		return "application/octet-stream"
	}
	mediaType, _, err := mime.ParseMediaType(inferred)
	if err != nil {
		return "application/octet-stream"
	}
	return mediaType
}

// Keep keeps data that a step made itself, not an agent's file, as the
// attempt's file output key: a managed copy and its artifact row, as a
// collected file is kept, so later steps that take only the run's own
// files (body_path) accept it. name is the file's name, recorded as its
// original path. Keeping the same content again returns the copy kept.
func (c *WorkflowOutputCollector) Keep(ctx context.Context, step ResolvedWorkflowStep, key, name, mediaType string, data []byte) (*store.WorkflowArtifact, error) {
	file := &workflowFile{data: data, digest: digestBytes(data), extension: filepath.Ext(name)}
	if existing, err := c.store.GetWorkflowArtifactByAttemptOutput(ctx, step.AttemptID, key); err == nil {
		if existing.Digest != file.digest {
			return nil, fmt.Errorf("file output %q was already kept with different content", key)
		}
		return existing, nil
	} else if err != store.ErrNotFound {
		return nil, err
	}
	req := WorkflowOutputRequest{RunID: step.RunID, StepID: step.StepID, AttemptID: step.AttemptID, TaskID: step.TaskID}
	artifact, err := c.keepFile(req, key, workflowengine.Output{Type: "file", MediaType: mediaType}, name, file)
	if err != nil {
		return nil, err
	}
	if err := c.store.InsertWorkflowArtifact(ctx, *artifact); err != nil {
		_ = os.Remove(artifact.ManagedPath)
		return nil, err
	}
	return artifact, nil
}
