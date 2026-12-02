package reviewbriefing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/leaf/inlinehtml"
)

// ErrUnknownPage is returned for a path that is not one of the briefing's
// pages.
var ErrUnknownPage = errors.New("not a page of this briefing")

// Bounds on what one rendered page may read. A built briefing with its
// diagrams embedded is a few hundred kilobytes.
const (
	maxFileBytes   = 8 << 20
	maxRenderBytes = 24 << 20
)

// mediaTypes are the types files are inlined as, by extension, as the
// extension inlines them.
// Render reads one page of the briefing from the checkout, with each file of
// the briefing it refers to by a relative src or href (a stylesheet, an
// image, a script) put in as a data: URL: the page is drawn in a sandbox
// that can read nothing else. Links to other pages are left as they are.
func Render(ctx context.Context, index *Index, page string) (string, error) {
	if !slices.ContainsFunc(index.Pages, func(p Page) bool { return p.Path == page }) {
		return "", ErrUnknownPage
	}
	content, err := readFile(index.Root, page)
	if err != nil {
		return "", err
	}
	return inlinehtml.Inline(ctx, string(content), page, maxRenderBytes-len(content), func(target string) ([]byte, bool) {
		if !slices.Contains(index.Files, target) {
			return nil, false
		}
		file, err := readFile(index.Root, target)
		return file, err == nil
	})
}

// readFile reads a briefing file from the working tree. The file must really
// be inside .review/: a link there that leads elsewhere is not followed.
func readFile(root, name string) ([]byte, error) {
	review, err := filepath.EvalSymlinks(filepath.Join(root, Dir))
	if err != nil {
		return nil, err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(full, review+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s leads outside %s", name, Dir)
	}
	file, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > maxFileBytes {
		return nil, fmt.Errorf("%s is larger than %d MiB", name, maxFileBytes>>20)
	}
	return content, nil
}
