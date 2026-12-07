package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// readPage reads a page through the service, failing the test if it
// cannot.
func readPage(t *testing.T, f *knowledgeFixture, path string) KnowledgePageView {
	t.Helper()
	view, err := f.svc.Read(context.Background(), path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return view
}

// outgoing is a page's links as "raw → path", "raw → unresolved" for one
// that is not, one per line.
func outgoing(view KnowledgePageView) string {
	lines := make([]string, len(view.Links))
	for i, link := range view.Links {
		target := "unresolved"
		if link.Path != nil {
			target = *link.Path
		}
		if link.Resolved != (link.Path != nil) {
			target += fmt.Sprintf(" (resolved %v)", link.Resolved)
		}
		lines[i] = link.Raw + " → " + target
	}
	return strings.Join(lines, "\n")
}

// incoming is a page's backlinks as "path:line", one per line.
func incoming(view KnowledgePageView) string {
	lines := make([]string, len(view.Backlinks))
	for i, back := range view.Backlinks {
		lines[i] = fmt.Sprintf("%s:%d", back.Path, back.Line)
	}
	return strings.Join(lines, "\n")
}

func TestAReadGivesAPagesLinksAndTheLinksToIt(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Body: "See [[Rollback]] and [[Nowhere]].\n"})
	createPage(t, f, CreatePage{Title: "Rollback", Body: "How to roll back."})

	deploys := readPage(t, f, "general/Deploys")
	if got := outgoing(deploys); got != "[[Rollback]] → general/Rollback.md\n[[Nowhere]] → unresolved" {
		t.Fatalf("links:\n%s", got)
	}
	rollback := readPage(t, f, "general/Rollback")
	if got := incoming(rollback); !strings.HasPrefix(got, "general/Deploys.md:") || strings.Contains(got, "\n") {
		t.Fatalf("backlinks:\n%s", got)
	}
	if rollback.BacklinksTotal != 1 || rollback.BacklinksTruncated {
		t.Fatalf("total %d, truncated %v", rollback.BacklinksTotal, rollback.BacklinksTruncated)
	}
}
