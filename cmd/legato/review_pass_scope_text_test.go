package main

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// The scope preview names the change's size tier when the preset has a
// size-tier Prompt section, and nothing of it otherwise (LEG-1083).
func TestTheScopePreviewNamesTheSizeTier(t *testing.T) {
	t.Parallel()
	p := &service.ReviewScopePreview{Preset: "scoped", Manifest: service.ReviewPassManifest{
		SizeTier: &service.ReviewManifestSizeTier{Tier: service.ReviewSizeLarge, Lines: 1200, Files: 60, Skimmed: 1}}}
	if got := reviewScopeText(p); !strings.Contains(got, "Size: large, 1200 changed lines in 60 files, 1 file to skim left out\n") {
		t.Fatalf("no size tier in:\n%s", got)
	}
	p.Manifest.SizeTier = nil
	if got := reviewScopeText(p); strings.Contains(got, "Size:") {
		t.Fatalf("a size tier without one:\n%s", got)
	}
}
