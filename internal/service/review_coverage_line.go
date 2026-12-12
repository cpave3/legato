package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// coverage-line (LEG-1084): a Finding post-processor that adds one line to
// each pull request's review body saying what the pass covered of it, from
// the pass's manifest: how many files it has, how many changed since the
// baseline pass and how many of those the reviewer was given to read in
// full, and how many it was told it may skim, with their tags. It changes
// no finding, and is deterministic. With no File annotators the manifest
// lists no files, and it says nothing.

// coverageLine is the coverage-line module.
type coverageLine struct{}

func (coverageLine) Process(_ context.Context, in ReviewFindingsInput) (ReviewFindingsOutput, error) {
	out := ReviewFindingsOutput{Findings: in.Findings}
	if in.Manifest == nil {
		return out, nil
	}
	since := in.Manifest.Baseline.Pass
	for _, pr := range manifestPRs(in.Manifest.Files) {
		text := coverageText(filesOfPR(in.Manifest.Files, pr), since, in.Manifest.Widening.Full)
		out.BodyLines = append(out.BodyLines, ReviewBodyLine{PR: pr, Text: text})
	}
	return out, nil
}

// manifestPRs are the pull requests of a manifest's files, in the order
// they first appear.
func manifestPRs(files []ReviewManifestFile) []int {
	var out []int
	for _, f := range files {
		if !slices.Contains(out, f.PR) {
			out = append(out, f.PR)
		}
	}
	return out
}

func filesOfPR(files []ReviewManifestFile, pr int) []ReviewManifestFile {
	var out []ReviewManifestFile
	for _, f := range files {
		if f.PR == pr {
			out = append(out, f)
		}
	}
	return out
}

// coverageCount is what coverage-line counts of one pull request's files.
type coverageCount struct {
	files, changed, changedRead, skimmed int
	tags                                 []string
}

func countCoverage(files []ReviewManifestFile) coverageCount {
	c := coverageCount{files: len(files)}
	for _, f := range files {
		skim := f.Class == ReviewFileClassSkim
		if skim {
			c.skimmed++
			c.tags = unionTags(c.tags, f.Tags)
		}
		if f.ChangedSinceBaseline {
			c.changed++
			if !skim {
				c.changedRead++
			}
		}
	}
	slices.Sort(c.tags)
	return c
}

// coverageText is one pull request's line: since its baseline pass when
// it has one and was not widened, else of the whole change.
func coverageText(files []ReviewManifestFile, since int, full bool) string {
	c := countCoverage(files)
	head := fmt.Sprintf("%d %s in this pull request", c.files, plural(c.files, "file", "files"))
	var read string
	switch {
	case full:
		head += ", reviewed in full"
		read = readCount(c.files-c.skimmed, c.files)
	case since > 0 && c.changed == 0:
		read = fmt.Sprintf("none changed since pass %d", since)
	case since > 0:
		read = fmt.Sprintf("%d changed since pass %d, %s", c.changed, since, readCount(c.changedRead, c.changed))
	default:
		read = readCount(c.files-c.skimmed, c.files)
	}
	line := head + ": " + read
	if c.skimmed > 0 {
		line += fmt.Sprintf("; %d skimmed", c.skimmed)
		if len(c.tags) > 0 {
			line += " (" + strings.Join(c.tags, ", ") + ")"
		}
	}
	return line + "."
}

// readCount says how many of all were read: "all read" or "n read".
func readCount(read, all int) string {
	if read == all {
		return "all read"
	}
	return fmt.Sprintf("%d read", read)
}
