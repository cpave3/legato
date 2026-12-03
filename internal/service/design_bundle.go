package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A design bundle (LEG-768) is a folder with design.json and the files its
// frames use. Legato stores what it finds and serves it as it is: it never
// parses the HTML, CSS or JS beyond these checks.
const (
	DesignManifestFile    = "design.json"
	DesignBundleMaxBytes  = 25 << 20
	DesignBundleMaxFiles  = 200
	DesignMaxFrames       = 50
	DesignMaxFrameSide    = 10000
	designMaxTitle        = 200
	designMaxSummary      = 2000
	designMaxFrameName    = 100
	designMaxSectionTitle = 200
	designMaxNote         = 2000
	designMaxPathLength   = 300
	designSchemaVersion   = 1
	designPNGSignature    = "\x89PNG\r\n\x1a\n"
	designFrameIDPattern  = `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`
	designNamePattern     = `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`
	designMaxCommentBody  = 10000
	designMaxHintSelector = 200
	designMaxHintText     = 300
)

var (
	designFrameID = regexp.MustCompile(designFrameIDPattern)
	designName    = regexp.MustCompile(designNamePattern)
)

// DesignFrameSpec is a frame as design.json names it.
type DesignFrameSpec struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Entry     string `json:"entry"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Thumbnail string `json:"thumbnail,omitempty"`
	// Note is short Markdown the agent writes beside the frame: its
	// intent, its states, what to look at (LEG-779).
	Note string `json:"note,omitempty"`
}

// DesignSectionSpec is a section of design.json: a row of frames, with a
// title and an optional note drawn above it (LEG-779).
type DesignSectionSpec struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Note   string   `json:"note,omitempty"`
	Frames []string `json:"frames"`
}

// DesignManifest is design.json.
type DesignManifest struct {
	SchemaVersion int    `json:"schema_version"`
	Title         string `json:"title"`
	Summary       string `json:"summary,omitempty"`
	// Sections are rows of frames, top to bottom; frames in none make a
	// last, untitled row. A design with none is one row, as before.
	Sections []DesignSectionSpec `json:"sections,omitempty"`
	Frames   []DesignFrameSpec   `json:"frames"`
}

// DesignBundleFile is a file of a bundle read into memory.
type DesignBundleFile struct {
	Path        string
	Content     []byte
	SHA256      string
	ContentType string
}

// DesignBundle is a bundle that passed every check.
type DesignBundle struct {
	Dir      string
	Manifest DesignManifest
	Files    []DesignBundleFile
	Bytes    int64
}

// ErrDesignBundle is what every refusal of a bundle wraps.
var ErrDesignBundle = errors.New("design bundle")

func bundleErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDesignBundle, fmt.Sprintf(format, args...))
}

// LoadDesignBundle reads and checks the bundle in dir: design.json, then
// every file under the folder, within the limits, with no link that leads
// out of it.
func LoadDesignBundle(dir string) (*DesignBundle, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, bundleErr("resolve %s: %v", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, bundleErr("%s: %v", dir, err)
	}
	if !info.IsDir() {
		return nil, bundleErr("%s is not a folder", dir)
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, bundleErr("resolve %s: %v", dir, err)
	}
	raw, err := readBundleManifest(root)
	if err != nil {
		return nil, err
	}
	var manifest DesignManifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return nil, bundleErr("decode %s: %v", DesignManifestFile, err)
	}
	files, total, err := readBundleFiles(root)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]*DesignBundleFile, len(files))
	for i := range files {
		byPath[files[i].Path] = &files[i]
	}
	if err := checkDesignManifest(&manifest, byPath); err != nil {
		return nil, err
	}
	return &DesignBundle{Dir: abs, Manifest: manifest, Files: files, Bytes: total}, nil
}

func readBundleManifest(root string) ([]byte, error) {
	path := filepath.Join(root, DesignManifestFile)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, bundleErr("read %s: %v", DesignManifestFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, bundleErr("%s must be a regular file", DesignManifestFile)
	}
	if info.Size() > 1<<20 {
		return nil, bundleErr("%s is larger than 1 MiB", DesignManifestFile)
	}
	return os.ReadFile(path)
}

// readBundleFiles reads every file under root but design.json, sorted by
// path. A link counts only when it leads to a file inside root.
func readBundleFiles(root string) ([]DesignBundleFile, int64, error) {
	var files []DesignBundleFile
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return bundleErr("read %s: %v", p, walkErr)
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return bundleErr("%s: %v", p, err)
		}
		rel = filepath.ToSlash(rel)
		if err := checkBundlePath(rel); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if rel == DesignManifestFile {
			return nil
		}
		target := p
		if d.Type()&fs.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(p)
			if err != nil {
				return bundleErr("%s is a link that leads nowhere", rel)
			}
			if !pathWithin(root, resolved) {
				return bundleErr("%s is a link that leads out of the bundle", rel)
			}
			target = resolved
		}
		info, err := os.Stat(target)
		if err != nil {
			return bundleErr("read %s: %v", rel, err)
		}
		if info.IsDir() {
			return bundleErr("%s is a link to a folder; links to folders are not followed", rel)
		}
		if !info.Mode().IsRegular() {
			return bundleErr("%s is not a regular file", rel)
		}
		if len(files)+1 > DesignBundleMaxFiles {
			return bundleErr("the bundle has more than %d files", DesignBundleMaxFiles)
		}
		if total+info.Size() > DesignBundleMaxBytes {
			return bundleErr("the bundle is larger than %d MiB", DesignBundleMaxBytes>>20)
		}
		content, err := readAtMost(target, DesignBundleMaxBytes-total)
		if err != nil {
			return bundleErr("read %s: %v", rel, err)
		}
		total += int64(len(content))
		sum := sha256.Sum256(content)
		files = append(files, DesignBundleFile{Path: rel, Content: content, SHA256: hex.EncodeToString(sum[:]), ContentType: DesignContentType(rel)})
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, total, nil
}

func readAtMost(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, bundleErr("the bundle is larger than %d MiB", DesignBundleMaxBytes>>20)
	}
	return content, nil
}

// checkBundlePath refuses a name the content origin could not serve as
// it is: control characters, backslashes, or anything but UTF-8.
func checkBundlePath(rel string) error {
	if len(rel) > designMaxPathLength {
		return bundleErr("%s: a path in the bundle is at most %d bytes", rel, designMaxPathLength)
	}
	if !utf8.ValidString(rel) {
		return bundleErr("%q is not UTF-8", rel)
	}
	for _, r := range rel {
		if unicode.IsControl(r) || r == '\\' || r == '?' || r == '#' {
			return bundleErr("%q has a character a path in the bundle cannot have", rel)
		}
	}
	return nil
}

// cleanBundleRef is a path design.json names, as a path of the bundle: a
// relative path that does not climb out of it.
func cleanBundleRef(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "/") || strings.Contains(ref, "\\") {
		return "", false
	}
	cleaned := path.Clean(ref)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func checkDesignManifest(m *DesignManifest, files map[string]*DesignBundleFile) error {
	if m.SchemaVersion != designSchemaVersion {
		return bundleErr("%s schema_version must be %d", DesignManifestFile, designSchemaVersion)
	}
	m.Title = strings.TrimSpace(m.Title)
	if m.Title == "" {
		return bundleErr("%s title is required", DesignManifestFile)
	}
	if utf8.RuneCountInString(m.Title) > designMaxTitle {
		return bundleErr("%s title is longer than %d characters", DesignManifestFile, designMaxTitle)
	}
	m.Summary = strings.TrimSpace(m.Summary)
	if utf8.RuneCountInString(m.Summary) > designMaxSummary {
		return bundleErr("%s summary is longer than %d characters", DesignManifestFile, designMaxSummary)
	}
	if len(m.Frames) == 0 {
		return bundleErr("%s needs at least one frame", DesignManifestFile)
	}
	if len(m.Frames) > DesignMaxFrames {
		return bundleErr("%s has more than %d frames", DesignManifestFile, DesignMaxFrames)
	}
	seen := map[string]bool{}
	for i := range m.Frames {
		if err := checkDesignFrame(i, &m.Frames[i], seen, files); err != nil {
			return err
		}
	}
	return checkDesignSections(m.Sections, seen)
}

// checkDesignSections checks the sections against the frames: ids unique
// and of the frame-id characters, every frame named a frame of the design,
// and no frame in two sections.
func checkDesignSections(sections []DesignSectionSpec, frames map[string]bool) error {
	ids := map[string]bool{}
	sectionOf := map[string]string{}
	for i := range sections {
		s := &sections[i]
		if !designFrameID.MatchString(s.ID) {
			return bundleErr("section %d: id %q must be letters, digits, _ or -, at most 64, starting with a letter or digit", i+1, s.ID)
		}
		if ids[s.ID] {
			return bundleErr("section id %q is used twice", s.ID)
		}
		ids[s.ID] = true
		s.Title = strings.TrimSpace(s.Title)
		if s.Title == "" {
			return bundleErr("section %q: title is required", s.ID)
		}
		if utf8.RuneCountInString(s.Title) > designMaxSectionTitle {
			return bundleErr("section %q: title is longer than %d characters", s.ID, designMaxSectionTitle)
		}
		note, err := designNote(s.Note)
		if err != nil {
			return bundleErr("section %q: %v", s.ID, err)
		}
		s.Note = note
		if len(s.Frames) == 0 {
			return bundleErr("section %q has no frames", s.ID)
		}
		for _, id := range s.Frames {
			if !frames[id] {
				return bundleErr("section %q: frame %q is not a frame of the design", s.ID, id)
			}
			if other, ok := sectionOf[id]; ok {
				return bundleErr("section %q: frame %q is already in section %q", s.ID, id, other)
			}
			sectionOf[id] = s.ID
		}
	}
	return nil
}

// designNote is a note as kept: trimmed, at most designMaxNote characters.
func designNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > designMaxNote {
		return "", fmt.Errorf("note is longer than %d characters", designMaxNote)
	}
	return note, nil
}

// checkDesignFrame checks one frame of design.json and normalises its paths.
func checkDesignFrame(i int, f *DesignFrameSpec, seen map[string]bool, files map[string]*DesignBundleFile) error {
	if !designFrameID.MatchString(f.ID) {
		return bundleErr("frame %d: id %q must be letters, digits, _ or -, at most 64, starting with a letter or digit", i+1, f.ID)
	}
	if seen[f.ID] {
		return bundleErr("frame id %q is used twice", f.ID)
	}
	seen[f.ID] = true
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return bundleErr("frame %q: name is required", f.ID)
	}
	if utf8.RuneCountInString(f.Name) > designMaxFrameName {
		return bundleErr("frame %q: name is longer than %d characters", f.ID, designMaxFrameName)
	}
	if f.Width < 1 || f.Width > DesignMaxFrameSide || f.Height < 1 || f.Height > DesignMaxFrameSide {
		return bundleErr("frame %q: width and height must be from 1 to %d", f.ID, DesignMaxFrameSide)
	}
	note, err := designNote(f.Note)
	if err != nil {
		return bundleErr("frame %q: %v", f.ID, err)
	}
	f.Note = note
	entry, err := checkFrameEntry(f, files)
	if err != nil {
		return err
	}
	f.Entry = entry
	if f.Thumbnail == "" {
		return nil
	}
	thumb, err := checkFrameThumbnail(f, files)
	f.Thumbnail = thumb
	return err
}

func checkFrameEntry(f *DesignFrameSpec, files map[string]*DesignBundleFile) (string, error) {
	entry, ok := cleanBundleRef(f.Entry)
	if !ok {
		return "", bundleErr("frame %q: entry %q must be a relative path inside the bundle", f.ID, f.Entry)
	}
	if ext := strings.ToLower(path.Ext(entry)); ext != ".html" && ext != ".htm" {
		return "", bundleErr("frame %q: entry %q must be an HTML file", f.ID, f.Entry)
	}
	if files[entry] == nil {
		return "", bundleErr("frame %q: entry %q is not a file of the bundle", f.ID, f.Entry)
	}
	return entry, nil
}

func checkFrameThumbnail(f *DesignFrameSpec, files map[string]*DesignBundleFile) (string, error) {
	thumb, ok := cleanBundleRef(f.Thumbnail)
	if !ok {
		return "", bundleErr("frame %q: thumbnail %q must be a relative path inside the bundle", f.ID, f.Thumbnail)
	}
	file := files[thumb]
	if file == nil {
		return "", bundleErr("frame %q: thumbnail %q is not a file of the bundle", f.ID, f.Thumbnail)
	}
	if !bytes.HasPrefix(file.Content, []byte(designPNGSignature)) {
		return "", bundleErr("frame %q: thumbnail %q must be a PNG", f.ID, f.Thumbnail)
	}
	return thumb, nil
}

// designContentTypes are the types the content origin serves files as, by
// extension; any other file is served as bytes.
var designContentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".wav": "audio/wav",
}

// DesignContentType is the type a bundle's file is served as.
func DesignContentType(name string) string {
	if t, ok := designContentTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}

// DesignNameFromDir is the name a bundle gets when none is given: its
// folder's name, when that is a valid design name.
func DesignNameFromDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	base := filepath.Base(abs)
	if designName.MatchString(base) {
		return base
	}
	return ""
}
